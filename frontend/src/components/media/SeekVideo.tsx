// The video player of the films and series (Media, the TV, a video sent to the
// TV). A file the browser reads as it is plays natively: the browser seeks
// in it with Range requests. A file the NAS converts on the fly (remux or
// transcode) is a stream that starts at a given second (start=): the
// browser only knows the part it received, so its own time bar showed a few
// seconds and seeking was impossible (0.17.1). Here the time bar is the
// player's own, as long as the film (the duration from the probe); seeking
// inside what was received moves in it, seeking further restarts the stream
// at that second, and the subtitles are shifted with it (start= on the
// subtitle track). ←/→ move 10 seconds, Shift+←/→ or PageUp/PageDown one
// minute; the remote of the TV sends "strata-seek" events (Hdmi.tsx).
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Maximize, Pause, Play, Volume2, VolumeX } from "lucide-react";
import { api, q } from "../../lib/api";
import { cx } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { Spinner } from "../ui";
import { caps } from "../files/MediaPlayer";
import { seekKey, seekPlan } from "../../lib/seek";

export type SubTrack = { index: number; codec: string; lang?: string; title?: string };
export interface VideoProbe {
  installed: boolean;
  plan?: { mode: "native" | "remux" | "transcode"; audioOnly?: boolean };
  duration?: number;
  subtitles?: SubTrack[];
}

/** Seek requests of the TV remote and of other parts of the page. */
export const SEEK_EVENT = "strata-seek";
export const seekBy = (seconds: number) => window.dispatchEvent(new CustomEvent<number>(SEEK_EVENT, { detail: seconds }));

export const clock = (t: number) => {
  if (!isFinite(t) || t < 0) t = 0;
  const h = Math.floor(t / 3600), m = Math.floor((t % 3600) / 60), s = Math.floor(t % 60);
  return (h ? `${h}:${String(m).padStart(2, "0")}` : String(m)) + ":" + String(s).padStart(2, "0");
};

/** Probes the file, then plays it with SeekVideo. */
export function ProbedVideo(props: Omit<Parameters<typeof SeekVideo>[0], "probe">) {
  const probe = useQuery({
    queryKey: ["probe", props.path, "video"],
    queryFn: () => api.get<VideoProbe>(`/api/files/probe${q({ path: props.path, ...caps })}`),
    retry: false, staleTime: 60000,
  });
  if (probe.isLoading) return <div className="flex h-full items-center justify-center"><Spinner /></div>;
  return <SeekVideo {...props} probe={probe.data} />;
}

