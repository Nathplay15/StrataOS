// The extras of the family chat (api/h_chat_extras.go): voice messages
// (recorded in the browser or the Android app, played in the conversation,
// their words written down by the local speech to text on request) and the
// search of messages (one conversation, or all those of the reader).
import { useCallback, useEffect, useRef, useState, type MouseEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Captions, Mic, Pause, Play, Send, Trash2 } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { cx, dateTime } from "../lib/format";
import { lang, locale, srv, tr } from "../lib/i18n";
import { markTerms, recordBlocker, searchTerms, snippet, voiceLength, voiceMime } from "../lib/chatExtras";
import { Button, ErrorBox, IconButton, Spinner } from "../components/ui";

export interface VoiceFile { id: string; name: string; type: string; size: number; voice?: boolean; duration?: number }
export interface VoiceMsg { seq: number; from?: string; time: string; text?: string; file?: VoiceFile; transcript?: string; deleted?: boolean }

const base = (conv: string) => `/api/chat/conversations/${encodeURIComponent(conv)}`;

/** Sends a voice message: the raw recording, its length in the address. */
export async function uploadVoice(conv: string, blob: Blob, duration: number): Promise<VoiceMsg> {
  const res = await fetch(`${base(conv)}/voice?duration=${duration.toFixed(1)}`, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: blob,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as VoiceMsg;
}

/* ---------- Recording ---------- */

/** Records a voice message with the microphone. onDone receives the
 *  recording when it is sent (the Send button, or the longest length
 *  reached); a cancelled one is thrown away. */
export function useVoiceRecorder(maxSec: number, onDone: (b: Blob, seconds: number) => void, onError: (msg: string) => void) {
  const [recording, setRecording] = useState(false);
  const [elapsed, setElapsed] = useState(0);
  const rec = useRef<MediaRecorder | null>(null);
  const stream = useRef<MediaStream | null>(null);
  const chunks = useRef<Blob[]>([]);
  const started = useRef(0);
  const keep = useRef(false);
  const done = useRef(onDone);
  const fail = useRef(onError);
  done.current = onDone;
  fail.current = onError;

  const release = () => {
    stream.current?.getTracks().forEach((t) => t.stop());
    stream.current = null;
    rec.current = null;
    setRecording(false);
    setElapsed(0);
  };

  const stop = useCallback((send: boolean) => {
    keep.current = send;
    const r = rec.current;
    if (r && r.state !== "inactive") r.stop(); else release();
  }, []);

  const starting = useRef(false);
  const start = async () => {
    if (rec.current || starting.current) return;
    starting.current = true;
    try {
      await begin();
    } finally {
      starting.current = false;
    }
  };

  const begin = async () => {
    const why = recordBlocker({
      secure: window.isSecureContext,
      mediaDevices: !!navigator.mediaDevices?.getUserMedia,
      recorder: typeof MediaRecorder !== "undefined",
    });
    if (why === "insecure") { fail.current(tr("Voice messages need a secure connection: open StrataOS with https:// (or the app).")); return; }
    if (why) { fail.current(tr("This browser cannot record a voice message.")); return; }
    try {
      stream.current = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true } });
    } catch {
      fail.current(tr("The microphone could not be used: allow it for this site in the browser (or the app) and try again."));
      return;
    }
    const mime = voiceMime((t) => MediaRecorder.isTypeSupported(t));
    let r: MediaRecorder;
    try {
      r = new MediaRecorder(stream.current, mime ? { mimeType: mime, audioBitsPerSecond: 32000 } : { audioBitsPerSecond: 32000 });
    } catch {
      release();
      fail.current(tr("This browser cannot record a voice message."));
      return;
    }
    chunks.current = [];
    keep.current = false;
    r.ondataavailable = (e) => { if (e.data.size) chunks.current.push(e.data); };
    r.onstop = () => {
      const seconds = Math.min((performance.now() - started.current) / 1000, maxSec);
      const blob = new Blob(chunks.current, { type: r.mimeType || mime || "audio/webm" });
      const send = keep.current;
      chunks.current = [];
      release();
      if (!send) return;
      if (blob.size === 0 || seconds < 0.7) fail.current(tr("The recording is too short: keep talking a little longer."));
      else done.current(blob, seconds);
    };
    started.current = performance.now();
    r.start(1000);
    rec.current = r;
    setRecording(true);
  };

  // The clock, and the end at the longest length (the message is then sent).
  useEffect(() => {
    if (!recording) return;
    const id = window.setInterval(() => {
      const s = (performance.now() - started.current) / 1000;
      setElapsed(s);
      if (s >= maxSec) stop(true);
    }, 250);
    return () => window.clearInterval(id);
  }, [recording, maxSec, stop]);

  // Leaving the conversation throws a recording in progress away.
  useEffect(() => () => {
    keep.current = false;
    if (rec.current && rec.current.state !== "inactive") rec.current.stop();
    stream.current?.getTracks().forEach((t) => t.stop());
  }, []);

  return { recording, elapsed, start, stop };
}

