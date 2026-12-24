// Speech to text (whisper.cpp on the NAS): the component card of the
// settings (models, language, subtitle format, background work), the
// "Generate subtitles" action of the players and the transcript panel shown
// under a video or a voice note.
import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Captions, Copy, FileText, Mic, Plus, RefreshCw, Search, Trash2, X } from "lucide-react";
import { api, q } from "../lib/api";
import { useAction } from "../lib/hooks";
import { useJobs } from "../lib/jobs";
import { bytes, cx } from "../lib/format";
import { locale, tr } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import type { Job } from "../lib/types";
import { Badge, Button, ErrorBox, Field, Input, Notice, Select, Switch, useUI } from "./ui";
import { FolderPicker } from "./FolderPicker";
import { LimitsFields, PAUSE_REASONS, type Limits } from "./BackgroundLimits";

export type STTSettings = { language?: string; format?: string; auto?: boolean; voiceFolders: string[]; limits?: Limits };
export type STTBackground = { running: boolean; paused: string; current: string; done: number; total: number; generated: number; error: string };
export type STTState = {
  installed: boolean; binary: boolean; ffmpeg: boolean; model: string; slow: boolean; arch: string; memory: number;
  models: { id: string; file: string; size: number; ram: number; sha256: string; downloaded: boolean }[];
  /** Administrators only. */
  settings?: STTSettings; languages?: string[]; threads?: number; background?: STTBackground;
};
export type STTTranscript = { text: string; cues: { start: number; end: number; text: string }[]; source?: string; lang?: string };

export const useSTT = () => useQuery({ queryKey: ["stt"], queryFn: () => api.get<STTState>("/api/stt"), staleTime: 30000 });

const MODEL_LABELS: Record<string, () => string> = {
  tiny: () => tr("Quickest"),
  fast: () => tr("Fast"),
  better: () => tr("Better quality"),
  best: () => tr("Best quality"),
};
const MODEL_HINTS: Record<string, () => string> = {
  tiny: () => tr("For small boxes and short, clear voice notes. More mistakes."),
  fast: () => tr("Good for voice notes and clear speech."),
  better: () => tr("Fewer mistakes, about three times slower."),
  best: () => tr("The fewest mistakes, even with accents and noise. Needs a strong processor."),
};
const modelLabel = (id: string) => MODEL_LABELS[id]?.() ?? id;

const SPEECH_PAUSES: Record<string, string> = {
  ...PAUSE_REASONS,
  battery: tr("Paused while the NAS runs on battery"),
};

/** The name of a language in the interface language (the code otherwise). */
export function languageName(code: string): string {
  try {
    const n = new Intl.DisplayNames([locale], { type: "language" }).of(code);
    return n ? n.charAt(0).toLocaleUpperCase(locale) + n.slice(1) : code;
  } catch {
    return code;
  }
}

const clock = (t: number) => {
  const h = Math.floor(t / 3600), m = Math.floor((t % 3600) / 60), s = Math.floor(t % 60);
  return (h ? `${h}:${String(m).padStart(2, "0")}` : String(m)) + ":" + String(s).padStart(2, "0");
};

const baseName = (p: string) => p.slice(p.lastIndexOf("/") + 1);

/** Settings card: install speech to text, choose its model, its language,
 * the subtitle format and the background work. */
