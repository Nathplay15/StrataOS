import { useCallback, useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bluetooth, Clapperboard, FolderOpen, Hourglass, Images, LayoutGrid, ListMusic, MonitorSmartphone, Music2, TriangleAlert, Users, Volume2, VolumeX } from "lucide-react";
import { api, setBearerToken, wsURL } from "../lib/api";
import { cx } from "../lib/format";
import { locale, srv, tr } from "../lib/i18n";
import { ProbedVideo, seekBy } from "../components/media/SeekVideo";
import { CinemaTab, type CinemaItem } from "./media/Cinema";
import { dialogOpen, remoteKeyEvent, tvKey, useGamepadKeys, useTvKeys } from "./tv/keys";
import { MusicPlayerProvider, NowPlaying, NowPlayingCard, TvMusic, useMusicPlayer } from "./tv/TvMusic";
import { TvPhotos } from "./tv/TvPhotos";
import { TvFolders } from "./tv/TvFolders";
import { TvAccessories, TvWelcome, useTvSetup } from "./tv/TvSetup";
import { TvFamilyAlbums } from "./tv/TvFamilyAlbums";
import { TvLists } from "./tv/TvLists";
import { TvJournal } from "./tv/TvJournal";
import { TvNews } from "./tv/TvNews";
import { TvDashboard, useDashboard } from "./tv/TvDashboard";
import { TvScreensaver, type SaverInfo } from "./tv/TvScreensaver";
import { AppTile, appNotes, drmNote, TvStore, type TvApp, type TvAppsInfo, type TvCheckResult } from "./tv/TvApps";
import { minutesText, TimeUp, TvAlertCard, TvAvatar, WhoIsWatching, type TvAlert, type TvProfiles } from "./tv/TvProfiles";

