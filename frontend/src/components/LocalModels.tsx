import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bot, Download, HardDrive, MemoryStick, RefreshCw, Trash2 } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { ago, bytes } from "../lib/format";
import { Badge, Button, ErrorBox, Field, IconButton, Input, Notice, useUI } from "./ui";
import { tr } from "../lib/i18n";

export type LocalModel = { name: string; size: number; family?: string; parameterSize?: string; quantization?: string; modified?: string; digest?: string; checked?: string; updated?: boolean };
type Recommended = { name: string; tier: string; size: number; ram: number; fits: boolean };
type ModelsInfo = { reachable: boolean; models: LocalModel[]; ram: number; free: number; app: boolean; docker: boolean; recommended: Recommended[]; current: string };

const tierLabel = (t: string) => ({ fast: tr("Small and fast"), balanced: tr("Balanced"), better: tr("Better answers") } as Record<string, string>)[t] ?? t;
const tierHint = (t: string) => ({
  fast: tr("Answers quickly, even on a small NAS or a Raspberry Pi; best for simple questions."),
  balanced: tr("A good mix of speed and quality on a NAS with 8 GB of memory."),
  better: tr("Better answers, slower; needs a NAS with 16 GB of memory."),
} as Record<string, string>)[t] ?? "";
/** Same Ollama model (":latest" is the default tag). */
export const sameModel = (a: string, b: string) => {
  const n = (s: string) => (s.slice(s.lastIndexOf("/") + 1).includes(":") ? s : s + ":latest").toLowerCase();
  return n(a) === n(b);
};
const same = sameModel;

/** Models served on the NAS by the Ollama app: recommended ones, download,
 * update, import, remove, use. */