export function SpeechToTextCard() {
  const st = useSTT();
  const ui = useUILevel();
  const simple = simpleMode(ui);
  const { confirm } = useUI();
  const [model, setModel] = useState<string | null>(null);
  const install = useAction((m: string) => api.post("/api/stt/install", { model: m }));
  const remove = useAction((m: string) => api.del(`/api/stt/models/${encodeURIComponent(m)}`), { success: tr("Model removed.") });
  const d = st.data;
  if (!d) return <ErrorBox error={st.error} />;
  const chosen = model ?? (d.model && d.model !== "custom" ? d.model : "fast");
  const models = [...d.models].sort((a, b) => a.size - b.size);
  return (
    <div className="space-y-3">
      <p className="text-[13px]">{tr("Turns what is said in a video or a voice note into text, on the NAS itself: nothing is sent to the Internet. The text becomes subtitles for the film and is found by the search.")}</p>
      {d.installed
        ? <Notice tone="info">{tr("Installed. Model in use: {0}.", d.model === "custom" ? tr("your own model") : modelLabel(d.model))}</Notice>
        : <Notice tone="warn">{tr("Not installed yet.")}</Notice>}
      {d.slow && <Notice tone="warn">{tr("This NAS has an ARM processor (such as a Raspberry Pi): transcription is slow, about as long as the video or longer. The fast model is recommended.")}</Notice>}
      <p className="text-[12px] text-muted">{tr("Every model understands about a hundred languages. A bigger model makes fewer mistakes but is slower and needs more memory.")}</p>
      <div className="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label={tr("Model")}>
        {models.map((m) => {
          const heavy = d.memory > 0 && m.ram > d.memory * 0.6;
          return (
            <label key={m.id} className={cx("flex cursor-pointer items-start gap-2 rounded-xl border p-3", chosen === m.id ? "border-accent bg-accent/5" : "border-line")}>
              <input type="radio" name="stt-model" className="mt-1" checked={chosen === m.id} onChange={() => setModel(m.id)} />
              <span className="min-w-0 flex-1">
                <span className="flex flex-wrap items-center gap-1.5 font-medium">
                  {modelLabel(m.id)} <span className="text-[12px] text-muted">{tr("download {0}", bytes(m.size))}</span>
                  {m.id === "fast" && <Badge tone="accent">{tr("Recommended")}</Badge>}
                  {d.model === m.id && <Badge tone="ok">{tr("In use")}</Badge>}
                  {m.downloaded && d.model !== m.id && <Badge>{tr("Downloaded")}</Badge>}
                </span>
                <span className="block text-[12px] text-muted">{MODEL_HINTS[m.id]?.()}</span>
                <span className={cx("block text-[12px]", heavy ? "text-warn" : "text-muted")}>
                  {heavy ? tr("Needs about {0} of memory: too much for this NAS.", bytes(m.ram, 0)) : tr("Needs about {0} of memory.", bytes(m.ram, 0))}
                </span>
                {!simple && <span className="mono block break-all text-[10.5px] text-muted" title={tr("SHA-256 fingerprint checked after the download")}>SHA-256 {m.sha256}</span>}
                {m.downloaded && d.model !== m.id && (
                  <Button size="sm" variant="ghost" className="mt-1" icon={<Trash2 size={13} />} loading={remove.isPending && remove.variables === m.id}
                    onClick={async (e) => {
                      e.preventDefault();
                      if (await confirm({ title: tr("Remove the model \"{0}\"?", modelLabel(m.id)), text: tr("It frees {0}. You can download it again later.", bytes(m.size)), confirm: tr("Remove"), danger: true })) remove.mutate(m.id);
                    }}>{tr("Remove")}</Button>
                )}
              </span>
            </label>
          );
        })}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="primary" icon={<Mic size={14} />} loading={install.isPending} disabled={d.installed && chosen === d.model}
          onClick={() => install.mutate(chosen)}>
          {d.installed ? tr("Use this model") : tr("Install speech to text")}
        </Button>
        <span className="text-[12px] text-muted">{tr("The program and the model are checked against their known fingerprint before use.")}</span>
      </div>
      {d.installed && d.settings && <SpeechSettings state={d} settings={d.settings} simple={simple} />}
    </div>
  );
}

