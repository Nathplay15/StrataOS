// The Music app: the family music library (api/h_music.go). Albums with
// their covers, artists, songs, playlists and favourites of each account;
// a player at the bottom of the page (queue, shuffle, repeat, the phone's
// lock-screen controls), and playback on a TV or a speaker of the home
// through the casting of the Media app, or on the OwnTone speakers. Every
// account only sees the songs of the shared folders it may read.
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowDown, ArrowLeft, ArrowUp, Cast as CastIcon, Disc3, Heart, ListMusic, ListPlus, Mic2, Music as MusicIcon, Pause, Pencil, Play, Plus, RefreshCcw,
  Repeat, Repeat1, Search, Settings, Share2, Shuffle, SkipBack, SkipForward, Speaker, Trash2, Users, Volume2, X,
} from "lucide-react";
import { api, q as qs } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { cx } from "../lib/format";
import { tr, trn } from "../lib/i18n";
import { castEnded, clock, current, emptyQueue, enqueue, hoursMinutes, makeQueue, move, nextPos, prevPos, setShuffle, upcoming, type Queue, type Repeat as RepeatMode } from "../lib/music";
import { AppLink } from "../components/AppLink";
import { ReceiverIcon, useReceivers, type CastSession } from "../components/Cast";
import { Badge, Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";

interface Track {
  id: string; title: string; artist: string; album: string; albumId: string; artistId: string;
  track: number; disc: number; year: number; genre: string; duration: number; path: string; favorite: boolean;
}
interface Album { id: string; name: string; artist: string; artistId: string; year?: number; tracks: number; duration: number; cover: string }
interface Artist { id: string; name: string; albums: number; tracks: number; cover: string }
interface Library { albums: Album[]; artists: Artist[]; count: number; scanning: boolean; folders: string[]; tags: boolean; speakers: boolean; updated?: string; total?: number }
interface Playlist {
  id: string; name: string; description: string; owner: string; mine: boolean; shared: boolean; canEdit: boolean;
  count: number; duration: number; hidden: number; cover: string; updated: string; rev: number;
  share?: { users: string[]; groups: string[]; edit?: boolean }; tracks?: Track[];
}
interface Settings { off: boolean; shares: string[]; folders: string[]; available: string[]; count: number; playlists: number; tags: boolean; toolsInstallable: boolean }

type View =
  | { kind: "albums" } | { kind: "artists" } | { kind: "songs" } | { kind: "playlists" } | { kind: "favorites" }
  | { kind: "album"; album: Album } | { kind: "artist"; artist: Artist } | { kind: "playlist"; id: string };
type Tab = "albums" | "artists" | "songs" | "playlists" | "favorites";

const coverURL = (trackId: string) => `/api/music/cover/${encodeURIComponent(trackId)}`;
const playURL = (trackId: string) => `/api/music/play/${encodeURIComponent(trackId)}`;
const unknown = (s: string, fallback: string) => s || fallback;

function length(sec: number): string {
  const [h, m] = hoursMinutes(sec);
  return h ? tr("{0} h {1} min", h, m) : tr("{0} min", m);
}

/** A cover, or a disc when the song has none. */
function Cover({ id, className, round }: { id?: string; className?: string; round?: boolean }) {
  const [failed, setFailed] = useState(false);
  useEffect(() => setFailed(false), [id]);
  return (
    <div className={cx("flex shrink-0 items-center justify-center overflow-hidden bg-panel-2 text-muted", round ? "rounded-full" : "rounded-lg", className)}>
      {id && !failed ? <img src={coverURL(id)} alt="" loading="lazy" className="h-full w-full object-cover" onError={() => setFailed(true)} /> : round ? <Mic2 size={22} /> : <Disc3 size={22} />}
    </div>
  );
}

/* ---------- The player ---------- */

type Output = { kind: "local" } | { kind: "cast"; receiver: string; name: string };

interface Player {
  queue: Queue<Track>;
  playing: boolean;
  at: number;
  duration: number;
  shuffle: boolean;
  repeat: RepeatMode;
  output: Output;
  play: (tracks: Track[], start?: number, shuffle?: boolean) => void;
  add: (tracks: Track[], next: boolean) => void;
  jump: (pos: number) => void;
  toggle: () => void;
  next: () => void;
  prev: () => void;
  seek: (t: number) => void;
  setShuffle: (on: boolean) => void;
  setRepeat: (r: RepeatMode) => void;
  setOutput: (o: Output) => void;
  volume: number;
  setVolume: (v: number, commit?: boolean) => void;
  error: unknown;
}

function usePlayer(): [Player, ReactNode] {
  const audio = useRef<HTMLAudioElement>(null);
  const [queue, setQueue] = useState<Queue<Track>>(emptyQueue);
  const [playing, setPlaying] = useState(false);
  const [at, setAt] = useState(0);
  const [duration, setDuration] = useState(0);
  const [shuffle, setShuf] = useState(false);
  const [repeat, setRepeat] = useState<RepeatMode>("off");
  const [output, setOut] = useState<Output>({ kind: "local" });
  const [volume, setVol] = useState(() => Number(localStorage.getItem("strata-music-volume") ?? 80));
  const [error, setError] = useState<unknown>(null);
  const [session, setSession] = useState<string | null>(null);
  const lastStatus = useRef<CastSession["receivers"][number]["status"] | undefined>(undefined);
  const cur = current(queue);

  const go = useCallback((ended: boolean, back = false) => {
    setQueue((qq) => {
      const p = back ? prevPos(qq, repeat) : nextPos(qq, repeat, ended);
      if (p < 0) { setPlaying(false); return qq; }
      if (p === qq.pos && audio.current && output.kind === "local") { audio.current.currentTime = 0; void audio.current.play().catch(() => {}); }
      return { ...qq, pos: p };
    });
  }, [repeat, output.kind]);

  // Local playback: the song in the audio element of this page.
  useEffect(() => {
    const a = audio.current;
    if (!a) return;
    if (!cur || output.kind !== "local") { a.pause(); if (!cur) { a.removeAttribute("src"); a.load(); } return; }
    if (a.dataset.id !== cur.id) {
      a.dataset.id = cur.id;
      a.src = playURL(cur.id);
      setAt(0);
      setDuration(cur.duration);
    }
    void a.play().catch(() => setPlaying(false));
  }, [cur, output.kind]);
  useEffect(() => { if (audio.current) audio.current.volume = volume / 100; localStorage.setItem("strata-music-volume", String(volume)); }, [volume]);

  // Cast playback: the song is sent to the receiver; the next one when it ends.
  const castStart = useCallback(async (t: Track, receiver: string) => {
    setError(null);
    try {
      if (session) await api.del(`/api/media/cast/sessions/${session}`).catch(() => {});
      const s = await api.post<CastSession>("/api/media/cast", { path: t.path, receivers: [receiver] });
      lastStatus.current = undefined;
      setSession(s.id);
      setPlaying(true);
    } catch (e) {
      setError(e);
      setPlaying(false);
    }
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session]);
  const castID = output.kind === "cast" ? output.receiver : "";
  useEffect(() => {
    if (castID && cur) void castStart(cur, castID);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cur?.id, queue.pos, castID]);
  const sessions = useQuery({
    queryKey: ["cast-sessions"], queryFn: () => api.get<{ sessions: CastSession[] }>("/api/media/cast/sessions"),
    enabled: !!session && output.kind === "cast", refetchInterval: 2000,
  });
  useEffect(() => {
    if (!session || output.kind !== "cast") return;
    const s = sessions.data?.sessions.find((x) => x.id === session);
    const st = s?.receivers[0]?.status;
    if (!st) return;
    setAt(st.position);
    if (st.duration > 0) setDuration(st.duration);
    setPlaying(st.state === "PLAYING" || st.state === "BUFFERING");
    if (castEnded(lastStatus.current, st)) { lastStatus.current = undefined; go(true); return; }
    lastStatus.current = st;
  }, [sessions.data, session, output.kind, go]);
  const castCtl = (action: string, value?: number) => session && api.post(`/api/media/cast/sessions/${session}/control`, { action, value }).catch(setError);

  const setOutput = useCallback((o: Output) => {
    if (o.kind === "local" && session) { void api.del(`/api/media/cast/sessions/${session}`).catch(() => {}); setSession(null); }
    if (o.kind === "cast") audio.current?.pause();
    setOut(o);
  }, [session]);

  // The lock screen and the media keys of the phone or computer.
  useEffect(() => {
    if (!("mediaSession" in navigator) || !cur) return;
    navigator.mediaSession.metadata = new MediaMetadata({ title: cur.title, artist: cur.artist, album: cur.album, artwork: [{ src: coverURL(cur.id), sizes: "600x600", type: "image/jpeg" }] });
  }, [cur]);

  const p: Player = {
    queue, playing, at, duration, shuffle, repeat, output, volume, error,
    play: (tracks, start = 0, sh = shuffle) => { if (!tracks.length) return; setShuf(sh); setQueue(makeQueue(tracks, start, sh)); if (audio.current) audio.current.dataset.id = ""; },
    add: (tracks, nxt) => setQueue((qq) => enqueue(qq, tracks, nxt)),
    jump: (pos) => setQueue((qq) => ({ ...qq, pos })),
    toggle: () => {
      if (output.kind === "cast") { void castCtl(playing ? "pause" : "play"); setPlaying(!playing); return; }
      const a = audio.current;
      if (!a || !cur) return;
      if (a.paused) void a.play().catch(() => {}); else a.pause();
    },
    next: () => go(false),
    prev: () => {
      if (output.kind === "local" && audio.current && audio.current.currentTime > 5) { audio.current.currentTime = 0; return; }
      go(false, true);
    },
    seek: (t) => { if (output.kind === "cast") void castCtl("seek", t); else if (audio.current) audio.current.currentTime = t; setAt(t); },
    setShuffle: (on) => { setShuf(on); setQueue((qq) => setShuffle(qq, on)); },
    setRepeat, setOutput,
    setVolume: (v, commit) => { setVol(v); if (commit && output.kind === "cast") void castCtl("volume", v); },
  };
  const ref = useRef(p);
  ref.current = p;
  useEffect(() => {
    if (!("mediaSession" in navigator)) return;
    const ms = navigator.mediaSession;
    ms.setActionHandler("play", () => ref.current.toggle());
    ms.setActionHandler("pause", () => ref.current.toggle());
    ms.setActionHandler("nexttrack", () => ref.current.next());
    ms.setActionHandler("previoustrack", () => ref.current.prev());
    return () => { for (const a of ["play", "pause", "nexttrack", "previoustrack"] as const) ms.setActionHandler(a, null); };
  }, []);
  // Stop the cast when the page closes.
  useEffect(() => () => { if (ref.current.output.kind === "cast" && session) void api.del(`/api/media/cast/sessions/${session}`).catch(() => {}); }, [session]);

  const el = (
    <audio ref={audio} preload="auto" onPlay={() => setPlaying(true)} onPause={() => setPlaying(false)}
      onTimeUpdate={(e) => setAt(e.currentTarget.currentTime)} onDurationChange={(e) => isFinite(e.currentTarget.duration) && setDuration(e.currentTarget.duration)}
      onEnded={() => go(true)} onError={() => { if (cur) setError(new Error(tr("This song cannot be played here."))); }} />
  );
  return [p, el];
}

function OutputMenu({ p, speakers, onClose }: { p: Player; speakers: boolean; onClose: () => void }) {
  const rec = useReceivers();
  const { toast } = useUI();
  const send = useAction(() => api.post<{ queued: number; missing: number }>("/api/music/speakers", { tracks: upcoming(p.queue, 500).map((t) => t.id) }), {
    onDone: (r) => { toast(r.missing ? tr("{0} songs sent to the speakers ({1} unknown to the speakers' music server).", r.queued, r.missing) : tr("{0} songs sent to the speakers.", r.queued)); if (p.playing) p.toggle(); onClose(); },
  });
  const list = rec.data?.receivers ?? [];
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><CastIcon size={16} />{tr("Play on")}</span>}>
      <div className="space-y-3 text-[13.5px]">
        <button className={cx("flex w-full items-center gap-3 rounded-lg border px-3 py-2.5 text-left", p.output.kind === "local" ? "border-accent" : "border-line")} onClick={() => { p.setOutput({ kind: "local" }); onClose(); }}>
          <Volume2 size={16} className="text-muted" /><span className="flex-1 font-medium">{tr("This device")}</span>
        </button>
        <div className="flex items-center justify-between pt-1">
          <span className="text-[12.5px] font-medium text-muted">{tr("TVs and speakers of the home")}</span>
          <Button size="sm" variant="ghost" icon={<RefreshCcw size={14} />} loading={rec.isFetching} onClick={rec.rescan}>{tr("Search again")}</Button>
        </div>
        {rec.isLoading ? <Spinner label={tr("Searching for TVs and speakers…")} /> : !list.length ? (
          <p className="text-[12.5px] text-muted">{tr("No TV or speaker found. Chromecast devices and DLNA TVs must be switched on and on the same network as the NAS.")}</p>
        ) : list.map((r) => (
          <button key={r.id} className={cx("flex w-full items-center gap-3 rounded-lg border px-3 py-2.5 text-left", p.output.kind === "cast" && p.output.receiver === r.id ? "border-accent" : "border-line")}
            onClick={() => { p.setOutput({ kind: "cast", receiver: r.id, name: r.name }); onClose(); }}>
            <ReceiverIcon r={r} /><span className="min-w-0 flex-1 truncate font-medium">{r.name}</span>
            <Badge tone="accent">{r.kind === "chromecast" ? "Chromecast" : "DLNA"}</Badge>
          </button>
        ))}
        {speakers && (
          <div className="space-y-2 border-t border-line pt-3">
            <div className="flex items-center gap-2 font-medium"><Speaker size={15} className="text-muted" />{tr("Multi-room speakers (OwnTone)")}</div>
            <p className="text-[12.5px] text-muted">{tr("Sends the queue to the music server of the speakers (AirPlay and Chromecast, several rooms in sync). Choose the speakers and the volume in Media → Music & speakers.")}</p>
            <div className="flex flex-wrap gap-2">
              <Button size="sm" variant="primary" icon={<Speaker size={14} />} disabled={!current(p.queue)} loading={send.isPending} onClick={() => send.mutate()}>{tr("Send to the speakers")}</Button>
              <span onClick={onClose}><AppLink to="/media" className="inline-flex items-center rounded-lg px-3 py-1.5 text-[12.5px] text-accent hover:underline">{tr("Choose the speakers")}</AppLink></span>
            </div>
          </div>
        )}
        <p className="text-[12px] text-muted">{tr("The TV or the speaker plays the original file: it must know its format.")}</p>
      </div>
    </Modal>
  );
}

