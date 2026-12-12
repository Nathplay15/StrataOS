// The assistant's memory of the signed-in account (roadmap 0.18): the notes
// the assistant saved for them, editable here, and the monthly token usage
// against the quota set by an administrator. Used by AssistantChat, shared
// by the web interface and the desktop app.
import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Brain } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { tr } from "../lib/i18n";
import { Button, Field, Modal, Progress, Spinner, useUI } from "./ui";

type MemoryInfo = { user: string; memory: string; quota: number; usedMonth: number; month: string; maxLen: number };

/** "Memory" button opening the memory and quota of the signed-in account. */
export function AssistantMemoryButton() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="sm" icon={<Brain size={14} />} onClick={() => setOpen(true)}>{tr("Memory")}</Button>
      {open && <AssistantMemoryModal onClose={() => setOpen(false)} />}
    </>
  );
}

function AssistantMemoryModal({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const info = useQuery({ queryKey: ["assistant-memory"], queryFn: () => api.get<MemoryInfo>("/api/assistant/memory") });
  const [text, setText] = useState<string | null>(null);
  const save = useAction(() => api.put("/api/assistant/memory", { memory: text ?? "" }), {
    success: tr("Memory saved"),
    onDone: () => { setText(null); qc.invalidateQueries({ queryKey: ["assistant-memory"] }); },
  });
  const erase = useAction(() => api.del("/api/assistant/memory"), {
    success: tr("Memory erased"),
    onDone: () => { setText(null); qc.invalidateQueries({ queryKey: ["assistant-memory"] }); },
  });
  useEffect(() => { if (text === null && info.data) setText(info.data.memory); }, [info.data, text]);
  if (info.isLoading || !info.data) return <Modal open onClose={onClose} title={tr("Assistant memory")}><Spinner /></Modal>;
  const d = info.data;
  const edited = text !== null && text !== d.memory;
  const quota = d.quota > 0;
  return (
    <Modal
      open
      onClose={onClose}
      title={tr("Assistant memory")}
      wide
      footer={
        <>
          <Button
            variant="danger"
            disabled={!d.memory || save.isPending || erase.isPending}
            onClick={async () => {
              if (await confirm({ title: tr("Erase the memory?"), text: tr("Everything the assistant remembered about this account will be forgotten."), danger: true })) erase.mutate();
            }}
          >
            {tr("Erase")}
          </Button>
          <Button variant="primary" loading={save.isPending} disabled={!edited || erase.isPending} onClick={() => save.mutate()}>
            {tr("Save")}
          </Button>
        </>
      }
    >
      <p className="text-[12.5px] text-muted">
        {tr("What the assistant remembers about this account (preferences, habits): it uses it in its answers instead of asking again. The assistant can add notes itself, always with your confirmation.")}
      </p>
      <Field label={tr("Memory")} className="mt-4" hint={tr("{0} characters max", d.maxLen.toLocaleString())}>
        <textarea
          className="input h-40 w-full text-[13px]"
          maxLength={d.maxLen}
          value={text ?? ""}
          onChange={(e) => setText(e.target.value)}
          placeholder={tr("e.g. prefers dark mode, holidays in August…")}
        />
      </Field>
      <div className="mt-4 border-t border-line pt-3">
        <div className="text-[13px] font-medium">{tr("Token usage this month")}</div>
        {quota ? (
          <>
            <div className="mt-1.5 flex items-baseline justify-between text-[12.5px] text-muted">
              <span>{tr("{0} of {1} tokens used ({2})", d.usedMonth.toLocaleString(), d.quota.toLocaleString(), d.month)}</span>
              <span>{Math.floor((d.usedMonth / d.quota) * 100)}%</span>
            </div>
            <Progress className="mt-1.5" value={Math.min(100, (d.usedMonth / d.quota) * 100)} tone={d.usedMonth >= d.quota ? "danger" : d.usedMonth >= d.quota * 0.8 ? "warn" : "accent"} />
          </>
        ) : (
          <div className="mt-1.5 text-[12.5px] text-muted">{tr("{0} tokens used ({1}) — no quota set", d.usedMonth.toLocaleString(), d.month)}</div>
        )}
        <p className="mt-2 text-[12px] text-muted">{tr("The monthly quota is set by an administrator in Settings, Assistant.")}</p>
      </div>
    </Modal>
  );
}
