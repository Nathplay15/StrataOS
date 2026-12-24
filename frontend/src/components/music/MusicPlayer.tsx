// The player of the Music app (pages/Music.tsx), kept above the pages so the
// music goes on while the family moves around the interface: one audio
// element for the whole signed-in session (classic interface and desktop
// mode alike), the queue, shuffle and repeat, the phone's lock-screen and
// the media keys (Media Session API), and playback on a TV or a speaker of
// the home through casting. The Music page shows the
// full bar; elsewhere a small bar (classic interface) or the taskbar
// (desktop mode) keeps the controls at hand.
//
// It lives alongside the other players of the interface (videos, the
// Library's audio books, Chat's voice messages…): when one of them starts
// with sound, the music pauses; when the music starts, they pause. Muted
// videos (the cameras of Surveillance, the previews) are left alone.
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Cast as CastIcon, Disc3, ListMusic, Mic2, Pause, Play, RefreshCcw, Repeat, Repeat1, Shuffle, SkipBack, SkipForward, Speaker, Volume2, X } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { cx } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { castEnded, clock, current, emptyQueue, enqueue, makeQueue, nextPos, prevPos, setShuffle, upcoming, type Queue, type Repeat as RepeatMode } from "../../lib/music";
import { AppLink } from "../AppLink";
import { requestPlace } from "../media/MediaShell";
import { ReceiverIcon, useReceivers, type CastSession } from "../Cast";
import { Badge, Button, ErrorBox, IconButton, Modal, Spinner, useUI } from "../ui";

export interface Track {
  id: string; title: string; artist: string; album: string; albumId: string; artistId: string;
  track: number; disc: number; year: number; genre: string; duration: number; path: string; favorite: boolean;
}

export const coverURL = (trackId: string) => `/api/music/cover/${encodeURIComponent(trackId)}`;
export const playURL = (trackId: string) => `/api/music/play/${encodeURIComponent(trackId)}`;

/** A cover, or a disc when the song has none. */
export function Cover({ id, className, round }: { id?: string; className?: string; round?: boolean }) {
  const [failed, setFailed] = useState(false);
  useEffect(() => setFailed(false), [id]);
  return (
    <div className={cx("flex shrink-0 items-center justify-center overflow-hidden bg-panel-2 text-muted", round ? "rounded-full" : "rounded-lg", className)}>
      {id && !failed ? <img src={coverURL(id)} alt="" loading="lazy" className="h-full w-full object-cover" onError={() => setFailed(true)} /> : round ? <Mic2 size={22} /> : <Disc3 size={22} />}
    </div>
  );
}

/* ---------- The player ---------- */

export type Output = { kind: "local" } | { kind: "cast"; receiver: string; name: string };

export interface Player {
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
  /** Empties the queue: the music stops and its bars go away. */
  stop: () => void;
  volume: number;
  setVolume: (v: number, commit?: boolean) => void;
  error: unknown;
}

const PlayerContext = createContext<Player | null>(null);

/** The player of the session (null outside the provider: a public page, the TV). */
export const useMusicPlayer = () => useContext(PlayerContext);

// Something is in the queue: for the shells, which should not render again
// on every tick of the song.
const ActiveContext = createContext(false);
export const useMusicActive = () => useContext(ActiveContext);

