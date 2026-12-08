import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Disc3, ListMusic, Mic2, Pause, Play, SkipBack, SkipForward } from "lucide-react";
import { api, q } from "../../lib/api";
import { cx } from "../../lib/format";
import { tr, trn } from "../../lib/i18n";
import { gridMove, useTvKeys, type TvKey } from "./keys";

export type TvTrack = { id: string; title: string; artist: string; album: string; albumId: string; track: number; disc: number; duration: number; path: string };
type TvAlbum = { id: string; name: string; artist: string; year?: number; tracks: number; cover: string };
type TvArtist = { id: string; name: string; albums: number; cover: string };
type TvPlaylist = { id: string; name: string; tracks: number; cover: string };
type TvMusicLib = { installed: boolean; reachable: boolean; albums: TvAlbum[]; artists: TvArtist[]; playlists: TvPlaylist[] };

export const coverURL = (id: string) => `/api/tv/music/cover/${encodeURIComponent(id)}`;
const clock = (t: number) => (isFinite(t) && t > 0 ? `${Math.floor(t / 60)}:${String(Math.floor(t % 60)).padStart(2, "0")}` : "0:00");

type Player = {
  queue: TvTrack[]; index: number; playing: boolean; at: number; duration: number;
  start: (tracks: TvTrack[], from?: number) => void; toggle: () => void; next: () => void; prev: () => void; stop: () => void;
};

const PlayerCtx = createContext<Player | null>(null);
export const useMusicPlayer = () => useContext(PlayerCtx)!;

/** The music of the TV: one audio element for the whole menu, so a song
 * keeps playing while the photos or the films are browsed. */
export function MusicPlayerProvider({ children }: { children: ReactNode }) {
  const audio = useRef<HTMLAudioElement>(null);
  const [queue, setQueue] = useState<TvTrack[]>([]);
  const [index, setIndex] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [at, setAt] = useState(0);
  const [duration, setDuration] = useState(0);
  const cur = queue[index];
  useEffect(() => {
    const a = audio.current;
    if (!a) return;
    if (!cur) { a.removeAttribute("src"); a.load(); return; }
    a.src = `/api/files/play${q({ path: cur.path })}`;
    a.play().catch(() => setPlaying(false));
  }, [cur]);
  const start = useCallback((tracks: TvTrack[], from = 0) => { setQueue(tracks); setIndex(from); setAt(0); }, []);
  const next = useCallback(() => setIndex((i) => (i + 1 < queue.length ? i + 1 : i)), [queue.length]);
  const prev = useCallback(() => {
    const a = audio.current;
    if (a && a.currentTime > 5) { a.currentTime = 0; return; }
    setIndex((i) => Math.max(0, i - 1));
  }, []);
  const toggle = useCallback(() => {
    const a = audio.current;
    if (!a || !cur) return;
    if (a.paused) a.play().catch(() => {}); else a.pause();
  }, [cur]);
  const stop = useCallback(() => { setQueue([]); setIndex(0); setPlaying(false); setAt(0); setDuration(0); }, []);
  const value = useMemo(() => ({ queue, index, playing, at, duration, start, toggle, next, prev, stop }), [queue, index, playing, at, duration, start, toggle, next, prev, stop]);
  return (
    <PlayerCtx.Provider value={value}>
      {children}
      <audio ref={audio} preload="auto"
        onPlay={() => setPlaying(true)} onPause={() => setPlaying(false)}
        onTimeUpdate={(e) => setAt(e.currentTarget.currentTime)}
        onDurationChange={(e) => setDuration(e.currentTarget.duration || cur?.duration || 0)}
        onEnded={() => { if (index + 1 < queue.length) setIndex(index + 1); else setPlaying(false); }} />
    </PlayerCtx.Provider>
  );
}

function Cover({ id, className, round }: { id?: string; className?: string; round?: boolean }) {
  const [broken, setBroken] = useState(false);
  useEffect(() => setBroken(false), [id]);
  if (!id || broken) return <div className={cx("flex items-center justify-center bg-white/10 text-white/40", round ? "rounded-full" : "rounded-xl", className)}><Disc3 size={48} /></div>;
  return <img src={coverURL(id)} alt="" loading="lazy" onError={() => setBroken(true)} className={cx("object-cover", round ? "rounded-full" : "rounded-xl", className)} />;
}