function QueueModal({ p, onClose }: { p: Player; onClose: () => void }) {
  const items = p.queue.order.map((i, pos) => ({ t: p.queue.tracks[i], pos }));
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><ListMusic size={16} />{tr("Queue")}</span>}>
      {!items.length ? <p className="text-[13px] text-muted">{tr("Nothing is playing.")}</p> : (
        <div className="space-y-0.5">
          {items.map(({ t, pos }) => (
            <button key={pos} className={cx("flex w-full items-center gap-3 rounded-lg px-2 py-1.5 text-left hover:bg-panel-2", pos === p.queue.pos && "bg-accent/10")} onClick={() => p.jump(pos)}>
              <Cover id={t.id} className="h-9 w-9" />
              <div className="min-w-0 flex-1"><div className={cx("truncate text-[13px]", pos === p.queue.pos && "font-semibold text-accent")}>{t.title}</div><div className="truncate text-[11.5px] text-muted">{t.artist}</div></div>
              <span className="mono text-[11.5px] text-muted">{clock(t.duration)}</span>
            </button>
          ))}
        </div>
      )}
    </Modal>
  );
}

/** Room left under the player for the phone's tab bar (fixed at the bottom
 *  of the screen; none on a computer or in a desktop window). */
function useTabbarOffset(): number {
  const [off, setOff] = useState(0);
  useEffect(() => {
    const measure = () => {
      const bar = document.querySelector<HTMLElement>(".shell-tabbar");
      const r = bar?.getBoundingClientRect();
      setOff(r && r.height > 0 && getComputedStyle(bar!).display !== "none" ? Math.max(0, window.innerHeight - r.top) : 0);
    };
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, []);
  return off;
}

function PlayerBar({ p, speakers }: { p: Player; speakers: boolean }) {
  const cur = current(p.queue);
  const bottom = useTabbarOffset();
  const [seek, setSeek] = useState<number | null>(null);
  const [out, setOut] = useState(false);
  const [queue, setQueue] = useState(false);
  if (!cur) return null;
  const dur = p.duration || cur.duration;
  const pos = seek ?? p.at;
  const nextRepeat: Record<RepeatMode, RepeatMode> = { off: "all", all: "one", one: "off" };
  const repeatLabel = { off: tr("Repeat: off"), all: tr("Repeat: all"), one: tr("Repeat: this song") }[p.repeat];
  return (
    <div className="sticky z-20 mt-4 rounded-xl border border-line bg-panel/95 px-3 py-2.5 shadow-lg backdrop-blur" style={{ bottom: bottom + 8 }}>
      <ErrorBox error={p.error} />
      <div className="flex items-center gap-3">
        <Cover id={cur.id} className="h-12 w-12" />
        <div className="min-w-0 flex-1 sm:w-56 sm:flex-none">
          <div className="truncate text-[13.5px] font-semibold">{cur.title}</div>
          <div className="truncate text-[12px] text-muted">{[cur.artist, cur.album].filter(Boolean).join(" · ")}</div>
          {p.output.kind === "cast" && <div className="truncate text-[11.5px] text-accent"><CastIcon size={11} className="mr-1 inline" />{p.output.name}</div>}
        </div>
        <div className="flex items-center gap-0.5">
          <IconButton title={tr("Shuffle")} className={cx("hidden sm:inline-flex", p.shuffle && "text-accent")} onClick={() => p.setShuffle(!p.shuffle)}><Shuffle size={16} /></IconButton>
          <IconButton title={tr("Previous")} onClick={p.prev}><SkipBack size={18} /></IconButton>
          <button className="flex h-10 w-10 items-center justify-center rounded-full bg-accent text-white" title={p.playing ? tr("Pause") : tr("Play")} aria-label={p.playing ? tr("Pause") : tr("Play")} onClick={p.toggle}>
            {p.playing ? <Pause size={18} /> : <Play size={18} className="ml-0.5" />}
          </button>
          <IconButton title={tr("Next")} onClick={p.next}><SkipForward size={18} /></IconButton>
          <IconButton title={repeatLabel} className={cx("hidden sm:inline-flex", p.repeat !== "off" && "text-accent")} onClick={() => p.setRepeat(nextRepeat[p.repeat])}>{p.repeat === "one" ? <Repeat1 size={16} /> : <Repeat size={16} />}</IconButton>
        </div>
        <div className="hidden flex-1 items-center gap-2 text-[11.5px] text-muted md:flex">
          <span className="mono w-11 text-right">{clock(pos)}</span>
          <input type="range" className="flex-1" min={0} max={Math.max(1, Math.ceil(dur))} value={Math.min(pos, dur || pos)} aria-label={tr("Position")}
            onChange={(e) => setSeek(+e.target.value)} onMouseUp={() => { if (seek !== null) p.seek(seek); setSeek(null); }} onTouchEnd={() => { if (seek !== null) p.seek(seek); setSeek(null); }} onKeyUp={() => { if (seek !== null) p.seek(seek); setSeek(null); }} />
          <span className="mono w-11">{clock(dur)}</span>
        </div>
        <div className="hidden items-center gap-1 lg:flex">
          <Volume2 size={15} className="text-muted" />
          <input type="range" className="w-24" min={0} max={100} value={p.volume} aria-label={tr("Volume")} onChange={(e) => p.setVolume(+e.target.value)}
            onMouseUp={(e) => p.setVolume(+e.currentTarget.value, true)} onTouchEnd={(e) => p.setVolume(+e.currentTarget.value, true)} onKeyUp={(e) => p.setVolume(+e.currentTarget.value, true)} />
        </div>
        <IconButton title={tr("Queue")} onClick={() => setQueue(true)}><ListMusic size={17} /></IconButton>
        <IconButton title={tr("Play on a TV or a speaker")} className={cx(p.output.kind === "cast" && "text-accent")} onClick={() => setOut(true)}><CastIcon size={17} /></IconButton>
      </div>
      <div className="mt-1.5 flex items-center gap-2 text-[11px] text-muted md:hidden">
        <span className="mono">{clock(pos)}</span>
        <input type="range" className="flex-1" min={0} max={Math.max(1, Math.ceil(dur))} value={Math.min(pos, dur || pos)} aria-label={tr("Position")}
          onChange={(e) => setSeek(+e.target.value)} onTouchEnd={() => { if (seek !== null) p.seek(seek); setSeek(null); }} onMouseUp={() => { if (seek !== null) p.seek(seek); setSeek(null); }} />
        <span className="mono">{clock(dur)}</span>
      </div>
      {out && <OutputMenu p={p} speakers={speakers} onClose={() => setOut(false)} />}
      {queue && <QueueModal p={p} onClose={() => setQueue(false)} />}
    </div>
  );
}

/* ---------- Songs ---------- */

function TrackList({ tracks, p, numbers, edit }: {
  tracks: Track[]; p: Player; numbers?: boolean;
  edit?: { move: (from: number, to: number) => void; remove: (i: number) => void };
}) {
  const qc = useQueryClient();
  const [adding, setAdding] = useState<Track[] | null>(null);
  const fav = useAction((t: Track) => api.put(`/api/music/favorites/${t.id}`, { on: !t.favorite }));
  const cur = current(p.queue);
  useEffect(() => { if (fav.isSuccess) void qc.invalidateQueries({ queryKey: ["music-tracks"] }); }, [fav.isSuccess, qc]);
  return (
    <>
      <div className="divide-y divide-line/60">
        {tracks.map((t, i) => (
          <div key={t.id + i} className={cx("group flex items-center gap-2 px-1 py-1.5", cur?.id === t.id && "bg-accent/5")}>
            <button className="flex min-w-0 flex-1 items-center gap-3 text-left" onClick={() => p.play(tracks, i, false)} title={tr("Play")}>
              {numbers ? <span className="mono w-7 shrink-0 text-right text-[12px] text-muted">{t.track || i + 1}</span> : <Cover id={t.id} className="h-9 w-9" />}
              <div className="min-w-0 flex-1">
                <div className={cx("truncate text-[13.5px]", cur?.id === t.id && "font-semibold text-accent")}>{unknown(t.title, tr("Untitled"))}</div>
                <div className="truncate text-[11.5px] text-muted">{[t.artist, numbers ? "" : t.album].filter(Boolean).join(" · ")}</div>
              </div>
            </button>
            <span className="mono hidden text-[11.5px] text-muted sm:inline">{clock(t.duration)}</span>
            <IconButton title={t.favorite ? tr("Remove from favourites") : tr("Add to favourites")} className={cx(t.favorite && "text-danger")} onClick={() => fav.mutate(t)}>
              <Heart size={15} fill={t.favorite ? "currentColor" : "none"} />
            </IconButton>
            <IconButton title={tr("Add to a playlist")} onClick={() => setAdding([t])}><ListPlus size={15} /></IconButton>
            {edit && <>
              <IconButton title={tr("Move up")} className="hidden sm:inline-flex" disabled={i === 0} onClick={() => edit.move(i, i - 1)}><ArrowUp size={14} /></IconButton>
              <IconButton title={tr("Move down")} className="hidden sm:inline-flex" disabled={i === tracks.length - 1} onClick={() => edit.move(i, i + 1)}><ArrowDown size={14} /></IconButton>
              <IconButton title={tr("Remove from the playlist")} onClick={() => edit.remove(i)}><X size={15} /></IconButton>
            </>}
          </div>
        ))}
      </div>
      {adding && <AddToPlaylist tracks={adding} onClose={() => setAdding(null)} />}
    </>
  );
}

/** Play, shuffle and "add to a playlist" for a list of songs. */
function ListActions({ tracks, p, children }: { tracks: Track[]; p: Player; children?: ReactNode }) {
  const [adding, setAdding] = useState(false);
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button variant="primary" icon={<Play size={15} />} disabled={!tracks.length} onClick={() => p.play(tracks, 0, false)}>{tr("Play")}</Button>
      <Button icon={<Shuffle size={15} />} disabled={!tracks.length} onClick={() => p.play(tracks, 0, true)}>{tr("Shuffle")}</Button>
      <Button variant="ghost" icon={<ListPlus size={15} />} disabled={!tracks.length} onClick={() => p.add(tracks, false)} title={tr("Add to the queue")}>{tr("Add to the queue")}</Button>
      <Button variant="ghost" icon={<Plus size={15} />} disabled={!tracks.length} onClick={() => setAdding(true)}>{tr("Add to a playlist")}</Button>
      {children}
      {adding && <AddToPlaylist tracks={tracks} onClose={() => setAdding(false)} />}
    </div>
  );
}