// Kiosk page opened by the HDMI console (strataos-hdmi.service →
// "strata hdmi") at https://127.0.0.1:7443/hdmi#<kiosk token>: the media
// menu of the NAS full-screen on the TV (films and series, photos, music),
// made for 10-foot viewing and driven with the TV's own remote (HDMI-CEC),
// the phone remote, Bluetooth remotes, gamepads or a keyboard. The token in
// the fragment signs the page in read-only (loopback only, see the daemon):
// sent as a bearer token by the API calls, and as a cookie limited to /api
// for the images, videos and songs.
export default function HdmiPage() {
  const token = location.hash.replace(/^#/, "");
  const [ready, setReady] = useState(false);
  useEffect(() => {
    setBearerToken(token ? `hdmi:${token}` : null);
    if (token) document.cookie = `strata_kiosk=${encodeURIComponent(token)}; path=/api; secure; samesite=strict`;
    document.title = "StrataOS";
    setReady(true);
    return () => setBearerToken(null);
  }, [token]);
  if (!token) {
    return (
      <div className="flex h-screen items-center justify-center bg-black p-10 text-center text-[22px] text-white/70">
        {tr("No kiosk token: this page is opened by the NAS HDMI console.")}
      </div>
    );
  }
  if (!ready) return null;
  return <MusicPlayerProvider><TvMenu token={token} /></MusicPlayerProvider>;
}

type Section = "home" | "cinema" | "photos" | "music" | "store" | "profiles" | "dashboard" | "folders" | "accessories";
type Report = { state: string; now: { kind: string; title: string; artist?: string; album?: string; at: number; duration: number; paused: boolean } | null };

const IDLE_MS = 5 * 60 * 1000;

function TvMenu({ token }: { token: string }) {
  const [section, setSection] = useState<Section>("home");
  const [homeSel, setHomeSel] = useState({ row: 0, col: 0 });
  // Down from the last row: the family albums row (its own keys while it has the focus).
  const [famFocus, setFamFocus] = useState(false);
  const [opening, setOpening] = useState<TvApp | null>(null);
  const [checkResult, setCheckResult] = useState<TvCheckResult | null>(null);
  const [appError, setAppError] = useState("");
  const [nowOpen, setNowOpen] = useState(false);
  const [slideshow, setSlideshow] = useState(false);
  const [cast, setCast] = useState<{ path: string; start: number } | null>(null);
  const [idle, setIdle] = useState(false);
  const player = useMusicPlayer();
  // The listeners below read these without being set up again on each tick.
  const playerRef = useRef(player);
  playerRef.current = player;
  const idleRef = useRef(idle);
  idleRef.current = idle;
  const ws = useRef<WebSocket | null>(null);
  const lib = useQuery({ queryKey: ["cinema"], queryFn: () => api.get<{ items: CinemaItem[]; positions?: Record<string, { at: number; dur: number; upd: string }> }>("/api/cinema"), staleTime: 60000 });
  const apps = useQuery({ queryKey: ["tv-apps"], queryFn: () => api.get<TvAppsInfo>("/api/tv/apps"), refetchInterval: 60000, retry: false });
  const setupRefetch = useRef<() => Promise<unknown>>(async () => {});
  const refetchApps = useRef(apps.refetch);
  refetchApps.current = apps.refetch;
  // Family profiles (0.19.1): "who is watching?" first, when there are some.
  const qc = useQueryClient();
  const profiles = useQuery({ queryKey: ["tv-profiles"], queryFn: () => api.get<TvProfiles>("/api/tv/profiles"), refetchInterval: 60000, retry: false });
  const [timeUp, setTimeUp] = useState("");
  const [timeLeft, setTimeLeft] = useState(0);
  const [alert, setAlert] = useState<TvAlert | null>(null);
  const profileChanged = useRef(() => {});
  profileChanged.current = () => {
    void profiles.refetch();
    // The library, its positions and the apps follow the profile.
    void qc.invalidateQueries({ queryKey: ["cinema"] });
    void qc.invalidateQueries({ queryKey: ["tv-apps"] });
  };
  useGamepadKeys();
  // A TV just plugged in (0.21): a welcome screen until the TV mode is set up.
  const setup = useTvSetup();
  setupRefetch.current = setup.refetch;
  const welcome = setup.data && !setup.data.setUp ? setup.data : null;

  // Remote control: keys and commands from the NAS (phone remote, TV
  // remote through HDMI-CEC) arrive on this channel; the page reports what
  // it does on it.
  useEffect(() => {
    let closed = false;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const open = () => {
      const s = new WebSocket(wsURL("/api/hdmi/remote"));
      ws.current = s;
      // The token goes in the first message, never in the address.
      s.onopen = () => s.send(token);
      s.onmessage = (e) => {
        const text = String(e.data);
        if (text.startsWith("{")) {
          try {
            const m = JSON.parse(text) as { play?: string; start?: number; apps?: string; appError?: string; appCheck?: TvCheckResult;
              profiles?: string; profile?: string; timeUp?: string; timeLeft?: number; alert?: TvAlert };
            if (m.appCheck) setCheckResult({ ...m.appCheck });
            if (m.alert) setAlert({ ...m.alert });
            if (m.timeLeft) setTimeLeft(m.timeLeft);
            if (m.timeUp) setTimeUp(m.timeUp);
            if (m.profiles || m.profile !== undefined) { profileChanged.current(); void setupRefetch.current(); }
            if (m.profile === "") { setCast(null); setSection("home"); setNowOpen(false); playerRef.current.stop(); }
            if (m.play) setCast({ path: m.play, start: m.start ?? 0 });
            if (m.apps) void refetchApps.current();
            if (m.appError) { setOpening(null); setAppError(srv(m.appError)); }
          } catch { /* not a command */ }
          return;
        }
        const k = remoteKeyEvent[text];
        if (k) window.dispatchEvent(new KeyboardEvent("keydown", { key: k }));
      };
      s.onclose = () => { if (!closed) retry = setTimeout(open, 5000); };
    };
    open();
    return () => { closed = true; clearTimeout(retry); ws.current?.close(); };
  }, [token]);

  // Opening an app: a short screen while the runner starts it over the menu.
  useEffect(() => { if (!opening) return; const t = setTimeout(() => setOpening(null), 8000); return () => clearTimeout(t); }, [opening]);
  useEffect(() => { if (!appError) return; const t = setTimeout(() => setAppError(""), 10000); return () => clearTimeout(t); }, [appError]);
  useEffect(() => { if (!alert) return; const t = setTimeout(() => setAlert(null), 15000); return () => clearTimeout(t); }, [alert]);
  useEffect(() => { if (!timeLeft) return; const t = setTimeout(() => setTimeLeft(0), 12000); return () => clearTimeout(t); }, [timeLeft]);
  const sendWS = (m: unknown) => { const s = ws.current; if (s && s.readyState === WebSocket.OPEN) s.send(JSON.stringify(m)); };
  const launch = (a: TvApp) => {
    if (a.missing === "server") { setAppError(tr("Enter the address of your server once in TV settings (web interface).")); return; }
    if (a.missing === "install" || a.missing === "android") { setAppError(tr("Not installed yet: an administrator installs it from TV settings.")); return; }
    setAppError("");
    setOpening(a);
    sendWS({ launch: a.id });
  };

  // The Back key of a Bluetooth remote closes the dialogs of the cinema too.
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if ((e.key === "BrowserBack" || e.key === "GoBack") && e.isTrusted) {
        e.preventDefault();
        window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
      }
    };
    window.addEventListener("keydown", h, true);
    return () => window.removeEventListener("keydown", h, true);
  }, []);

  // Screen saver after 5 minutes without a key (not during a video or a
  // slideshow; over a playing song, it shows the song).
  const videoPlaying = () => { const v = document.querySelector("video"); return !!v && !v.paused; };
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const arm = () => { clearTimeout(timer); timer = setTimeout(() => { if (videoPlaying() || slideshow) arm(); else setIdle(true); }, IDLE_MS); };
    const poke = (e: Event) => {
      // The key that wakes the screen is not used for anything else.
      if (idleRef.current && e.type === "keydown") e.stopImmediatePropagation();
      if (idleRef.current) setIdle(false);
      arm();
    };
    arm();
    const events = ["keydown", "mousemove", "mousedown", "wheel", "touchstart"];
    for (const ev of events) window.addEventListener(ev, poke, { capture: true, passive: false });
    return () => { clearTimeout(timer); for (const ev of events) window.removeEventListener(ev, poke, { capture: true }); };
  }, [slideshow]);

  // What the TV does, for the phone remote and the NAS (a video may switch
  // the TV on, a long screen saver may put it in standby).
  useEffect(() => {
    let last = "";
    const report = () => {
      const s = ws.current;
      if (!s || s.readyState !== WebSocket.OPEN) return;
      const player = playerRef.current;
      const v = document.querySelector("video");
      const cur = player.queue[player.index];
      let r: Report = { state: "menu", now: null };
      if (v && !v.paused) {
        const title = v.dataset.title || v.closest('[class*="z-[9500]"]')?.querySelector("h3")?.textContent || "";
        // A converted film is a stream from data-offset; its length is the probe's.
        const at = (Number(v.dataset.offset) || 0) + (v.currentTime || 0);
        const duration = Number(v.dataset.duration) || (isFinite(v.duration) ? v.duration : 0);
        r = { state: "playing", now: { kind: "video", title, at, duration, paused: v.paused } };
      } else if (cur && player.playing) {
        r = { state: "music", now: { kind: "music", title: cur.title, artist: cur.artist, album: cur.album, at: player.at, duration: player.duration || cur.duration, paused: false } };
      } else if (slideshow) {
        r = { state: "photos", now: null };
      } else if (idle) {
        r = { state: "saver", now: cur ? { kind: "music", title: cur.title, artist: cur.artist, album: cur.album, at: player.at, duration: player.duration || cur.duration, paused: true } : null };
      } else if (cur) {
        r.now = { kind: "music", title: cur.title, artist: cur.artist, album: cur.album, at: player.at, duration: player.duration || cur.duration, paused: true };
      }
      const text = JSON.stringify(r);
      if (text !== last) { s.send(text); last = text; }
    };
    report();
    const t = setInterval(report, 2000);
    return () => clearInterval(t);
  }, [slideshow, idle]);

  // Play, pause, next…: the video shown, else the music.
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      const k = tvKey(e.key);
      if (!["playpause", "play", "pause", "stop", "next", "prev", "rewind", "forward"].includes(k)) return;
      const v = document.querySelector("video");
      if (v) {
        if (k === "playpause") { if (v.paused) v.play().catch(() => {}); else v.pause(); }
        else if (k === "play") v.play().catch(() => {});
        else if (k === "pause") v.pause();
        else if (k === "rewind" || k === "forward") {
          const d = k === "rewind" ? -10 : 30;
          // The players of the films seek themselves (a converted stream
          // restarts at the new second); other videos move in the file.
          if (v.dataset.seek) seekBy(d);
          else v.currentTime = Math.max(0, v.currentTime + d);
        }
        else if (k === "stop") window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
        return;
      }
      if (nowOpen || slideshow) return; // they handle the keys themselves
      const player = playerRef.current;
      if (!player.queue.length) return;
      if (k === "playpause" || k === "play" || k === "pause") player.toggle();
      else if (k === "next") player.next();
      else if (k === "prev") player.prev();
      else if (k === "stop") player.stop();
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, [nowOpen, slideshow]);

  // The volume keys of the phone remote, when the NAS has no HDMI-CEC
  // adapter to change the TV's own volume (0.17.2): the volume of the
  // menu's videos and songs, kept for the next ones.
  const [vol, setVol] = useState<{ level: number; muted: boolean; shown: number }>({ level: 1, muted: false, shown: 0 });
  const volRef = useRef(vol);
  volRef.current = vol;
  useEffect(() => {
    const apply = (m: HTMLMediaElement) => { m.volume = volRef.current.level; m.muted = volRef.current.muted; };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "AudioVolumeUp" && e.key !== "AudioVolumeDown" && e.key !== "AudioVolumeMute") return;
      e.preventDefault();
      const v = volRef.current;
      const next = e.key === "AudioVolumeMute" ? { ...v, muted: !v.muted }
        : { level: Math.round(Math.min(1, Math.max(0, v.level + (e.key === "AudioVolumeUp" ? 0.1 : -0.1))) * 10) / 10, muted: false };
      volRef.current = { ...next, shown: Date.now() };
      setVol(volRef.current);
      document.querySelectorAll<HTMLMediaElement>("video, audio").forEach(apply);
    };
    const onPlay = (e: Event) => { if (e.target instanceof HTMLMediaElement) apply(e.target); };
    window.addEventListener("keydown", onKey);
    document.addEventListener("play", onPlay, true);
    return () => { window.removeEventListener("keydown", onKey); document.removeEventListener("play", onPlay, true); };
  }, []);
  useEffect(() => { if (!vol.shown) return; const t = setTimeout(() => setVol((v) => ({ ...v, shown: 0 })), 2500); return () => clearTimeout(t); }, [vol.shown]);

  // Keyed by the profile: a kids profile gets its smaller dashboard at once.
  const dash = useDashboard("tv:" + (profiles.data?.active ?? ""));
  const goHome = useCallback(() => { setSection("home"); setNowOpen(false); setCast(null); setOpening(null); }, []);
  const prof = profiles.data;
  const active = prof?.profiles.find((p) => p.id === prof.active) ?? null;
  const askProfile = !welcome && !!prof?.profiles.length && (!active || section === "profiles");
  // Home: anywhere, back to the menu; Back in the cinema (no dialog open).
  useTvKeys((k) => {
    if (k === "home") { if (dialogOpen()) window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })); goHome(); return true; }
    if (section === "cinema" && k === "back" && !cast) { goHome(); return true; }
  }, !askProfile && !timeUp && !welcome);

  // Continue watching, first: the videos the TV account stopped.
  const items = lib.data?.items ?? [];
  const cw = Object.entries(lib.data?.positions ?? {})
    .map(([path, pos]) => ({ item: items.find((i) => i.path === path), pos }))
    .filter((x): x is { item: CinemaItem; pos: { at: number; dur: number; upd: string } } => !!x.item)
    .sort((a, b) => (b.pos.upd ?? "").localeCompare(a.pos.upd ?? ""))
    .slice(0, 8);
  const rowApps = apps.data?.row ?? [];

  const tiles: { id: Section | "now"; label: string; icon: React.ReactNode }[] = [
    { id: "cinema", label: tr("Films and series"), icon: <Clapperboard size={48} /> },
    { id: "photos", label: tr("Photos"), icon: <Images size={48} /> },
    { id: "music", label: tr("Music"), icon: <Music2 size={48} /> },
    { id: "folders", label: tr("Folders"), icon: <FolderOpen size={48} /> },
  ];
  // The family dashboard (pages/tv/TvDashboard.tsx), when it is on.
  if (dash.data) tiles.push({ id: "dashboard", label: tr("Family dashboard"), icon: <MonitorSmartphone size={48} /> });
  if (player.queue.length) tiles.push({ id: "now", label: tr("Now playing"), icon: <ListMusic size={48} /> });
  if (prof?.profiles.length) tiles.push({ id: "profiles", label: tr("Change profile"), icon: <Users size={48} /> });
  tiles.push({ id: "accessories", label: tr("Remotes and gamepads"), icon: <Bluetooth size={48} /> });
  // A kids profile has no store: its apps are chosen by an adult.
  const storeOpen = apps.data?.store !== false;
  const openTile = (id: Section | "now") => { if (id === "now") setNowOpen(true); else setSection(id); };
  // The rows of the home screen: continue watching, the NAS's media, the apps
  // (and the store at the end of the apps).
  const rows: { key: string; n: number; ok: (i: number) => void }[] = [];
  if (cw.length) rows.push({ key: "cw", n: cw.length, ok: (i) => setCast({ path: cw[i].item.path, start: cw[i].pos.at }) });
  rows.push({ key: "media", n: tiles.length, ok: (i) => openTile(tiles[i].id) });
  rows.push({ key: "apps", n: rowApps.length + (storeOpen ? 1 : 0), ok: (i) => { if (i < rowApps.length) launch(rowApps[i]); else if (storeOpen) setSection("store"); } });
  const hs = { row: Math.min(homeSel.row, rows.length - 1), col: 0 };
  hs.col = Math.max(0, Math.min(homeSel.col, rows[hs.row].n - 1));
  const isSel = (key: string, col: number) => !famFocus && rows[hs.row]?.key === key && hs.col === col;
  useTvKeys((k) => {
    if (k === "left") { setHomeSel({ ...hs, col: Math.max(0, hs.col - 1) }); return true; }
    if (k === "right") { setHomeSel({ ...hs, col: Math.min(rows[hs.row].n - 1, hs.col + 1) }); return true; }
    if (k === "up") { setHomeSel({ row: Math.max(0, hs.row - 1), col: hs.col }); return true; }
    if (k === "down") {
      if (hs.row === rows.length - 1 && document.querySelector('[data-testid="tv-family-albums"]')) setFamFocus(true);
      else setHomeSel({ row: Math.min(rows.length - 1, hs.row + 1), col: hs.col });
      return true;
    }
    if (k === "ok") { rows[hs.row].ok(hs.col); return true; }
  }, section === "home" && !famFocus && !nowOpen && !cast && !idle && !askProfile && !timeUp && !welcome);
  const sel = rowApps[hs.col];
  const selApp = rows[hs.row]?.key === "apps" && sel ? sel : null;

  return (
    <div className="fixed inset-0 overflow-auto bg-neutral-950 text-white">
      {section === "dashboard" ? (
        <TvDashboard profile={profiles.data?.active ?? ""} active={!nowOpen && !idle && !askProfile && !timeUp} onExit={goHome} onSlideshow={setSlideshow} />
      ) : section === "cinema" ? (
        <div style={{ zoom: 1.6 }}>
          <div className="mx-auto max-w-[1700px] p-6"><CinemaTab admin={false} tv /></div>
        </div>
      ) : (
        <div className="mx-auto max-w-[1800px] px-16 py-12">
          <header className="mb-12 flex items-center justify-between">
            <div className="text-[34px] font-semibold">{section === "home" ? "StrataOS" : section === "photos" ? tr("Photos") : section === "store" ? tr("Apps") : section === "folders" ? tr("Folders") : section === "accessories" ? tr("Remotes and gamepads") : tr("Music")}</div>
            <div className="flex items-center gap-8">
              {active && (
                <span className="flex items-center gap-4 text-[26px] text-white/80">
                  <TvAvatar avatar={active.avatar} color={active.color} size={56} />{active.name}
                  {active.minutesLeft >= 0 && <span className="flex items-center gap-2 text-[22px] text-white/55"><Hourglass size={22} />{minutesText(active.minutesLeft)}</span>}
                </span>
              )}
              <Clock />
            </div>
          </header>
          {section === "home" && (
            <div className="space-y-10">
              {!!cw.length && (
                <section>
                  <h2 className="mb-4 text-[26px] font-medium text-white/70">{tr("Continue watching")}</h2>
                  <div className="flex gap-8">
                    {cw.map(({ item, pos }, i) => (
                      <button key={item.path} onClick={() => setCast({ path: item.path, start: pos.at })}
                        className={cx("relative h-[150px] w-[266px] shrink-0 overflow-hidden rounded-2xl bg-white/10 text-left transition", isSel("cw", i) ? "z-10 scale-110 ring-4 ring-white" : "opacity-90")}>
                        {item.tmdbId ? <img src={`/api/cinema/poster/${item.tmdbId}`} alt="" className="absolute inset-0 h-full w-full object-cover opacity-60" /> : null}
                        <span className="absolute inset-x-4 bottom-5 line-clamp-2 text-[22px] font-medium">{item.title}</span>
                        <span className="absolute inset-x-0 bottom-0 h-1.5 bg-black/50"><span className="block h-full bg-accent" style={{ width: `${Math.min(100, Math.round((pos.at / Math.max(1, pos.dur)) * 100))}%` }} /></span>
                      </button>
                    ))}
                  </div>
                </section>
              )}
              <section className="flex gap-8">
                {tiles.map((t, i) => (
                  <button key={t.id} onClick={() => { setHomeSel({ row: rows.findIndex((r) => r.key === "media"), col: i }); openTile(t.id); }}
                    className={cx("flex h-[150px] w-[266px] shrink-0 flex-col items-center justify-center gap-3 rounded-2xl text-[26px] font-medium transition", isSel("media", i) ? "z-10 scale-110 bg-white text-black ring-4 ring-accent" : "bg-white/10 text-white/85")}>
                    {t.icon}{t.label}
                  </button>
                ))}
              </section>
              <section>
                <h2 className="mb-4 text-[26px] font-medium text-white/70">{tr("Apps")}</h2>
                <div className="flex flex-wrap gap-8">
                  {rowApps.map((a, i) => (
                    <div key={a.id} className={cx(a.missing && "opacity-50")}>
                      <AppTile app={a} selected={isSel("apps", i)} onClick={() => launch(a)} />
                    </div>
                  ))}
                  {storeOpen && (
                    <button onClick={() => setSection("store")}
                      className={cx("flex h-[150px] w-[266px] shrink-0 flex-col items-center justify-center gap-3 rounded-2xl border-2 border-dashed border-white/30 text-[24px] text-white/80 transition", isSel("apps", rowApps.length) && "z-10 scale-110 border-solid border-white bg-white/10")}>
                      <LayoutGrid size={44} />{tr("Add apps")}
                    </button>
                  )}
                </div>
              </section>
              <TvLists />
              <TvJournal />
              <TvNews />
              <TvFamilyAlbums active={section === "home" && famFocus && !nowOpen && !cast && !idle && !askProfile && !timeUp} onLeave={(k) => { if (k === "up" || k === "back") setFamFocus(false); }} />
              <p className="min-h-[34px] text-[22px] text-white/45">
                {selApp?.removed ? appNotes(selApp)[0] : selApp?.drm ? drmNote(!!apps.data?.widevine) : tr("Arrows to choose, OK to open, Back to come back here. In an app, hold Back (or press Home) to come back.")}
              </p>
              <NowPlayingCard className="max-w-[760px]" />
            </div>
          )}
          {section === "store" && <TvStore info={apps.data} active={!nowOpen && !idle} onExit={goHome} send={(op, id) => sendWS({ row: { op, id } })} onCheck={() => sendWS({ check: true })} checkResult={checkResult} />}
          {section === "photos" && <TvPhotos active={!nowOpen && !idle} onExit={goHome} onSlideshow={setSlideshow} />}
          {section === "folders" && <TvFolders active={!nowOpen && !idle && !askProfile && !timeUp && !welcome} onExit={goHome} onSlideshow={setSlideshow} />}
          {section === "accessories" && <TvAccessories title={false} active={!nowOpen && !idle && !askProfile && !timeUp && !welcome} onExit={goHome} />}
          {section === "music" && <TvMusic active={!nowOpen && !idle} onExit={goHome} onNowPlaying={() => setNowOpen(true)} />}
        </div>
      )}
      {nowOpen && <NowPlaying onClose={() => setNowOpen(false)} />}
      {cast && <CastVideo path={cast.path} start={cast.start} onClose={() => setCast(null)} />}
      {opening && (
        <div className="fixed inset-0 z-[8800] flex flex-col items-center justify-center gap-8 bg-neutral-950">
          <AppTile app={opening} />
          <p className="text-[28px] text-white/70">{tr("Opening {0}…", opening.name)}</p>
          {opening.drm && <p className="max-w-[1100px] text-center text-[22px] text-white/50">{drmNote(!!apps.data?.widevine)}</p>}
        </div>
      )}
      {appError && (
        <div className="fixed inset-x-0 bottom-12 z-[8900] mx-auto flex max-w-[1300px] items-center gap-4 rounded-2xl bg-amber-500/95 px-8 py-5 text-[24px] text-black shadow-2xl">
          <TriangleAlert size={30} className="shrink-0" />{appError}
        </div>
      )}
      {vol.shown > 0 && (
        <div className="fixed right-12 top-12 z-[8900] flex items-center gap-4 rounded-2xl bg-black/80 px-7 py-4 text-[26px] text-white shadow-2xl">
          {vol.muted || vol.level === 0 ? <VolumeX size={32} /> : <Volume2 size={32} />}
          <div className="h-2 w-64 rounded bg-white/25"><div className="h-2 rounded bg-white" style={{ width: `${vol.muted ? 0 : vol.level * 100}%` }} /></div>
          <span className="w-20 text-right tabular-nums">{vol.muted ? tr("Muted") : `${Math.round(vol.level * 100)} %`}</span>
        </div>
      )}
      {askProfile && prof && !timeUp && (
        <WhoIsWatching data={prof} onChosen={() => { profileChanged.current(); setHomeSel({ row: 0, col: 0 }); goHome(); }} onBack={active ? goHome : undefined} />
      )}
      {timeUp && <TimeUp name={timeUp} onDone={() => setTimeUp("")} />}
      {timeLeft > 0 && (
        <div className="fixed inset-x-0 bottom-12 z-[8900] mx-auto flex max-w-[1000px] items-center gap-4 rounded-2xl bg-white/95 px-8 py-5 text-[26px] text-black shadow-2xl">
          <Hourglass size={30} className="shrink-0" />{tr("Screen time: {0}", minutesText(timeLeft))}
        </div>
      )}
      {alert && <TvAlertCard alert={alert} />}
      {welcome && <TvWelcome info={welcome} />}
      {idle && <TvScreensaver posters={askProfile ? [] : lib.data?.items ?? []} />}
    </div>
  );
}

function Clock() {
  const saver = useQuery({ queryKey: ["tv-saver"], queryFn: () => api.get<SaverInfo>("/api/hdmi/screensaver"), refetchInterval: 10 * 60 * 1000, retry: false });
  const [now, setNow] = useState(() => new Date());
  useEffect(() => { const t = setInterval(() => setNow(new Date()), 10000); return () => clearInterval(t); }, []);
  return <div className="text-[30px] tabular-nums text-white/70">{now.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit", hour12: !!saver.data?.clock12 })}</div>;
}

/** A video sent from a phone ("Play on the TV"): full screen, Back stops it. */
function CastVideo({ path, start, onClose }: { path: string; start: number; onClose: () => void }) {
  useTvKeys((k) => { if (k === "back") { onClose(); return true; } });
  const name = path.split("/").pop() ?? "";
  return (
    <div className="fixed inset-0 z-[8500] bg-black">
      <ProbedVideo path={path} start={start} title={name} tv className="h-full w-full" onEnded={onClose} />
    </div>
  );
}