/** The full-screen "now playing" view: cover, title, progress. */
export function NowPlaying({ onClose }: { onClose: () => void }) {
  const p = useMusicPlayer();
  const cur = p.queue[p.index];
  useTvKeys((k) => {
    switch (k) {
      case "back": onClose(); return true;
      case "ok": case "playpause": case "play": case "pause": p.toggle(); return true;
      case "right": case "next": p.next(); return true;
      case "left": case "prev": p.prev(); return true;
      case "stop": p.stop(); onClose(); return true;
    }
  });
  useEffect(() => { if (!cur) onClose(); }, [cur, onClose]);
  if (!cur) return null;
  const upNext = p.queue.slice(p.index + 1, p.index + 4);
  return (
    <div className="fixed inset-0 z-[8000] flex items-center justify-center gap-16 bg-gradient-to-br from-neutral-900 to-black px-24 text-white">
      <Cover id={cur.id} className="h-[460px] w-[460px] shrink-0 shadow-2xl" />
      <div className="min-w-0 max-w-[900px] flex-1">
        <div className="text-[20px] uppercase tracking-widest text-white/50">{tr("Now playing")}</div>
        <div className="mt-3 truncate text-[56px] font-semibold leading-tight">{cur.title}</div>
        <div className="mt-2 truncate text-[30px] text-white/75">{[cur.artist, cur.album].filter(Boolean).join(" · ")}</div>
        <div className="mt-10 flex items-center gap-4 text-[22px] tabular-nums text-white/70">
          <span>{clock(p.at)}</span>
          <div className="h-2 flex-1 rounded-full bg-white/15"><div className="h-2 rounded-full bg-white" style={{ width: `${p.duration ? Math.min(100, (p.at / p.duration) * 100) : 0}%` }} /></div>
          <span>{clock(p.duration || cur.duration)}</span>
        </div>
        <div className="mt-8 flex items-center gap-10 text-white/85">
          <SkipBack size={44} />
          {p.playing ? <Pause size={60} /> : <Play size={60} />}
          <SkipForward size={44} />
        </div>
        {!!upNext.length && (
          <div className="mt-10 text-[20px] text-white/55">
            <div className="mb-2 uppercase tracking-widest">{tr("Up next")}</div>
            {upNext.map((t) => <div key={t.id + t.path} className="truncate">{t.title}{t.artist ? ` · ${t.artist}` : ""}</div>)}
          </div>
        )}
        <div className="mt-10 text-[18px] text-white/40">{tr("OK: pause · ← →: previous and next song · Back: browse while it plays")}</div>
      </div>
    </div>
  );
}

/** A small card of the song playing (menu and screen saver). */
export function NowPlayingCard({ className }: { className?: string }) {
  const p = useMusicPlayer();
  const cur = p.queue[p.index];
  if (!cur) return null;
  return (
    <div className={cx("flex items-center gap-4 rounded-2xl bg-black/60 p-4 text-white backdrop-blur", className)}>
      <Cover id={cur.id} className="h-20 w-20 shrink-0" />
      <div className="min-w-0">
        <div className="truncate text-[24px] font-medium">{cur.title}</div>
        <div className="truncate text-[18px] text-white/70">{[cur.artist, cur.album].filter(Boolean).join(" · ")}</div>
        <div className="mt-1 flex items-center gap-2 text-[16px] tabular-nums text-white/60">{p.playing ? <Play size={14} /> : <Pause size={14} />}{clock(p.at)} / {clock(p.duration || cur.duration)}</div>
      </div>
    </div>
  );
}

type MusicTab = "albums" | "artists" | "playlists";
const COLS = 6;

/** Music on the TV: albums, artists and playlists of the music library
 * (OwnTone), only what the TV account may read; OK plays. */