/** Another audio or video element of the page that plays with sound. */
const audible = (el: EventTarget | null, mine: HTMLAudioElement | null): el is HTMLMediaElement =>
  el instanceof HTMLMediaElement && el !== mine && !el.muted && el.volume > 0;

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

  // Local playback: the song in the audio element of the session.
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
  const castStop = useCallback(() => {
    if (session) { void api.del(`/api/media/cast/sessions/${session}`).catch(() => {}); setSession(null); }
  }, [session]);

  const setOutput = useCallback((o: Output) => {
    if (o.kind === "local") castStop();
    if (o.kind === "cast") audio.current?.pause();
    setOut(o);
  }, [castStop]);

  // One player with sound at a time: another one starting pauses the
  // music (only when it plays here: a TV or a speaker goes on).
  useEffect(() => {
    const h = (e: Event) => {
      const a = audio.current;
      if (!a || !audible(e.target, a)) return;
      if (!a.paused) a.pause();
    };
    document.addEventListener("play", h, true);
    return () => document.removeEventListener("play", h, true);
  }, []);
  const onPlay = () => {
    setPlaying(true);
    for (const el of document.querySelectorAll("audio, video")) if (audible(el, audio.current) && !el.paused) el.pause();
  };

  // The lock screen and the media keys of the phone or computer.
  const ms = typeof navigator !== "undefined" && "mediaSession" in navigator ? navigator.mediaSession : null;
  useEffect(() => {
    if (!ms) return;
    if (!cur) { ms.metadata = null; ms.playbackState = "none"; return; }
    ms.metadata = new MediaMetadata({ title: cur.title, artist: cur.artist, album: cur.album, artwork: [{ src: coverURL(cur.id), sizes: "600x600", type: "image/jpeg" }] });
  }, [cur, ms]);
  useEffect(() => { if (ms && cur) ms.playbackState = playing ? "playing" : "paused"; }, [ms, cur, playing]);
  // The position on the lock screen, now and then (not on every tick).
  const lastPos = useRef(0);
  useEffect(() => {
    if (!ms?.setPositionState || !cur || !(duration > 0)) return;
    if (Math.abs(at - lastPos.current) < 5 && at >= lastPos.current) return;
    lastPos.current = at;
    try { ms.setPositionState({ duration, position: Math.min(Math.max(0, at), duration), playbackRate: 1 }); } catch { /* a bad position: skipped */ }
  }, [ms, cur, at, duration]);

  const p: Player = {
    queue, playing, at, duration, shuffle, repeat, output, volume, error,
    play: (tracks, start = 0, sh = shuffle) => { if (!tracks.length) return; setError(null); setShuf(sh); setQueue(makeQueue(tracks, start, sh)); if (audio.current) audio.current.dataset.id = ""; },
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
    stop: () => { castStop(); setOut({ kind: "local" }); setQueue(emptyQueue()); setPlaying(false); setError(null); setAt(0); },
    setVolume: (v, commit) => { setVol(v); if (commit && output.kind === "cast") void castCtl("volume", v); },
  };
  const ref = useRef(p);
  ref.current = p;
  const has = !!cur;
  useEffect(() => {
    if (!ms || !has) return;
    const set = (a: MediaSessionAction, h: MediaSessionActionHandler | null) => { try { ms.setActionHandler(a, h); } catch { /* not supported by this browser */ } };
    set("play", () => { if (!ref.current.playing) ref.current.toggle(); });
    set("pause", () => { if (ref.current.playing) ref.current.toggle(); });
    set("nexttrack", () => ref.current.next());
    set("previoustrack", () => ref.current.prev());
    set("seekto", (d) => { if (d.seekTime !== undefined) ref.current.seek(d.seekTime); });
    set("stop", () => ref.current.stop());
    return () => { for (const a of ["play", "pause", "nexttrack", "previoustrack", "seekto", "stop"] as const) set(a, null); };
  }, [ms, has]);
  // Sign-out: the music of this account stops with it.
  useEffect(() => { const a = audio.current; return () => a?.pause(); }, []);
  // Stop the cast when the session ends (sign-out).
  useEffect(() => () => { if (ref.current.output.kind === "cast" && session) void api.del(`/api/media/cast/sessions/${session}`).catch(() => {}); }, [session]);

  const el = (
    <audio ref={audio} preload="auto" onPlay={onPlay} onPause={() => setPlaying(false)}
      onTimeUpdate={(e) => setAt(e.currentTarget.currentTime)} onDurationChange={(e) => isFinite(e.currentTarget.duration) && setDuration(e.currentTarget.duration)}
      onEnded={() => go(true)} onError={() => { if (cur) setError(new Error(tr("This song cannot be played here."))); }} />
  );
  return [p, el];
}