export function LocalModels({ current, onUse, onRemoved }: { current?: string; onUse: (name: string) => void; onRemoved?: (name: string, switched: string) => void }) {
  const { confirm, toast } = useUI();
  const qc = useQueryClient();
  const models = useQuery({ queryKey: ["assistant-models"], queryFn: () => api.get<ModelsInfo>("/api/assistant/models") });
  const [pullName, setPullName] = useState("");
  const [importPath, setImportPath] = useState("");
  const pull = useAction((name: string) => api.post("/api/assistant/models/pull", { name }), { onDone: () => setPullName("") });
  const update = useAction((name: string) => api.post("/api/assistant/models/update", { name }));
  const imp = useAction(() => api.post("/api/assistant/models/import", { path: importPath }), { onDone: () => setImportPath("") });
  const del = useAction((name: string) => api.post<{ freed: number; switched: string }>("/api/assistant/models/delete", { name }));
  const installApp = useAction(() => api.post("/api/apps/ollama/install", {}));
  const d = models.data;
  const remove = async (m: LocalModel) => {
    const used = !!current && same(current, m.name);
    const others = (d?.models ?? []).filter((x) => !same(x.name, m.name));
    const text = used
      ? (others.length ? tr("The assistant uses this model: it will use {0} instead. {1} will be freed.", others[0].name, bytes(m.size)) : tr("The assistant uses this model: it will have no local model left until you download another. {0} will be freed.", bytes(m.size)))
      : tr("The model is removed from the NAS ({0} freed). It can be downloaded again.", bytes(m.size));
    if (!(await confirm({ title: tr("Remove {0}?", m.name), text, danger: true, confirm: tr("Remove") }))) return;
    const r = await del.mutateAsync(m.name);
    toast(tr("{0} removed: {1} freed", m.name, bytes(r.freed)));
    if (r.switched !== "-") {
      onRemoved?.(m.name, r.switched);
      qc.invalidateQueries({ queryKey: ["assistant-providers"] });
    }
  };
  const installed = (name: string) => (d?.models ?? []).some((m) => same(m.name, name));
  return (
    <div className="mt-4 rounded-xl border border-line p-4">
      <div className="mb-2 flex items-center justify-between">
        <div className="flex items-center gap-2 font-medium text-[13px]"><Bot size={15} />{tr("Local models")}</div>
        <Button size="sm" variant="ghost" icon={<RefreshCw size={14} />} onClick={() => models.refetch()} title={tr("Refresh")} />
      </div>
      <p className="mb-3 text-[12.5px] text-muted">{tr("Models that run on the NAS itself, with the Ollama app: nothing leaves your network.")}</p>
      {d && !d.reachable ? (
        d.app ? (
          <Notice>{tr("The Ollama app is installed but does not answer yet: it may still be starting. Refresh in a minute.")}</Notice>
        ) : (
          <div className="space-y-2">
            <p className="text-[12.5px]">{tr("The Ollama app is not installed: it is what runs the models on the NAS.")}</p>
            {d.docker
              ? <Button variant="primary" icon={<Download size={14} />} loading={installApp.isPending} onClick={() => installApp.mutate()}>{tr("Install the Ollama app")}</Button>
              : <Notice tone="warn">{tr("Apps need Docker: install it first in Settings → Components.")}</Notice>}
            <ErrorBox error={installApp.error} />
          </div>
        )
      ) : d ? (
        <>
          <div className="mb-3 flex flex-wrap gap-4 text-[12px] text-muted">
            {d.ram > 0 && <span className="flex items-center gap-1"><MemoryStick size={13} />{tr("Memory of this NAS: {0}", bytes(d.ram))}</span>}
            {d.free >= 0 && <span className="flex items-center gap-1"><HardDrive size={13} />{tr("Free space for models: {0}", bytes(d.free))}</span>}
          </div>
          <div className="space-y-1.5">
            {d.models.map((m) => (
              <div key={m.name} className="flex flex-wrap items-center gap-2 rounded-lg bg-panel-2 px-3 py-2 text-[13px]">
                <span className="mono break-all">{m.name}</span>
                <span className="text-[12px] text-muted">{[m.family, m.parameterSize, bytes(m.size), m.modified ? tr("updated {0}", ago(m.modified)) : ""].filter(Boolean).join(" · ")}</span>
                {m.checked && <Badge tone={m.updated ? "accent" : "neutral"}>{m.updated ? tr("Updated {0}", ago(m.checked)) : tr("Already up to date")}</Badge>}
                <div className="flex-1" />
                {current && same(current, m.name) ? <Badge tone="ok" dot>{tr("Used by the assistant")}</Badge> : <Button size="sm" variant="ghost" onClick={() => onUse(m.name)}>{tr("Use")}</Button>}
                <Button size="sm" variant="ghost" icon={<RefreshCw size={13} />} loading={update.isPending && update.variables === m.name} onClick={() => update.mutate(m.name)}>{tr("Update")}</Button>
                <IconButton title={tr("Remove")} onClick={() => void remove(m)}><Trash2 size={15} /></IconButton>
              </div>
            ))}
            {d.models.length === 0 && <p className="text-[12.5px] text-muted">{tr("No model yet: download a recommended one below.")}</p>}
          </div>
          <div className="mt-4 text-[12.5px] font-medium">{tr("Recommended models")}</div>
          <div className="mt-2 grid gap-2 sm:grid-cols-2">
            {d.recommended.map((r) => (
              <div key={r.name} className="rounded-lg border border-line px-3 py-2 text-[12.5px]">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{tierLabel(r.tier)}</span>
                  <span className="mono text-muted">{r.name}</span>
                  <div className="flex-1" />
                  {installed(r.name) ? <Badge tone="ok">{tr("Installed")}</Badge>
                    : !r.fits ? <Badge tone="warn">{tr("Too big for this NAS")}</Badge>
                    : <Button size="sm" icon={<Download size={13} />} loading={pull.isPending && pull.variables === r.name} disabled={d.free >= 0 && d.free < r.size} onClick={() => pull.mutate(r.name)}>{tr("Download")}</Button>}
                </div>
                <div className="mt-1 text-muted">{tierHint(r.tier)}</div>
                <div className="mt-1 text-[12px] text-muted">{tr("Download: {0} · Memory needed: {1}", bytes(r.size), bytes(r.ram))}</div>
                {!installed(r.name) && r.fits && d.free >= 0 && d.free < r.size && <div className="mt-1 text-[12px] text-warn">{tr("Not enough free space")}</div>}
              </div>
            ))}
          </div>
          <details className="mt-4">
            <summary className="cursor-pointer text-[12.5px] text-muted">{tr("Another model or a .gguf file")}</summary>
            <div className="mt-3 grid gap-3 sm:grid-cols-2">
              <div className="flex items-end gap-2">
                <Field label={tr("Download a model")} hint={tr("Its name in the Ollama library, e.g. mistral:7b")} className="flex-1">
                  <Input value={pullName} onChange={(e) => setPullName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && pullName && pull.mutate(pullName)} />
                </Field>
                <Button icon={<Download size={14} />} loading={pull.isPending && pull.variables === pullName} disabled={!pullName} onClick={() => pull.mutate(pullName)}>{tr("Download")}</Button>
              </div>
              <div className="flex items-end gap-2">
                <Field label={tr("Import a .gguf file")} hint={tr("Path of a GGUF file in a volume")} className="flex-1">
                  <Input className="mono" value={importPath} onChange={(e) => setImportPath(e.target.value)} onKeyDown={(e) => e.key === "Enter" && importPath && imp.mutate()} />
                </Field>
                <Button loading={imp.isPending} disabled={!importPath} onClick={() => imp.mutate()}>{tr("Import")}</Button>
              </div>
            </div>
          </details>
        </>
      ) : null}
      <ErrorBox error={models.error ?? pull.error ?? update.error ?? imp.error ?? del.error} />
    </div>
  );
}
