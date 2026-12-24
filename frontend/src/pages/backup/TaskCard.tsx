import { useState } from "react";
import { Edit3, History, Play, RefreshCw, RotateCcw, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { BackupTask } from "../../lib/types";
import { cx, dateTime } from "../../lib/format";
import { Badge, Button, Card, IconButton, Switch, TechnicalDetails, useUI } from "../../components/ui";
import { describeCron } from "../system/Schedules";
import { tr } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { certChanged } from "../../components/TLSTrust";
import { RestoreTestBadge } from "../system/Protection";
import { RunIcon, runTone, StopJobButton } from "../../components/StopJob";
import { useDatastores } from "../system/Datastores";
import { cardOf, destLabel, HistoryModal, kinds, plainDest, runText, srcLabel, type Sources } from "./shared";
import type { BackupDialogs } from "./dialogs";

/** A backup task: what, where, when, the last run, and its actions. */
export function TaskCard({ b, sources, d }: { b: BackupTask; sources?: Sources; d: BackupDialogs }) {
  const { confirm } = useUI();
  const simple = simpleMode(useUILevel());
  const stores = useDatastores();
  const [hist, setHist] = useState(false);
  const run = useAction((id: string) => api.post(`/api/backups/${id}/run`));
  const resync = useAction((id: string) => api.post(`/api/backups/${id}/resync`));
  const toggle = useAction((t: BackupTask) => api.put(`/api/backups/${t.id}`, { ...t, enabled: !t.enabled }));
  const del = useAction((id: string) => api.del(`/api/backups/${id}`), { success: tr("Backup deleted (backed-up data is kept)") });
  const last = b.history[0];
  return (
    <Card pad={false} className={b.enabled ? "" : "opacity-70"} data-backup-task={b.id}>
      <div className="p-5">
        <div className="flex items-start gap-3">
          <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent">{kinds[cardOf(b)].icon}</div>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2 font-semibold">{b.name}{b.running && <Badge tone="accent" dot>{tr("In progress")}</Badge>}</div>
            <div className="text-muted text-[12px]">{kinds[cardOf(b)].label}{b.kind === "zfs" && b.sourceType ? ` · ${tr("pull")}` : ""}</div>
          </div>
          <Switch aria-label={tr("Enabled")} checked={b.enabled} onChange={() => toggle.mutate(b)} />
        </div>
        <div className="mt-3 space-y-1 text-[12.5px]">
          <div className="truncate"><span className="text-muted">{tr("From")}{" "}</span><span title={b.sources.join(", ")}>{srcLabel(b, sources)}</span></div>
          <div className="truncate"><span className="text-muted">{b.kind === "sync" ? tr("With") : tr("To")}{" "}</span>{simple ? <span title={destLabel(b, stores.data)}>{plainDest(b, stores.data, sources)}</span> : <span className="mono">{destLabel(b, stores.data)}</span>}</div>
          <div className="text-muted">{b.cron ? describeCron(b.cron) : tr("On demand")}{b.enabled && b.nextRun ? tr(" · next {0}", dateTime(b.nextRun)) : ""}</div>
        </div>
        {last && (<>
          <button onClick={() => setHist(true)} className={cx("mt-3 flex w-full items-start gap-2 rounded-lg px-3 py-2 text-left text-[12.5px]", runTone(last.status))}>
            <RunIcon status={last.status} />
            <span className="min-w-0 break-words">{runText(last)}</span>
          </button>
          {last.detail && <TechnicalDetails text={last.detail} />}
        </>)}
        <RestoreTestBadge t={b.restoreTest} />
      </div>
      <div className="flex flex-wrap justify-end gap-1 border-t border-line bg-panel-2/50 px-3 py-2">
        {b.running && b.jobId ? <StopJobButton id={b.jobId} /> : <Button size="sm" variant="ghost" icon={<Play size={14} />} disabled={b.running} onClick={() => run.mutate(b.id)}>{tr("Run")}</Button>}
        {(b.kind === "restic" || (b.kind === "rsync" && !b.sourceType && b.destType === "local")) && <Button size="sm" variant="ghost" icon={<RotateCcw size={14} />} onClick={() => d.restore(`backup:${b.id}`)}>{tr("Restore")}</Button>}
        {b.kind === "sync" && b.synced && <Button size="sm" variant="ghost" icon={<RefreshCw size={14} />} disabled={b.running} onClick={async () => { if (await confirm({ title: tr("Resynchronise \"{0}\"?", b.name), text: tr("Both folders are merged again, as on the first run: nothing is deleted, and files deleted on one side since the last run come back.") })) resync.mutate(b.id); }}>{tr("Resync")}</Button>}
        <IconButton title={tr("History")} onClick={() => setHist(true)}><History size={15} /></IconButton>
        {!b.running && last?.status === "failed" && certChanged(last.message) && (b.destType === "s3" || b.destType === "rest") && <Button size="sm" variant="ghost" disabled={!d.ready} onClick={() => d.edit(b)}>{tr("Review the certificate")}</Button>}
        <IconButton title={tr("Edit")} disabled={!d.ready} onClick={() => d.edit(b)}><Edit3 size={15} /></IconButton>
        <IconButton title={tr("Delete")} className="hover:!text-danger" onClick={async () => { if (await confirm({ title: tr("Delete \"{0}\"?", b.name), text: tr("The task will no longer run. Data already backed up is not deleted."), danger: true })) del.mutate(b.id); }}><Trash2 size={15} /></IconButton>
      </div>
      {hist && <HistoryModal b={b} onClose={() => setHist(false)} />}
    </Card>
  );
}