/** Holds the player of the signed-in session, above the pages. */
export function MusicPlayerProvider({ children }: { children: ReactNode }) {
  const [player, el] = usePlayer();
  return (
    <PlayerContext.Provider value={player}>
      <ActiveContext.Provider value={player.queue.tracks.length > 0}>
        {children}
        {el}
      </ActiveContext.Provider>
    </PlayerContext.Provider>
  );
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
            <p className="text-[12.5px] text-muted">{tr("Sends the queue to the music server of the speakers (AirPlay and Chromecast, several rooms in sync). Choose the speakers and the volume in Music → Multi-room speakers.")}</p>
            <div className="flex flex-wrap gap-2">
              <Button size="sm" variant="primary" icon={<Speaker size={14} />} disabled={!current(p.queue)} loading={send.isPending} onClick={() => send.mutate()}>{tr("Send to the speakers")}</Button>
              <span onClick={() => { requestPlace("music", "speakers"); onClose(); }}><AppLink to="/music" className="inline-flex items-center rounded-lg px-3 py-1.5 text-[12.5px] text-accent hover:underline">{tr("Choose the speakers")}</AppLink></span>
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
export function useTabbarOffset(): number {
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

function PlayPause({ p, size = 40 }: { p: Player; size?: number }) {
  return (
    <button className="flex shrink-0 items-center justify-center rounded-full bg-accent text-white" style={{ width: size, height: size }} title={p.playing ? tr("Pause") : tr("Play")} aria-label={p.playing ? tr("Pause") : tr("Play")} onClick={p.toggle}>
      {p.playing ? <Pause size={size * 0.45} /> : <Play size={size * 0.45} className="ml-0.5" />}
    </button>
  );
}

/** The full player, at the bottom of the Music page (its controls follow
 *  its own width: the window of Music can be narrow on a wide screen). */
export function PlayerBar({ p, speakers }: { p: Player; speakers: boolean }) {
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
    <div className="@container sticky z-20 mt-4 rounded-xl border border-line bg-panel/95 px-3 py-2.5 shadow-lg backdrop-blur" style={{ bottom: bottom + 8 }}>
      <ErrorBox error={p.error} />
      <div className="flex items-center gap-3">
        <Cover id={cur.id} className="h-12 w-12" />
        <div className="min-w-0 flex-1 @xl:w-56 @xl:flex-none">
          <div className="truncate text-[13.5px] font-semibold">{cur.title}</div>
          <div className="truncate text-[12px] text-muted">{[cur.artist, cur.album].filter(Boolean).join(" · ")}</div>
          {p.output.kind === "cast" && <div className="truncate text-[11.5px] text-accent"><CastIcon size={11} className="mr-1 inline" />{p.output.name}</div>}
        </div>
        <div className="flex items-center gap-0.5">
          <IconButton title={tr("Shuffle")} className={cx("hidden @xl:inline-flex", p.shuffle && "text-accent")} onClick={() => p.setShuffle(!p.shuffle)}><Shuffle size={16} /></IconButton>
          <IconButton title={tr("Previous")} onClick={p.prev}><SkipBack size={18} /></IconButton>
          <PlayPause p={p} />
          <IconButton title={tr("Next")} onClick={p.next}><SkipForward size={18} /></IconButton>
          <IconButton title={repeatLabel} className={cx("hidden @xl:inline-flex", p.repeat !== "off" && "text-accent")} onClick={() => p.setRepeat(nextRepeat[p.repeat])}>{p.repeat === "one" ? <Repeat1 size={16} /> : <Repeat size={16} />}</IconButton>
        </div>
        <div className="hidden flex-1 items-center gap-2 text-[11.5px] text-muted @2xl:flex">
          <span className="mono w-11 text-right">{clock(pos)}</span>
          <input type="range" className="flex-1" min={0} max={Math.max(1, Math.ceil(dur))} value={Math.min(pos, dur || pos)} aria-label={tr("Position")}
            onChange={(e) => setSeek(+e.target.value)} onMouseUp={() => { if (seek !== null) p.seek(seek); setSeek(null); }} onTouchEnd={() => { if (seek !== null) p.seek(seek); setSeek(null); }} onKeyUp={() => { if (seek !== null) p.seek(seek); setSeek(null); }} />
          <span className="mono w-11">{clock(dur)}</span>
        </div>
        <div className="hidden items-center gap-1 @4xl:flex">
          <Volume2 size={15} className="text-muted" />
          <input type="range" className="w-24" min={0} max={100} value={p.volume} aria-label={tr("Volume")} onChange={(e) => p.setVolume(+e.target.value)}
            onMouseUp={(e) => p.setVolume(+e.currentTarget.value, true)} onTouchEnd={(e) => p.setVolume(+e.currentTarget.value, true)} onKeyUp={(e) => p.setVolume(+e.currentTarget.value, true)} />
        </div>
        <IconButton title={tr("Queue")} onClick={() => setQueue(true)}><ListMusic size={17} /></IconButton>
        <IconButton title={tr("Play on a TV or a speaker")} className={cx(p.output.kind === "cast" && "text-accent")} onClick={() => setOut(true)}><CastIcon size={17} /></IconButton>
        <IconButton title={tr("Stop the music")} className="hidden @xl:inline-flex" onClick={p.stop}><X size={17} /></IconButton>
      </div>
      <div className="mt-1.5 flex items-center gap-2 text-[11px] text-muted @2xl:hidden">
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

/** The small bar of the classic interface, on every page but Music's:
 *  the song, previous / play / next, the queue, a way back to Music and
 *  a way to stop. Above the phone's tab bar. */
export function MiniPlayer() {
  const p = useMusicPlayer();
  const bottom = useTabbarOffset();
  const [queue, setQueue] = useState(false);
  const cur = p && current(p.queue);
  if (!p || !cur) return null;
  const dur = p.duration || cur.duration;
  return (
    <div className="pointer-events-none fixed inset-x-0 z-30 px-3 lg:left-[248px]" style={{ bottom: bottom + 8 }} data-mini-player>
      <div role="region" aria-label={tr("Music player")} className="pointer-events-auto relative mx-auto flex max-w-[640px] items-center gap-2.5 overflow-hidden rounded-2xl border border-line bg-panel/95 py-2 pl-2 pr-1.5 shadow-lg backdrop-blur">
        <AppLink to="/music" className="flex min-w-0 flex-1 items-center gap-2.5" title={tr("Open Music")}>
          <Cover id={cur.id} className="h-10 w-10" />
          <span className="min-w-0">
            <span className="block truncate text-[13px] font-semibold">{cur.title}</span>
            <span className="block truncate text-[11.5px] text-muted">
              {p.output.kind === "cast" ? <span className="text-accent"><CastIcon size={11} className="mr-1 inline" />{p.output.name}</span> : cur.artist}
            </span>
          </span>
        </AppLink>
        <IconButton title={tr("Previous")} className="hidden sm:inline-flex" onClick={p.prev}><SkipBack size={17} /></IconButton>
        <PlayPause p={p} size={36} />
        <IconButton title={tr("Next")} onClick={p.next}><SkipForward size={17} /></IconButton>
        <IconButton title={tr("Queue")} className="hidden sm:inline-flex" onClick={() => setQueue(true)}><ListMusic size={16} /></IconButton>
        <IconButton title={tr("Stop the music")} onClick={p.stop}><X size={16} /></IconButton>
        {dur > 0 && <div className="absolute inset-x-0 bottom-0 h-0.5 bg-line" aria-hidden><div className="h-full bg-accent" style={{ width: `${Math.min(100, (p.at / dur) * 100)}%` }} /></div>}
      </div>
      {queue && <QueueModal p={p} onClose={() => setQueue(false)} />}
    </div>
  );
}

/** The controls of the desktop mode's taskbar, while music plays: the
 *  window of Music can be closed, the music goes on. */
export function TaskbarPlayer({ onOpen }: { onOpen: () => void }) {
  const p = useMusicPlayer();
  const cur = p && current(p.queue);
  if (!p || !cur) return null;
  const btn = "flex h-8 w-8 items-center justify-center rounded-lg text-dk-fg/80 transition hover:bg-dk-hover hover:text-dk-fg";
  return (
    <div role="group" aria-label={tr("Music player")} className="flex shrink-0 items-center gap-0.5 rounded-lg px-1">
      <button onClick={onOpen} title={tr("Open Music")} className="hidden h-9 max-w-[180px] items-center gap-2 rounded-lg px-1.5 text-left hover:bg-dk-hover md:flex">
        <Cover id={cur.id} className="h-7 w-7 !rounded-md" />
        <span className="min-w-0 leading-tight">
          <span className="block truncate text-[12px] font-medium">{cur.title}</span>
          <span className="block truncate text-[10.5px] text-dk-fg/70">{p.output.kind === "cast" ? p.output.name : cur.artist}</span>
        </span>
      </button>
      <button className={btn} title={tr("Previous")} aria-label={tr("Previous")} onClick={p.prev}><SkipBack size={15} /></button>
      <button className={btn} title={p.playing ? tr("Pause") : tr("Play")} aria-label={p.playing ? tr("Pause") : tr("Play")} onClick={p.toggle}>{p.playing ? <Pause size={16} /> : <Play size={16} />}</button>
      <button className={btn} title={tr("Next")} aria-label={tr("Next")} onClick={p.next}><SkipForward size={15} /></button>
      <button className={btn} title={tr("Stop the music")} aria-label={tr("Stop the music")} onClick={p.stop}><X size={14} /></button>
    </div>
  );
}
