import { useState } from "react";
import { ScrollText } from "lucide-react";
import { dateTime } from "../../lib/format";
import { Card, Empty, ErrorBox, PageHeader, Select, Spinner, Switch, TechnicalDetails } from "../../components/ui";
import { tr, trn, srv } from "../../lib/i18n";
import { RunIcon } from "../../components/StopJob";
import { runSummary, useBackups } from "./shared";

// Backup › Log: every run of every backup and sync task, newest first.

const MAX = 300;

export default function Log() {
  const { data, isLoading, error } = useBackups();
  const [task, setTask] = useState("");
  const [failed, setFailed] = useState(false);
  const runs = (data ?? [])
    .filter((b) => !task || b.id === task)
    .flatMap((b) => b.history.map((h) => ({ ...h, task: b })))
    .filter((r) => !failed || r.status === "failed")
    .sort((a, b) => b.started.localeCompare(a.started));
  return (
    <div>
      <PageHeader title={tr("Log")} subtitle={tr("Every run of the backup and sync tasks, the latest first")} icon={<ScrollText size={20} />} />
      <ErrorBox error={error} />
      <div className="mb-4 flex flex-wrap items-center gap-4">
        <Select aria-label={tr("Task")} className="!w-64 max-w-full" value={task} onChange={(e) => setTask(e.target.value)}>
          <option value="">{tr("All tasks")}</option>
          {data?.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}
        </Select>
        <Switch checked={failed} onChange={setFailed} label={tr("Failures only")} />
      </div>
      {isLoading ? <Spinner /> : !runs.length ? (
        <Card><Empty icon={<ScrollText />} title={tr("Nothing in the log")} text={failed ? tr("No failed run.") : tr("The runs of the backups show here once they have run.")} /></Card>
      ) : (
        <Card pad={false}>
          <ul className="divide-y divide-line" data-backup-log>
            {runs.slice(0, MAX).map((r, i) => (
              <li key={`${r.task.id}-${r.started}-${i}`} className="flex items-start gap-3 px-4 py-2.5 text-[12.5px]">
                <RunIcon status={r.status} size={16} />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-baseline gap-x-2">
                    <span className="font-medium">{r.task.name}</span>
                    <span className="text-muted text-[11.5px]">{dateTime(r.started)} · {Math.max(1, Math.round(r.duration))} s{r.manual ? tr(" · manual") : ""}</span>
                  </div>
                  <div className="break-words">{(r.status === "success" && runSummary(r)) || srv(r.message)}</div>
                  {r.detail && <TechnicalDetails text={r.detail} />}
                </div>
              </li>
            ))}
          </ul>
          {runs.length > MAX && <div className="border-t border-line px-4 py-2 text-muted text-[12px]">{trn(runs.length - MAX, "{0} older run not shown", "{0} older runs not shown")}</div>}
        </Card>
      )}
    </div>
  );
}