function useTracks(params: Record<string, string>, enabled = true) {
  return useQuery({ queryKey: ["music-tracks", params], queryFn: () => api.get<{ tracks: Track[]; more: boolean }>(`/api/music/tracks${qs(params)}`), enabled });
}

/* ---------- Playlists ---------- */

function AddToPlaylist({ tracks, onClose }: { tracks: Track[]; onClose: () => void }) {
  const { toast } = useUI();
  const lists = useQuery({ queryKey: ["music-playlists"], queryFn: () => api.get<{ playlists: Playlist[] }>("/api/music/playlists") });
  const [name, setName] = useState("");
  const ids = tracks.map((t) => t.id);
  const add = useAction((pl: Playlist) => api.put<Playlist>(`/api/music/playlists/${pl.id}`, { add: ids }), { onDone: (pl) => { toast(tr("Added to {0}", pl.name)); onClose(); } });
  const create = useAction(() => api.post<Playlist>("/api/music/playlists", { name, tracks: ids }), { onDone: (pl) => { toast(tr("Playlist {0} created", pl.name)); onClose(); } });
  const editable = (lists.data?.playlists ?? []).filter((x) => x.canEdit);
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><ListPlus size={16} />{trn(tracks.length, "Add {0} song to a playlist", "Add {0} songs to a playlist", tracks.length)}</span>}>
      <div className="space-y-3">
        <ErrorBox error={lists.error || add.error || create.error} />
        {lists.isLoading ? <Spinner /> : editable.map((pl) => (
          <button key={pl.id} className="flex w-full items-center gap-3 rounded-lg border border-line px-3 py-2 text-left hover:bg-panel-2" disabled={add.isPending} onClick={() => add.mutate(pl)}>
            <Cover id={pl.cover} className="h-9 w-9" />
            <span className="min-w-0 flex-1 truncate text-[13.5px] font-medium">{pl.name}</span>
            {!pl.mine && <Badge>{pl.owner}</Badge>}
          </button>
        ))}
        <form className="flex gap-2 pt-1" onSubmit={(e) => { e.preventDefault(); if (name.trim()) create.mutate(); }}>
          <Input value={name} maxLength={120} placeholder={tr("New playlist")} aria-label={tr("New playlist")} onChange={(e) => setName(e.target.value)} />
          <Button type="submit" variant="primary" icon={<Plus size={15} />} disabled={!name.trim()} loading={create.isPending}>{tr("Create")}</Button>
        </form>
      </div>
    </Modal>
  );
}

