// Speech to text (whisper.cpp on the NAS): the component card of the
// settings, and the "Generate subtitles" action of the players.
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Captions, Mic } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { useJobs } from "../lib/jobs";
import { bytes } from "../lib/format";
import { tr } from "../lib/i18n";
import type { Job } from "../lib/types";
import { Badge, Button, ErrorBox, Notice } from "./ui";

export type STTState = {
  installed: boolean; binary: boolean; ffmpeg: boolean; model: string; slow: boolean; arch: string;
  models: { id: string; file: string; size: number; downloaded: boolean }[];
};

export const useSTT = () => useQuery({ queryKey: ["stt"], queryFn: () => api.get<STTState>("/api/stt"), staleTime: 30000 });

const modelLabel = (id: string) => (id === "fast" ? tr("Fast") : id === "better" ? tr("Better quality") : id);
const modelHint = (id: string) => (id === "fast" ? tr("Good for voice notes and clear speech.") : tr("Fewer mistakes, about three times slower."));

/** Settings card: install speech to text and choose its model. */
export function SpeechToTextCard() {
  const st = useSTT();
  const [model, setModel] = useState<string | null>(null);
  const install = useAction((m: string) => api.post("/api/stt/install", { model: m }));
  const d = st.data;
  if (!d) return <ErrorBox error={st.error} />;
  const chosen = model ?? (d.model && d.model !== "custom" ? d.model : "fast");
  return (
    <div className="space-y-3">
      <p className="text-[13px]">{tr("Turns what is said in a video or a voice note into text, on the NAS itself: nothing is sent to the Internet. The text becomes subtitles for the film and is found by the search.")}</p>
      {d.installed
        ? <Notice tone="info">{tr("Installed. Model in use: {0}.", d.model === "custom" ? tr("your own model") : modelLabel(d.model))}</Notice>
        : <Notice tone="warn">{tr("Not installed yet.")}</Notice>}
      {d.slow && <Notice tone="warn">{tr("This NAS has an ARM processor (such as a Raspberry Pi): transcription is slow, about as long as the video or longer. The fast model is recommended.")}</Notice>}
      <div className="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label={tr("Model")}>
        {d.models.map((m) => (
          <label key={m.id} className={`flex cursor-pointer items-start gap-2 rounded-xl border p-3 ${chosen === m.id ? "border-accent bg-accent/5" : "border-line"}`}>
            <input type="radio" name="stt-model" className="mt-1" checked={chosen === m.id} onChange={() => setModel(m.id)} />
            <span className="min-w-0">
              <span className="flex flex-wrap items-center gap-1.5 font-medium">
                {modelLabel(m.id)} <span className="text-muted text-[12px]">{tr("download {0}", bytes(m.size))}</span>
                {m.id === "fast" && <Badge tone="accent">{tr("Recommended")}</Badge>}
                {d.model === m.id && <Badge tone="ok">{tr("In use")}</Badge>}
              </span>
              <span className="block text-[12px] text-muted">{modelHint(m.id)}</span>
            </span>
          </label>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="primary" icon={<Mic size={14} />} loading={install.isPending} disabled={d.installed && chosen === d.model}
          onClick={() => install.mutate(chosen)}>
          {d.installed ? tr("Use this model") : tr("Install speech to text")}
        </Button>
        <span className="text-[12px] text-muted">{tr("The program and the model are checked against their known fingerprint before use.")}</span>
      </div>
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