/** Language, subtitle format and background work (administrators). */
function SpeechSettings({ state, settings, simple }: { state: STTState; settings: STTSettings; simple: boolean }) {
  const [s, setS] = useState<STTSettings>(settings);
  const [folder, setFolder] = useState("");
  useEffect(() => setS(settings), [settings]);
  const save = useAction(() => api.put("/api/stt/settings", s), { success: tr("Saved") });
  const scan = useAction(() => api.post("/api/stt/background/scan"), { success: tr("The NAS looks for videos and voice notes to do.") });
  const langs = useMemo(() => (state.languages ?? []).map((c) => ({ c, n: languageName(c) })).sort((a, b) => a.n.localeCompare(b.n, locale)), [state.languages]);
  const changed = JSON.stringify(s) !== JSON.stringify(settings);
  const bg = state.background;
  const addFolder = () => {
    const f = folder.trim();
    if (f && !s.voiceFolders.includes(f)) setS({ ...s, voiceFolders: [...s.voiceFolders, f] });
    setFolder("");
  };
  return (
    <div className="space-y-4 border-t border-line pt-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("Spoken language")} hint={tr("Detected for each video, or always the one you choose.")}>
          <Select value={s.language ?? ""} onChange={(e) => setS({ ...s, language: e.target.value })}>
            <option value="">{tr("Detect automatically")}</option>
            {langs.map((l) => <option key={l.c} value={l.c}>{l.n}</option>)}
          </Select>
        </Field>
        <Field label={tr("Subtitle files")} hint={tr("SRT works with every player. WebVTT is the format of web browsers.")}>
          <Select value={s.format || "srt"} onChange={(e) => setS({ ...s, format: e.target.value })}>
            <option value="srt">SRT (.srt)</option>
            <option value="vtt">WebVTT (.vtt)</option>
          </Select>
        </Field>
      </div>
      <div className="space-y-2">
        <div className="text-[13px] font-medium">{tr("In the background")}</div>
        <Switch checked={!!s.auto} onChange={(v) => setS({ ...s, auto: v })} label={tr("Write the missing subtitles of the films")}
          hint={tr("Every video of the Cinema library without any subtitles gets them from its audio, one at a time.")} />
        <Field label={tr("Voice-note folders")} hint={tr("The voice notes and other recordings of these folders are turned into text, so the search finds them by their words.")}>
          <div className="space-y-2">
            {s.voiceFolders.map((f) => (
              <div key={f} className="flex items-center gap-2 text-[12.5px]">
                <span className="mono min-w-0 flex-1 truncate" title={f}>{f}</span>
                <Button size="sm" variant="ghost" icon={<X size={13} />} aria-label={tr("Remove {0}", f)} onClick={() => setS({ ...s, voiceFolders: s.voiceFolders.filter((x) => x !== f) })} />
              </div>
            ))}
            <div className="flex gap-2">
              <div className="min-w-0 flex-1"><FolderPicker value={folder} onChange={setFolder} allowShare={false} label={tr("Voice-note folder")} /></div>
              <Button icon={<Plus size={14} />} disabled={!folder.trim()} onClick={addFolder}>{tr("Add")}</Button>
            </div>
          </div>
        </Field>
        <p className="text-[12px] text-muted">{tr("It only works when the NAS has nothing else to do: it pauses while someone watches a film, during a backup or another task, and while the NAS runs on battery (UPS or laptop).")}</p>
        {!simple && <LimitsFields value={s.limits ?? {}} onChange={(l) => setS({ ...s, limits: l })} busyAlways />}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="primary" loading={save.isPending} disabled={!changed} onClick={() => save.mutate()}>{tr("Save")}</Button>
        {(settings.auto || settings.voiceFolders.length > 0) && <Button icon={<RefreshCw size={14} />} loading={scan.isPending} onClick={() => scan.mutate()}>{tr("Look now")}</Button>}
      </div>
      {bg && (settings.auto || settings.voiceFolders.length > 0) && <BackgroundStatus bg={bg} />}
    </div>
  );
}

function BackgroundStatus({ bg }: { bg: STTBackground }) {
  return (
    <div className="space-y-1 rounded-xl bg-panel-2 p-3 text-[12.5px]" aria-live="polite">
      {bg.running && bg.total > 0 ? (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <span>{tr("{0} of {1} files looked at", String(bg.done), String(bg.total))}</span>
            {bg.paused ? <Badge tone="warn">{SPEECH_PAUSES[bg.paused] ?? bg.paused}</Badge> : bg.current && <Badge tone="accent">{tr("Working")}</Badge>}
          </div>
          {bg.current && <div className="truncate text-muted" title={bg.current}>{baseName(bg.current)}</div>}
        </>
      ) : <div className="text-muted">{tr("Nothing to do right now.")}</div>}
      {bg.generated > 0 && <div className="text-muted">{tr("Written since the NAS started: {0}", String(bg.generated))}</div>}
      {bg.error && <ErrorBox error={new Error(bg.error)} />}
    </div>
  );
}

/** The subtitles of a video in the viewer's language are missing: offer to
 * generate them (a task with progress). */
export function GenerateSubtitles({ path, admin, onSettings }: { path: string; admin: boolean; onSettings?: () => void }) {
  const st = useSTT();
  const { jobs } = useJobs();
  const [job, setJob] = useState<string | null>(null);
  const gen = useAction(() => api.post<Job>("/api/stt/subtitles", { path }), { onDone: (j) => setJob(j?.id ?? null) });
  const cur = jobs.find((j) => j.id === job);
  if (!st.data) return null;
  if (!st.data.installed) {
    return (
      <div className="flex flex-wrap items-center gap-2 text-[12.5px] text-muted">
        <Captions size={14} />
        {admin
          ? <>{tr("No subtitles in your language. Speech to text can write them: install it in Settings.")}{onSettings && <Button size="sm" onClick={onSettings}>{tr("Open settings")}</Button>}</>
          : tr("No subtitles in your language. Ask your administrator to install speech to text to generate them.")}
      </div>
    );
  }
  return (
    <div className="space-y-1.5">
      <div className="flex flex-wrap items-center gap-2 text-[12.5px]">
        <Captions size={14} className="text-muted" />
        <span className="text-muted">{tr("No subtitles in your language.")}</span>
        {cur?.status === "running" ? (
          <span className="flex items-center gap-2">
            <span className="h-1.5 w-28 overflow-hidden rounded-full bg-panel-2"><span className="block h-full bg-accent transition-all" style={{ width: `${Math.max(3, cur.progress)}%` }} /></span>
            {cur.progress >= 0 ? `${Math.round(cur.progress)} %` : tr("Waiting…")}
          </span>
        ) : cur?.status === "success" ? (
          <Badge tone="ok">{tr("Subtitles ready: choose them in the list above.")}</Badge>
        ) : (
          <Button size="sm" icon={<Captions size={14} />} loading={gen.isPending} onClick={() => gen.mutate()}>{tr("Generate subtitles")}</Button>
        )}
      </div>
      <p className="text-[11.5px] text-muted">{st.data.slow
        ? tr("The subtitles are in the language spoken in the video. This NAS is slow at it: count about the length of the video.")
        : tr("The subtitles are in the language spoken in the video. It takes a few minutes; you can close this window.")}</p>
      {cur?.status === "failed" && <ErrorBox error={new Error(cur.error ?? tr("failed"))} />}
    </div>
  );
}