export function TvMusic({ active, onExit, onNowPlaying }: { active: boolean; onExit: () => void; onNowPlaying: () => void }) {
  const lib = useQuery({ queryKey: ["tv-music"], queryFn: () => api.get<TvMusicLib>("/api/tv/music"), staleTime: 60000 });
  const player = useMusicPlayer();
  const [tab, setTab] = useState<MusicTab>("albums");
  const [inTabs, setInTabs] = useState(false);
  const [sel, setSel] = useState(0);
  const [err, setErr] = useState("");
  const refs = useRef(new Map<number, HTMLElement>());
  const d = lib.data;
  type Entry = { key: string; title: string; sub: string; cover: string; round?: boolean; load: () => Promise<{ tracks: TvTrack[] }> };
  const entries: Entry[] = !d ? [] : tab === "albums"
    ? d.albums.map((a) => ({ key: a.id, title: a.name, sub: a.artist, cover: a.cover, load: () => api.get<{ tracks: TvTrack[] }>(`/api/tv/music/tracks${q({ album: a.id })}`) }))
    : tab === "artists"
      ? d.artists.map((a) => ({ key: a.id, title: a.name, sub: trn(a.albums, "{0} album", "{0} albums"), cover: a.cover, round: true, load: () => api.get<{ tracks: TvTrack[] }>(`/api/tv/music/tracks${q({ artist: a.id })}`) }))
      : d.playlists.map((p) => ({ key: p.id, title: p.name, sub: trn(p.tracks, "{0} song", "{0} songs"), cover: p.cover, load: () => api.get<{ tracks: TvTrack[] }>(`/api/tv/music/tracks${q({ playlist: p.id })}`) }));
  useEffect(() => { refs.current.get(sel)?.scrollIntoView({ block: "nearest" }); }, [sel, tab]);
  const tabs: MusicTab[] = ["albums", "artists", "playlists"];
  const open = (e: Entry) => {
    setErr("");
    e.load().then((r) => {
      if (!r.tracks.length) { setErr(tr("Nothing to play here.")); return; }
      player.start(r.tracks);
      onNowPlaying();
    }).catch((x: Error) => setErr(x.message));
  };
  useTvKeys((k: TvKey) => {
    if (k === "back") { if (inTabs || !entries.length) onExit(); else setInTabs(true); return true; }
    if (inTabs) {
      const i = tabs.indexOf(tab);
      if (k === "left") { setTab(tabs[Math.max(0, i - 1)]); setSel(0); return true; }
      if (k === "right") { setTab(tabs[Math.min(tabs.length - 1, i + 1)]); setSel(0); return true; }
      if ((k === "down" || k === "ok") && entries.length) { setInTabs(false); return true; }
      return true;
    }
    if (k === "up" && sel < COLS) { setInTabs(true); return true; }
    if (k === "ok") { if (entries[sel]) open(entries[sel]); return true; }
    if (["up", "down", "left", "right"].includes(k)) { setSel(gridMove(sel, k, COLS, entries.length)); return true; }
  }, active);
  const label: Record<MusicTab, string> = { albums: tr("Albums"), artists: tr("Artists"), playlists: tr("Playlists") };
  return (
    <div>
      <div className="mb-8 flex items-center gap-4">
        {tabs.map((t) => (
          <button key={t} onClick={() => { setTab(t); setSel(0); setInTabs(false); }}
            className={cx("rounded-full px-7 py-3 text-[26px]", tab === t ? "bg-white text-black" : "bg-white/10 text-white/80", inTabs && tab === t && "ring-4 ring-accent")}>
            {label[t]}
          </button>
        ))}
        {player.queue.length > 0 && <button onClick={onNowPlaying} className="ml-auto flex items-center gap-2 rounded-full bg-white/10 px-6 py-3 text-[22px] text-white/80"><ListMusic size={24} />{tr("Now playing")}</button>}
      </div>
      {lib.isLoading && <div className="text-[26px] text-white/60">{tr("Loading…")}</div>}
      {d && !d.installed && <TvMessage icon={<Mic2 size={56} />} text={tr("The music library is not set up yet: an administrator installs the OwnTone app and chooses the music folders (Media page).")} />}
      {d && d.installed && !d.reachable && <TvMessage icon={<Mic2 size={56} />} text={tr("The music server does not answer: is the OwnTone app running?")} />}
      {d && d.reachable && !entries.length && <TvMessage icon={<Disc3 size={56} />} text={tab === "playlists" ? tr("No playlist.") : tr("No music this TV may play yet.")} />}
      {err && <div className="mb-4 text-[22px] text-warn">{err}</div>}
      <div className="grid grid-cols-6 gap-6">
        {entries.map((e, i) => (
          <button key={e.key} ref={(el) => { if (el) refs.current.set(i, el); else refs.current.delete(i); }} onClick={() => { setSel(i); open(e); }}
            className={cx("rounded-2xl p-3 text-left transition", !inTabs && sel === i ? "scale-105 bg-white/15 ring-4 ring-accent" : "bg-white/5")}>
            <Cover id={e.cover} round={e.round} className="aspect-square w-full" />
            <div className="mt-3 truncate text-[22px] font-medium">{e.title || tr("Unknown")}</div>
            <div className="truncate text-[18px] text-white/60">{e.sub}</div>
          </button>
        ))}
      </div>
    </div>
  );
}

export function TvMessage({ icon, text }: { icon: ReactNode; text: string }) {
  return (
    <div className="flex flex-col items-center gap-6 py-24 text-center text-white/70">
      {icon}
      <p className="max-w-[1100px] text-[28px]">{text}</p>
    </div>
  );
}