/** The bar shown instead of the text box while recording. */
export function RecordingBar({ elapsed, maxSec, onCancel, onSend }: { elapsed: number; maxSec: number; onCancel: () => void; onSend: () => void }) {
  return (
    <div className="flex items-center gap-1.5" role="group" aria-label={tr("Recording a voice message")}>
      <IconButton title={tr("Cancel the recording")} onClick={onCancel}><Trash2 size={18} /></IconButton>
      <div className="flex min-h-[40px] flex-1 items-center gap-2.5 rounded-2xl border border-danger/40 bg-panel-2 px-3.5">
        <span className="h-2.5 w-2.5 shrink-0 animate-pulse rounded-full bg-danger" aria-hidden />
        <span className="text-[13.5px] font-medium tabular-nums" aria-live="off">{voiceLength(elapsed)}</span>
        <span className="h-1 min-w-0 flex-1 overflow-hidden rounded-full bg-line" aria-hidden>
          <span className="block h-full bg-danger/70" style={{ width: `${Math.min(100, (elapsed / maxSec) * 100)}%` }} />
        </span>
        <span className="shrink-0 text-[11.5px] text-muted">{tr("{0} at most", voiceLength(maxSec))}</span>
      </div>
      <Button variant="primary" className="h-10 rounded-full px-3" aria-label={tr("Send the voice message")} title={tr("Send the voice message")} onClick={onSend}><Send size={17} /></Button>
    </div>
  );
}

/** The microphone button of the text box. */
export function MicButton({ onClick }: { onClick: () => void }) {
  return (
    <Button variant="primary" className="h-10 rounded-full px-3" aria-label={tr("Record a voice message")} title={tr("Record a voice message")} onClick={onClick}>
      <Mic size={17} />
    </Button>
  );
}

/* ---------- Playing ---------- */

/** A voice message in the conversation: play, its length, its words. */
export function VoiceMessage({ conv, m, mine, canTranscribe, onUpdated }: {
  conv: string; m: VoiceMsg; mine: boolean; canTranscribe: boolean; onUpdated: (m: VoiceMsg) => void;
}) {
  const f = m.file!;
  const audio = useRef<HTMLAudioElement>(null);
  const [playing, setPlaying] = useState(false);
  const [at, setAt] = useState(0);
  const [broken, setBroken] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  // Recordings from some browsers carry no length: the one measured when recorded.
  const length = () => {
    const d = audio.current?.duration;
    return d && Number.isFinite(d) ? d : f.duration ?? 0;
  };
  if (broken) return <span className="text-[12.5px] italic opacity-80">{tr("This file is no longer available.")}</span>;

  const toggle = () => {
    const a = audio.current;
    if (!a) return;
    if (a.paused) void a.play().catch(() => setBroken(true)); else a.pause();
  };
  const seek = (e: MouseEvent<HTMLDivElement>) => {
    const a = audio.current;
    const len = length();
    if (!a || !len) return;
    const r = e.currentTarget.getBoundingClientRect();
    a.currentTime = Math.max(0, Math.min(len, ((e.clientX - r.left) / r.width) * len));
  };
  const transcribe = async () => {
    setBusy(true);
    setErr("");
    try {
      onUpdated(await api.post<VoiceMsg>(`${base(conv)}/messages/${m.seq}/transcribe`));
    } catch (e) {
      setErr(srv((e as Error).message));
    } finally {
      setBusy(false);
    }
  };
  const len = length();
  return (
    <div className="min-w-[200px] max-w-[300px]">
      <div className="flex items-center gap-2.5">
        <audio ref={audio} src={`${base(conv)}/files/${f.id}`} preload="metadata" hidden
          onPlay={() => setPlaying(true)} onPause={() => setPlaying(false)} onEnded={() => { setPlaying(false); setAt(0); }}
          onTimeUpdate={(e) => setAt(e.currentTarget.currentTime)} onError={() => setBroken(true)} />
        <button type="button" onClick={toggle} aria-label={playing ? tr("Pause") : tr("Play the voice message")} title={playing ? tr("Pause") : tr("Play the voice message")}
          className={cx("inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-full", mine ? "bg-white/20 hover:bg-white/30" : "bg-accent text-white hover:brightness-110")}>
          {playing ? <Pause size={16} /> : <Play size={16} className="translate-x-px" />}
        </button>
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <div role="slider" tabIndex={-1} aria-label={tr("Position in the voice message")} aria-valuemin={0} aria-valuemax={Math.round(len)} aria-valuenow={Math.round(at)}
            className={cx("h-1.5 cursor-pointer overflow-hidden rounded-full", mine ? "bg-white/30" : "bg-line")} onClick={seek}>
            <span className={cx("block h-full", mine ? "bg-white" : "bg-accent")} style={{ width: len ? `${Math.min(100, (at / len) * 100)}%` : "0%" }} />
          </div>
          <span className={cx("flex items-center gap-1 text-[11.5px] tabular-nums", mine ? "text-white/80" : "text-muted")}>
            <Mic size={11} aria-hidden />{playing || at > 0 ? `${voiceLength(at)} / ${voiceLength(len)}` : voiceLength(len)}
          </span>
        </div>
      </div>
      {m.transcript ? (
        <p className={cx("mt-1.5 flex gap-1.5 border-t pt-1.5 text-[13px] italic", mine ? "border-white/25" : "border-line")}>
          <Captions size={14} className="mt-0.5 shrink-0 opacity-75" aria-label={tr("Words of the voice message")} />
          <span className="whitespace-pre-wrap break-words [overflow-wrap:anywhere]">{m.transcript}</span>
        </p>
      ) : canTranscribe ? (
        <div className="mt-1">
          <button type="button" disabled={busy} onClick={transcribe}
            className={cx("inline-flex items-center gap-1 text-[12px] underline-offset-2 hover:underline disabled:no-underline", mine ? "text-white/85" : "text-accent")}>
            {busy ? <><Spinner />{tr("Writing down the words…")}</> : <><Captions size={13} />{tr("Show the words")}</>}
          </button>
          {err && <span className={cx("block text-[12px]", mine ? "text-white" : "text-danger")}>{err}</span>}
        </div>
      ) : null}
    </div>
  );
}