/** The transcript of a video or voice note, when there is one: its timed
 * lines follow the playback (time, in seconds) and a click jumps there
 * (onSeek); without timed lines, the plain text. */
export function TranscriptPanel({ path, time, onSeek, className }: { path: string; time?: number; onSeek?: (t: number) => void; className?: string }) {
  const tq = useQuery({
    queryKey: ["stt-transcript", path],
    queryFn: () => api.get<STTTranscript>(`/api/stt/transcript${q({ path })}`),
    retry: false,
    staleTime: 60000,
  });
  const { toast } = useUI();
  const [open, setOpen] = useState(true);
  const [find, setFind] = useState("");
  const list = useRef<HTMLDivElement>(null);
  const d = tq.data;
  const cues = d?.cues ?? [];
  const active = time === undefined ? -1 : cues.findIndex((c) => time >= c.start && time < c.end);
  const shown = useMemo(() => {
    const f = find.trim().toLocaleLowerCase(locale);
    return cues.map((c, i) => ({ ...c, i })).filter((c) => !f || c.text.toLocaleLowerCase(locale).includes(f));
  }, [cues, find]);
  useEffect(() => {
    if (active < 0 || find) return;
    const el = list.current?.querySelector<HTMLElement>(`[data-cue="${active}"]`);
    if (el && list.current) list.current.scrollTop = el.offsetTop - list.current.offsetTop - 40;
  }, [active, find]);
  if (!d?.text) return null;
  const copy = async () => {
    try { await navigator.clipboard.writeText(d.text); toast(tr("Copied")); } catch { /* not allowed */ }
  };
  return (
    <div className={cx("border-t border-line bg-panel p-3", className)}>
      <div className="mb-1 flex flex-wrap items-center gap-2">
        <button type="button" className="flex items-center gap-1.5 text-[12.5px] font-medium" aria-expanded={open} onClick={() => setOpen(!open)}>
          <FileText size={14} className="text-muted" /> {tr("Transcript")}
        </button>
        {d.lang && <Badge>{languageName(d.lang)}</Badge>}
        <span className="flex-1" />
        {open && cues.length > 8 && (
          <span className="flex items-center gap-1">
            <Search size={13} className="text-muted" />
            <Input value={find} onChange={(e) => setFind(e.target.value)} placeholder={tr("Find in the transcript")} aria-label={tr("Find in the transcript")} className="!h-7 w-44 text-[12px]" />
          </span>
        )}
        <Button size="sm" variant="ghost" icon={<Copy size={13} />} title={tr("Copy the text")} aria-label={tr("Copy the text")} onClick={() => void copy()} />
      </div>
      {open && (cues.length > 0 ? (
        <div ref={list} className="max-h-48 space-y-0.5 overflow-auto text-[12.5px]">
          {shown.map((c) => (
            <button key={c.i} type="button" data-cue={c.i} disabled={!onSeek} onClick={() => onSeek?.(c.start)}
              className={cx("flex w-full gap-2 rounded px-1.5 py-0.5 text-left", c.i === active ? "bg-accent/15" : onSeek && "hover:bg-panel-2")}>
              <span className="mono w-12 shrink-0 text-muted">{clock(c.start)}</span>
              <span className="min-w-0">{c.text}</span>
            </button>
          ))}
          {shown.length === 0 && <div className="text-muted">{tr("Not found in the transcript.")}</div>}
        </div>
      ) : <pre className="max-h-48 overflow-auto whitespace-pre-wrap text-[12.5px]">{d.text.trim()}</pre>)}
    </div>
  );
}