function ShareModal({ pl, onClose }: { pl: Playlist; onClose: () => void }) {
  const people = useQuery({ queryKey: ["music-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/music/people") });
  const [users, setUsers] = useState<string[]>(pl.share?.users ?? []);
  const [groups, setGroups] = useState<string[]>(pl.share?.groups ?? []);
  const [edit, setEdit] = useState(!!pl.share?.edit);
  const save = useAction(() => api.put(`/api/music/playlists/${pl.id}/share`, { users, groups, edit }), { success: tr("Sharing saved"), onDone: onClose });
  const toggle = (l: string[], setL: (v: string[]) => void, x: string) => setL(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", pl.name)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Choose who can listen to this playlist. Each person only hears the songs of the folders they may open.")}</p>
          <Field label={tr("People")}>
            {people.data?.users.length ? (
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data.users.map((u) => <Checkbox key={u} checked={users.includes(u)} onChange={() => toggle(users, setUsers, u)} label={u} />)}</div>
            ) : <p className="text-[12.5px] text-muted">{tr("No other account on this NAS yet.")}</p>}
          </Field>
          {(people.data?.groups.length ?? 0) > 0 && (
            <Field label={tr("Groups")}>
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data!.groups.map((g) => <Checkbox key={g} checked={groups.includes(g)} onChange={() => toggle(groups, setGroups, g)} label={<span><Users size={12} className="mr-1 inline" />{g}</span>} />)}</div>
            </Field>
          )}
          <Field label={tr("They can")}>
            <Select value={edit ? "edit" : "read"} disabled={none} onChange={(e) => setEdit(e.target.value === "edit")}>
              <option value="read">{tr("Listen only")}</option>
              <option value="edit">{tr("Listen, add and remove songs")}</option>
            </Select>
          </Field>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function RenameModal({ pl, onClose }: { pl: Playlist; onClose: () => void }) {
  const [name, setName] = useState(pl.name);
  const [desc, setDesc] = useState(pl.description);
  const save = useAction(() => api.put(`/api/music/playlists/${pl.id}`, { name, description: desc, rev: pl.rev }), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Pencil size={16} />{tr("Rename the playlist")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!name.trim()} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-3">
        <Field label={tr("Name")}><Input value={name} maxLength={120} onChange={(e) => setName(e.target.value)} /></Field>
        <Field label={tr("Description")}><Input value={desc} maxLength={1000} onChange={(e) => setDesc(e.target.value)} /></Field>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function PlaylistView({ id, p, back }: { id: string; p: Player; back: () => void }) {
  const { confirm } = useUI();
  const { data, error, refetch } = useQuery({ queryKey: ["music-tracks", "playlist", id], queryFn: () => api.get<Playlist>(`/api/music/playlists/${id}`) });
  const [sharing, setSharing] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const save = useAction((tracks: string[]) => api.put(`/api/music/playlists/${id}`, { tracks, rev: data?.rev }), { onDone: () => void refetch() });
  const del = useAction(() => api.del(`/api/music/playlists/${id}`), { success: tr("Playlist deleted"), onDone: back });
  if (!data) return <><ErrorBox error={error} /><Spinner /></>;
  const tracks = data.tracks ?? [];
  const ids = tracks.map((t) => t.id);
  return (
    <div className="space-y-4">
      <BackHeader back={back} cover={<Cover id={data.cover} className="h-24 w-24 sm:h-32 sm:w-32" />} title={data.name}
        lines={[data.description, [trn(data.count, "{0} song", "{0} songs", data.count), length(data.duration), data.mine ? (data.shared ? tr("Shared") : tr("Private")) : tr("Shared by {0}", data.owner)].filter(Boolean).join(" · ")]} />
      <ListActions tracks={tracks} p={p}>
        {data.mine && <>
          <Button variant="ghost" icon={<Share2 size={15} />} onClick={() => setSharing(true)}>{tr("Share")}</Button>
          <Button variant="ghost" icon={<Pencil size={15} />} onClick={() => setRenaming(true)}>{tr("Rename")}</Button>
          <Button variant="ghost" icon={<Trash2 size={15} />} onClick={async () => { if (await confirm({ title: tr("Delete the playlist?"), text: tr("The playlist {0} is deleted for everyone it is shared with. The songs themselves stay in their folders.", data.name), confirm: tr("Delete"), danger: true })) del.mutate(); }}>{tr("Delete")}</Button>
        </>}
      </ListActions>
      {data.hidden > 0 && <p className="text-[12px] text-muted">{trn(data.hidden, "{0} song of this playlist is in a folder you cannot open, or was deleted.", "{0} songs of this playlist are in folders you cannot open, or were deleted.", data.hidden)}</p>}
      <ErrorBox error={save.error} />
      {!tracks.length ? <Empty icon={<ListMusic size={22} />} title={tr("This playlist is empty")} text={tr("Add songs with the + button of an album or a song.")} /> : (
        <TrackList tracks={tracks} p={p} edit={data.canEdit ? { move: (a, b) => save.mutate(move(ids, a, b)), remove: (i) => save.mutate(ids.filter((_, j) => j !== i)) } : undefined} />
      )}
      {sharing && <ShareModal pl={data} onClose={() => setSharing(false)} />}
      {renaming && <RenameModal pl={data} onClose={() => setRenaming(false)} />}
    </div>
  );
}

function Playlists({ open }: { open: (id: string) => void }) {
  const { data, error } = useQuery({ queryKey: ["music-playlists"], queryFn: () => api.get<{ playlists: Playlist[] }>("/api/music/playlists") });
  const [name, setName] = useState("");
  const create = useAction(() => api.post<Playlist>("/api/music/playlists", { name }), { onDone: (pl) => { setName(""); open(pl.id); } });
  if (!data) return <><ErrorBox error={error} /><Spinner /></>;
  return (
    <div className="space-y-4">
      <form className="flex max-w-md gap-2" onSubmit={(e) => { e.preventDefault(); if (name.trim()) create.mutate(); }}>
        <Input value={name} maxLength={120} placeholder={tr("New playlist")} aria-label={tr("New playlist")} onChange={(e) => setName(e.target.value)} />
        <Button type="submit" variant="primary" icon={<Plus size={15} />} disabled={!name.trim()} loading={create.isPending}>{tr("Create")}</Button>
      </form>
      <ErrorBox error={create.error} />
      {!data.playlists.length ? <Empty icon={<ListMusic size={22} />} title={tr("No playlist yet")} text={tr("Make a playlist for the car, a party or bedtime, and share it with the family.")} /> : (
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5">
          {data.playlists.map((pl) => (
            <button key={pl.id} className="min-w-0 text-left" onClick={() => open(pl.id)}>
              <Cover id={pl.cover} className="aspect-square w-full" />
              <div className="mt-1.5 truncate text-[13px] font-medium">{pl.name}</div>
              <div className="truncate text-[11.5px] text-muted">{[trn(pl.count, "{0} song", "{0} songs", pl.count), pl.mine ? (pl.shared ? tr("Shared") : "") : tr("Shared by {0}", pl.owner)].filter(Boolean).join(" · ")}</div>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

/* ---------- Albums and artists ---------- */

function BackHeader({ back, cover, title, lines }: { back: () => void; cover: ReactNode; title: string; lines: string[] }) {
  return (
    <div className="flex items-end gap-4">
      {cover}
      <div className="min-w-0 flex-1">
        <button className="mb-1 inline-flex items-center gap-1 text-[12.5px] text-muted hover:text-fg" onClick={back}><ArrowLeft size={14} />{tr("Back")}</button>
        <h2 className="truncate text-xl font-semibold">{title}</h2>
        {lines.filter(Boolean).map((l, i) => <div key={i} className="truncate text-[12.5px] text-muted">{l}</div>)}
      </div>
    </div>
  );
}

function AlbumGrid({ albums, open }: { albums: Album[]; open: (a: Album) => void }) {
  const [shown, setShown] = useState(120);
  return (
    <>
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5 xl:grid-cols-6">
        {albums.slice(0, shown).map((a) => (
          <button key={a.id} className="min-w-0 text-left" onClick={() => open(a)}>
            <Cover id={a.cover} className="aspect-square w-full" />
            <div className="mt-1.5 truncate text-[13px] font-medium">{unknown(a.name, tr("Unknown album"))}</div>
            <div className="truncate text-[11.5px] text-muted">{[unknown(a.artist, tr("Unknown artist")), a.year].filter(Boolean).join(" · ")}</div>
          </button>
        ))}
      </div>
      {albums.length > shown && <div className="mt-4 flex justify-center"><Button onClick={() => setShown(shown + 240)}>{tr("Show more")}</Button></div>}
    </>
  );
}

function AlbumView({ album, p, back }: { album: Album; p: Player; back: () => void }) {
  const { data, error } = useTracks({ album: album.id });
  const tracks = data?.tracks ?? [];
  return (
    <div className="space-y-4">
      <BackHeader back={back} cover={<Cover id={album.cover} className="h-24 w-24 sm:h-36 sm:w-36" />} title={unknown(album.name, tr("Unknown album"))}
        lines={[unknown(album.artist, tr("Unknown artist")), [album.year, trn(album.tracks, "{0} song", "{0} songs", album.tracks), length(album.duration)].filter(Boolean).join(" · ")]} />
      <ListActions tracks={tracks} p={p} />
      <ErrorBox error={error} />
      {!data ? <Spinner /> : <TrackList tracks={tracks} p={p} numbers />}
    </div>
  );
}

function ArtistView({ artist, albums, p, back, openAlbum }: { artist: Artist; albums: Album[]; p: Player; back: () => void; openAlbum: (a: Album) => void }) {
  const { data, error } = useTracks({ artist: artist.id });
  const tracks = data?.tracks ?? [];
  return (
    <div className="space-y-4">
      <BackHeader back={back} cover={<Cover id={artist.cover} round className="h-24 w-24 sm:h-32 sm:w-32" />} title={unknown(artist.name, tr("Unknown artist"))}
        lines={[[trn(artist.albums, "{0} album", "{0} albums", artist.albums), trn(artist.tracks, "{0} song", "{0} songs", artist.tracks)].join(" · ")]} />
      <ListActions tracks={tracks} p={p} />
      <ErrorBox error={error} />
      <AlbumGrid albums={albums.filter((a) => a.artistId === artist.id)} open={openAlbum} />
    </div>
  );
}

function ArtistGrid({ artists, open }: { artists: Artist[]; open: (a: Artist) => void }) {
  return (
    <div className="grid grid-cols-3 gap-4 sm:grid-cols-4 lg:grid-cols-6 xl:grid-cols-8">
      {artists.map((a) => (
        <button key={a.id} className="min-w-0 text-center" onClick={() => open(a)}>
          <Cover id={a.cover} round className="mx-auto aspect-square w-full" />
          <div className="mt-1.5 truncate text-[13px] font-medium">{unknown(a.name, tr("Unknown artist"))}</div>
          <div className="truncate text-[11.5px] text-muted">{trn(a.albums, "{0} album", "{0} albums", a.albums)}</div>
        </button>
      ))}
    </div>
  );
}

function Songs({ search, p, favorites }: { search: string; p: Player; favorites?: boolean }) {
  const { data, error } = useTracks(favorites ? { favorites: "1" } : { q: search });
  if (!data) return <><ErrorBox error={error} /><Spinner /></>;
  if (!data.tracks.length) {
    return favorites ? <Empty icon={<Heart size={22} />} title={tr("No favourite song yet")} text={tr("Tap the heart of a song to find it here.")} />
      : <Empty icon={<Search size={22} />} title={tr("No song found")} />;
  }
  return (
    <div className="space-y-3">
      <ListActions tracks={data.tracks} p={p} />
      <TrackList tracks={data.tracks} p={p} />
      {data.more && <p className="text-[12px] text-muted">{tr("Only the first songs are listed: search to find the others.")}</p>}
    </div>
  );
}

/* ---------- Settings ---------- */

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["music-settings"], queryFn: () => api.get<Settings>("/api/music/settings") });
  const [f, setF] = useState<Settings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/music/settings", { off: f!.off, shares: f!.shares }), { success: tr("Saved"), onDone: onClose });
  const scan = useAction((tools: boolean) => api.post("/api/music/rescan", { tools }), { onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Music settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <><ErrorBox error={s.error} /><Spinner /></> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("Music app turned on")} hint={tr("Turned off, it leaves everyone's menus; the playlists are kept.")} />
          <Field label={tr("Music folders")} hint={f.shares.length ? undefined : tr("Automatic: {0}", f.folders.join(", ") || tr("none (create a shared folder named Music)"))}>
            <div className="flex flex-wrap gap-x-4 gap-y-2">
              {f.available.map((n) => <Checkbox key={n} checked={f.shares.includes(n)} label={n} onChange={(v) => setF({ ...f, shares: v ? [...f.shares, n] : f.shares.filter((x) => x !== n) })} />)}
            </div>
          </Field>
          <p className="text-[12px] text-muted">{tr("Each person only sees the songs of the folders they may open, as in Files.")}</p>
          {!f.tags && (
            <div className="space-y-2 rounded-lg border border-line p-3">
              <p className="text-[12.5px]">{tr("Without the media tools, the songs are named after their files and folders, and some formats (WMA, AIFF…) cannot be played in the browser.")}</p>
              {f.toolsInstallable && <Button size="sm" loading={scan.isPending} onClick={() => scan.mutate(true)}>{tr("Install the media tools and scan (about 500 MB)")}</Button>}
            </div>
          )}
          <div className="flex flex-wrap items-center gap-3">
            <Button size="sm" icon={<RefreshCcw size={14} />} loading={scan.isPending} onClick={() => scan.mutate(false)}>{tr("Scan the library now")}</Button>
            <span className="text-[12px] text-muted">{trn(f.count, "{0} song", "{0} songs", f.count)} · {trn(f.playlists, "{0} playlist", "{0} playlists", f.playlists)}</span>
          </div>
          <p className="text-[12px] text-muted">{tr("New songs are found by themselves every few hours. Playlists and favourites are saved with the configuration backup when it includes the secrets (encrypted).")}</p>
          <ErrorBox error={save.error || scan.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- The page ---------- */

export default function MusicPage({ me }: { me: Me }) {
  const admin = me.role === "admin";
  const lib = useQuery({ queryKey: ["music-library"], queryFn: () => api.get<Library>("/api/music"), refetchInterval: (qq) => (qq.state.data?.scanning ? 10000 : false) });
  const [view, setView] = useState<View>({ kind: "albums" });
  const [stack, setStack] = useState<View[]>([]);
  const [search, setSearch] = useState("");
  const [settings, setSettings] = useState(false);
  const [player, audioEl] = usePlayer();
  const open = (v: View) => { setStack([...stack, view]); setView(v); };
  const back = () => { setView(stack[stack.length - 1] ?? { kind: "albums" }); setStack(stack.slice(0, -1)); };
  const tab: Tab = (["albums", "artists", "songs", "playlists", "favorites"] as Tab[]).includes(view.kind as Tab) ? (view.kind as Tab) : (stack.find((v) => ["albums", "artists", "songs", "playlists", "favorites"].includes(v.kind))?.kind as Tab) ?? "albums";
  const d = lib.data;
  const filtered = useMemo(() => {
    const w = search.trim().toLowerCase();
    if (!d || !w) return d;
    return { ...d, albums: d.albums.filter((a) => `${a.name} ${a.artist}`.toLowerCase().includes(w)), artists: d.artists.filter((a) => a.name.toLowerCase().includes(w)) };
  }, [d, search]);

  let body: ReactNode;
  if (!d || !filtered) body = <><ErrorBox error={lib.error} />{!lib.error && <Spinner />}</>;
  else if (!d.count && view.kind !== "playlists" && view.kind !== "playlist") {
    body = (
      <Empty icon={<MusicIcon size={22} />} title={d.scanning ? tr("Looking for songs…") : tr("No music yet")}
        text={d.folders.length
          ? tr("Put your songs in the shared folder {0} (from a computer, or with Files): they appear here after the next scan.", d.folders.join(", "))
          : admin ? tr("Create a shared folder named Music and put your songs in it, or choose the music folders in the settings.") : tr("Ask an administrator to make a Music folder and give you access to it.")}
        action={admin ? <Button icon={<Settings size={15} />} onClick={() => setSettings(true)}>{tr("Settings")}</Button> : undefined} />
    );
  } else {
    switch (view.kind) {
      case "albums": body = filtered.albums.length ? <AlbumGrid albums={filtered.albums} open={(a) => open({ kind: "album", album: a })} /> : <Empty icon={<Disc3 size={22} />} title={tr("No album found")} />; break;
      case "artists": body = filtered.artists.length ? <ArtistGrid artists={filtered.artists} open={(a) => open({ kind: "artist", artist: a })} /> : <Empty icon={<Mic2 size={22} />} title={tr("No artist found")} />; break;
      case "songs": body = <Songs search={search} p={player} />; break;
      case "favorites": body = <Songs search="" p={player} favorites />; break;
      case "playlists": body = <Playlists open={(id) => open({ kind: "playlist", id })} />; break;
      case "album": body = <AlbumView album={view.album} p={player} back={back} />; break;
      case "artist": body = <ArtistView artist={view.artist} albums={d.albums} p={player} back={back} openAlbum={(a) => open({ kind: "album", album: a })} />; break;
      case "playlist": body = <PlaylistView id={view.id} p={player} back={back} />; break;
    }
  }
  const sub = d ? [trn(d.count, "{0} song", "{0} songs", d.count), trn(d.albums.length, "{0} album", "{0} albums", d.albums.length)].join(" · ") + (d.scanning ? " · " + tr("scanning…") : "") : undefined;
  return (
    <div className="flex min-h-full flex-col">
      <PageHeader title={tr("Music")} subtitle={sub ?? tr("The family's music, on every screen and speaker of the home")} icon={<MusicIcon size={20} />}
        actions={admin && <IconButton title={tr("Music settings")} onClick={() => setSettings(true)}><Settings size={17} /></IconButton>} />
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <div className="min-w-0 flex-1 overflow-x-auto">
          <Tabs<Tab> value={tab} onChange={(t) => { setStack([]); setView({ kind: t } as View); }} tabs={[
            { id: "albums", label: tr("Albums") }, { id: "artists", label: tr("Artists") }, { id: "songs", label: tr("Songs") },
            { id: "playlists", label: tr("Playlists") }, { id: "favorites", label: tr("Favourites") },
          ]} />
        </div>
        {(tab === "albums" || tab === "artists" || tab === "songs") && (
          <div className="relative w-full sm:w-64">
            <Search size={14} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" />
            <Input className="pl-8" value={search} placeholder={tr("Search the music")} aria-label={tr("Search the music")} onChange={(e) => { setSearch(e.target.value); if (stack.length) { setStack([]); setView({ kind: tab } as View); } }} />
          </div>
        )}
      </div>
      <div className="flex-1">{body}</div>
      {d && !d.tags && admin && d.count > 0 && <p className="mt-4 text-[12px] text-muted">{tr("Song names come from the file names: install the media tools in the settings to read the real titles and covers.")}</p>}
      <PlayerBar p={player} speakers={!!d?.speakers} />
      {audioEl}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}