/* ---------- Search ---------- */

interface Hit { conv: string; message: VoiceMsg }

/** The text of a search shown after a delay (no request per key). */
export function useDebounced<T>(v: T, ms = 300): T {
  const [d, setD] = useState(v);
  useEffect(() => {
    const id = window.setTimeout(() => setD(v), ms);
    return () => window.clearTimeout(id);
  }, [v, ms]);
  return d;
}

function Marked({ text, terms }: { text: string; terms: string[] }) {
  return <>{markTerms(text, terms).map((p, i) => p.hit ? <mark key={i} className="rounded-sm bg-warn/35 px-px text-fg">{p.v}</mark> : <span key={i}>{p.v}</span>)}</>;
}

/** The messages found: in one conversation (conv), or in all those of the
 *  reader; a click opens the conversation at the message. */
export function SearchResults({ q, conv, me, convName, onOpen }: {
  q: string; conv?: string; me: string; convName: (id: string) => string; onOpen: (conv: string, seq: number) => void;
}) {
  const terms = searchTerms(q);
  const res = useQuery({
    queryKey: ["chat-search", conv ?? "", q],
    queryFn: () => api.get<{ hits: Hit[]; more: boolean }>(`/api/chat/search?q=${encodeURIComponent(q)}${conv ? `&conv=${encodeURIComponent(conv)}` : ""}`),
    enabled: terms.length > 0,
    staleTime: 10_000,
  });
  if (!terms.length) return <p className="p-3 text-[13px] text-muted">{tr("Type at least two letters.")}</p>;
  if (res.isLoading) return <Spinner />;
  if (res.error) return <div className="p-3"><ErrorBox error={res.error} /></div>;
  const hits = res.data?.hits ?? [];
  if (!hits.length) return <p className="p-3 text-[13px] text-muted">{tr("No message found.")}</p>;
  return (
    <ul aria-label={tr("Messages found")}>
      {hits.map((h) => {
        const m = h.message;
        const body = m.text || m.transcript || (m.file && !m.file.voice ? m.file.name : "");
        return (
          <li key={h.conv + ":" + m.seq}>
            <button type="button" onClick={() => onOpen(h.conv, m.seq)} className="flex w-full flex-col gap-0.5 border-b border-line/60 px-3 py-2 text-left hover:bg-panel-2">
              <span className="flex items-baseline gap-2 text-[12px] text-muted">
                <span className="truncate font-medium text-fg">{conv ? (m.from === me ? tr("You") : m.from) : `${convName(h.conv)} · ${m.from === me ? tr("You") : m.from}`}</span>
                <span className="ml-auto shrink-0" title={dateTime(m.time)}>{new Date(m.time).toLocaleDateString(locale, { day: "numeric", month: "short", year: "numeric" })}</span>
              </span>
              <span className="line-clamp-2 text-[13px]">
                {m.file?.voice && <Mic size={12} className="mr-1 inline align-[-1px] text-muted" aria-label={tr("Voice message")} />}
                <Marked text={snippet(body, terms)} terms={terms} />
              </span>
            </button>
          </li>
        );
      })}
      {res.data?.more && <li className="p-3 text-[12px] text-muted">{tr("Only the most recent messages found are shown: add a word to narrow the search.")}</li>}
    </ul>
  );
}
