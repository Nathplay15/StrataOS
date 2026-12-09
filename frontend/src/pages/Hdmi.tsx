import { useCallback, useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Clapperboard, Images, ListMusic, Music2 } from "lucide-react";
import { api, q, setBearerToken, wsURL } from "../lib/api";
import { cx } from "../lib/format";
import { locale, tr } from "../lib/i18n";
import { caps } from "../components/files/MediaPlayer";
import { CinemaTab, type CinemaItem } from "./media/Cinema";
import { dialogOpen, remoteKeyEvent, tvKey, useGamepadKeys, useTvKeys } from "./tv/keys";
import { MusicPlayerProvider, NowPlaying, NowPlayingCard, TvMusic, useMusicPlayer } from "./tv/TvMusic";
import { TvPhotos } from "./tv/TvPhotos";
import { TvScreensaver, type SaverInfo } from "./tv/TvScreensaver";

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

type Section = "home" | "cinema" | "photos" | "music";
type Report = { state: string; now: { kind: string; title: string; artist?: string; album?: string; at: number; duration: number; paused: boolean } | null };

const IDLE_MS = 5 * 60 * 1000;

function TvMenu({ token }: { token: string }) {
  const [section, setSection] = useState<Section>("home");
  const [homeSel, setHomeSel] = useState(0);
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
  const lib = useQuery({ queryKey: ["cinema"], queryFn: () => api.get<{ items: CinemaItem[] }>("/api/cinema"), staleTime: 60000 });
  useGamepadKeys();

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
            const m = JSON.parse(text) as { play?: string; start?: number };
            if (m.play) setCast({ path: m.play, start: m.start ?? 0 });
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
        r = { state: "playing", now: { kind: "video", title, at: v.currentTime || 0, duration: v.duration || 0, paused: v.paused } };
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
        else if (k === "rewind") v.currentTime = Math.max(0, v.currentTime - 15);
        else if (k === "forward") v.currentTime = v.currentTime + 30;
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

  const goHome = useCallback(() => { setSection("home"); setNowOpen(false); setCast(null); }, []);
  // Home: anywhere, back to the menu; Back in the cinema (no dialog open).
  useTvKeys((k) => {
    if (k === "home") { if (dialogOpen()) window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })); goHome(); return true; }
    if (section === "cinema" && k === "back" && !cast) { goHome(); return true; }
  });

  const tiles: { id: Section | "now"; label: string; icon: React.ReactNode }[] = [
    { id: "cinema", label: tr("Films and series"), icon: <Clapperboard size={96} /> },
    { id: "photos", label: tr("Photos"), icon: <Images size={96} /> },
    { id: "music", label: tr("Music"), icon: <Music2 size={96} /> },
  ];
  if (player.queue.length) tiles.push({ id: "now", label: tr("Now playing"), icon: <ListMusic size={96} /> });
  const openTile = (id: Section | "now") => { if (id === "now") setNowOpen(true); else setSection(id); };
  useTvKeys((k) => {
    if (k === "left") { setHomeSel((i) => Math.max(0, i - 1)); return true; }
    if (k === "right") { setHomeSel((i) => Math.min(tiles.length - 1, i + 1)); return true; }
    if (k === "ok") { const t = tiles[Math.min(homeSel, tiles.length - 1)]; if (t) openTile(t.id); return true; }
  }, section === "home" && !nowOpen && !cast && !idle);

  return (
    <div className="fixed inset-0 overflow-auto bg-neutral-950 text-white">
      {section === "cinema" ? (
        <div style={{ zoom: 1.6 }}>
          <div className="mx-auto max-w-[1700px] p-6"><CinemaTab admin={false} tv /></div>
        </div>
      ) : (
        <div className="mx-auto max-w-[1800px] px-16 py-12">
          <header className="mb-12 flex items-center justify-between">
            <div className="text-[34px] font-semibold">{section === "home" ? "StrataOS" : section === "photos" ? tr("Photos") : tr("Music")}</div>
            <Clock />
          </header>
          {section === "home" && (
            <div>
              <div className="grid grid-cols-4 gap-10">
                {tiles.map((t, i) => (
                  <button key={t.id} onClick={() => { setHomeSel(i); openTile(t.id); }}
                    className={cx("flex aspect-[4/3] flex-col items-center justify-center gap-6 rounded-3xl text-[34px] font-medium transition", homeSel === i ? "scale-105 bg-white text-black ring-4 ring-accent" : "bg-white/10 text-white/85")}>
                    {t.icon}{t.label}
                  </button>
                ))}
              </div>
              <p className="mt-12 text-[22px] text-white/45">{tr("Arrows to choose, OK to open, Back to come back here.")}</p>
              <NowPlayingCard className="mt-10 max-w-[760px]" />
            </div>
          )}
          {section === "photos" && <TvPhotos active={!nowOpen && !idle} onExit={goHome} onSlideshow={setSlideshow} />}
          {section === "music" && <TvMusic active={!nowOpen && !idle} onExit={goHome} onNowPlaying={() => setNowOpen(true)} />}
        </div>
      )}
      {nowOpen && <NowPlaying onClose={() => setNowOpen(false)} />}
      {cast && <CastVideo path={cast.path} start={cast.start} onClose={() => setCast(null)} />}
      {idle && <TvScreensaver posters={lib.data?.items ?? []} />}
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
      <video key={path} data-title={name} autoPlay controls className="h-full w-full" onEnded={onClose}
        src={`/api/files/play${q({ path, start: start || undefined, ...caps })}`} />
    </div>
  );
}