export function SeekVideo({ path, start, probe, subtitle, className, tv, title, onTime, onEnded, children }: {
  path: string;
  /** Second to start at (resume). */
  start: number;
  probe?: VideoProbe;
  /** Subtitle track index (null: none). */
  subtitle?: number | null;
  className?: string;
  /** Large controls for the TV. */
  tv?: boolean;
  title?: string;
  /** Position and duration of the film, in seconds. */
  onTime?: (at: number, duration: number) => void;
  onEnded?: (duration: number) => void;
  children?: ReactNode;
}) {
  const streamed = !!probe?.installed && !!probe.plan && probe.plan.mode !== "native";
  const duration = probe?.duration ?? 0;
  const ref = useRef<HTMLVideoElement>(null);
  const box = useRef<HTMLDivElement>(null);
  // Converted: the second the stream starts at, and the time in it.
  const [offset, setOffset] = useState(() => (streamed && start > 0 && (!duration || start < duration - 3) ? Math.floor(start) : 0));
  const [current, setCurrent] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [drag, setDrag] = useState<number | null>(null);
  const [muted, setMuted] = useState(false);
  const [volume, setVolume] = useState(1);
  const [shown, setShown] = useState(true);
  const pos = streamed ? offset + current : current;

  const src = streamed
    ? `/api/files/play${q({ path, start: offset || undefined, ...caps })}`
    : `/api/files/play${q({ path, ...caps })}`;
  const subURL = subtitle === null || subtitle === undefined ? "" : `/api/files/subtitle${q({ path, index: subtitle, start: streamed && offset ? offset : undefined })}`;

  useEffect(() => { setCurrent(0); }, [src]);
  useEffect(() => { if (ref.current) { ref.current.volume = volume; ref.current.muted = muted; } }, [volume, muted, src]);

  const seekTo = (target: number) => {
    const v = ref.current;
    if (!v) return;
    if (!streamed) {
      const end = isFinite(v.duration) ? v.duration : duration;
      v.currentTime = Math.max(0, end ? Math.min(end - 0.5, target) : target);
      return;
    }
    const buffered = v.buffered.length ? v.buffered.end(v.buffered.length - 1) : 0;
    const p = seekPlan(target, offset, buffered, duration);
    if (p.restart) setOffset(p.at);
    else v.currentTime = p.at;
  };
  const posRef = useRef(pos);
  posRef.current = pos;
  const seekRef = useRef(seekTo);
  seekRef.current = seekTo;

  // The TV remote and the keyboard.
  useEffect(() => {
    const onSeek = (e: Event) => seekRef.current(posRef.current + ((e as CustomEvent<number>).detail || 0));
    window.addEventListener(SEEK_EVENT, onSeek);
    return () => window.removeEventListener(SEEK_EVENT, onSeek);
  }, []);
  const onKey = (e: React.KeyboardEvent) => {
    const d = seekKey(e);
    if (d) { e.preventDefault(); e.stopPropagation(); seekTo(pos + d); return; }
    if (e.key === " " || e.key === "k") { e.preventDefault(); toggle(); }
  };
  useEffect(() => { box.current?.focus({ preventScroll: true }); }, []);
  // The controls hide while the film plays and the mouse rests.
  useEffect(() => {
    if (!playing) { setShown(true); return; }
    const t = setTimeout(() => setShown(false), 3000);
    return () => clearTimeout(t);
  }, [playing, shown, pos]);

  const toggle = () => { const v = ref.current; if (!v) return; if (v.paused) void v.play().catch(() => {}); else v.pause(); };
  const full = () => { const b = box.current; if (!b) return; if (document.fullscreenElement) void document.exitFullscreen(); else void b.requestFullscreen?.().catch(() => {}); };
  const total = streamed ? duration : (ref.current && isFinite(ref.current.duration) ? ref.current.duration : duration);
  const big = tv ? 30 : 17;

  return (
    <div ref={box} tabIndex={0} onKeyDown={onKey} onMouseMove={() => setShown(true)}
      className={cx("group relative flex items-center justify-center overflow-hidden bg-black outline-none", className)}>
      <video key={src} ref={ref} src={src} autoPlay playsInline preload="auto" data-title={title} data-offset={streamed ? offset : 0} data-duration={total || ""} data-seek="1"
        className={cx("max-h-full w-full", subtitle !== null && subtitle !== undefined && "cuebox")}
        onClick={toggle} onDoubleClick={full}
        onLoadedMetadata={(e) => {
          // A file read as it is starts at its beginning: resume there.
          if (!streamed && start > 0 && (!isFinite(e.currentTarget.duration) || start < e.currentTarget.duration - 3)) e.currentTarget.currentTime = start;
        }}
        onTimeUpdate={(e) => { const t = e.currentTarget.currentTime; setCurrent(t); onTime?.((streamed ? offset : 0) + t, total || 0); }}
        onPlay={() => setPlaying(true)} onPause={() => setPlaying(false)}
        onEnded={() => onEnded?.(total || pos)}>
        {subURL && <track key={subURL} kind="subtitles" src={subURL} default label={tr("Subtitles")} />}
      </video>
      {children}
      <div className={cx("absolute inset-x-0 bottom-0 flex items-center gap-2 bg-gradient-to-t from-black/80 to-transparent px-3 pb-2 pt-8 text-white transition-opacity",
        tv ? "gap-5 px-10 pb-8 text-[26px]" : "text-[12px]", shown ? "opacity-100" : "opacity-0 group-focus-within:opacity-100")}>
        <button type="button" className="rounded-lg p-1.5 hover:bg-white/15" title={playing ? tr("Pause") : tr("Play")} aria-label={playing ? tr("Pause") : tr("Play")} onClick={toggle}>
          {playing ? <Pause size={big} /> : <Play size={big} />}
        </button>
        <span className={cx("mono text-right tabular-nums", tv ? "w-32" : "w-14")}>{clock(drag ?? pos)}</span>
        <input type="range" min={0} max={Math.max(1, Math.floor(total))} step={1} value={Math.floor(drag ?? pos)} aria-label={tr("Position")}
          className="min-w-0 flex-1 accent-[var(--accent)]"
          onChange={(e) => setDrag(+e.target.value)}
          onPointerUp={() => { if (drag !== null) { seekTo(drag); setDrag(null); } }}
          onKeyDown={(e) => { const d = seekKey(e); if (d) { e.preventDefault(); e.stopPropagation(); seekTo(pos + d); } }}
          onKeyUp={() => { if (drag !== null) { seekTo(drag); setDrag(null); } }} />
        <span className={cx("mono tabular-nums", tv ? "w-32" : "w-14")}>{total ? clock(total) : "—"}</span>
        {!tv && <>
          <button type="button" className="rounded-lg p-1.5 hover:bg-white/15" title={tr("Mute")} aria-label={tr("Mute")} onClick={() => setMuted(!muted)}>
            {muted || volume === 0 ? <VolumeX size={15} /> : <Volume2 size={15} />}
          </button>
          <input type="range" min={0} max={1} step={0.05} value={muted ? 0 : volume} aria-label={tr("Volume")} className="w-20 accent-[var(--accent)] max-sm:hidden" onChange={(e) => { setVolume(+e.target.value); setMuted(false); }} />
          <button type="button" className="rounded-lg p-1.5 hover:bg-white/15" title={tr("Full screen")} aria-label={tr("Full screen")} onClick={full}><Maximize size={15} /></button>
        </>}
      </div>
    </div>
  );
}
