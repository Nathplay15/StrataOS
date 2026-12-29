import { useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { CheckCircle2, CircleStop, ListChecks, Loader2, XCircle } from "lucide-react";
import { api } from "../lib/api";
import { useJobs } from "../lib/jobs";
import type { Job } from "../lib/types";
import { StopJobButton } from "./StopJob";
import { useDismiss } from "../lib/a11y";
import { ago, cx } from "../lib/format";
import { Modal, Progress } from "./ui";
import { tr, srv, jobLog } from "../lib/i18n";
import { TASK_TABS, firstTab, tabOfJob, type TaskTab } from "../lib/jobTabs";
import { clearFinishedUploads, useUploads } from "../lib/uploads";

// The Task Center: the tasks button of the top bar (classic, desktop and
// phone) and its sheet, in three tabs: the uploads of this browser, the file
// tasks of the NAS (copy, compress, extract…) and the other tasks (backups,
// updates, apps…). A task opens its log; a running one can be stopped.

function JobIcon({ status }: { status: string }) {
  if (status === "running") return <Loader2 size={16} className="mt-0.5 shrink-0 animate-spin text-accent" />;
  if (status === "success") return <CheckCircle2 size={16} className="mt-0.5 shrink-0 text-ok" />;
  if (status === "cancelled") return <CircleStop size={16} className="mt-0.5 shrink-0 text-warn" />;
  return <XCircle size={16} className="mt-0.5 shrink-0 text-danger" />;
}

/** Our own drawing for an empty tab: a clipboard with ticked lines. */
export function NoTasksPicture({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 120 96" aria-hidden className={className} fill="none" strokeLinecap="round" strokeLinejoin="round">
      <ellipse cx="60" cy="88" rx="38" ry="5" className="fill-current opacity-10" />
      <rect x="32" y="12" width="56" height="70" rx="8" className="fill-current opacity-[0.07]" stroke="currentColor" strokeOpacity=".35" strokeWidth="2" />
      <rect x="48" y="6" width="24" height="12" rx="4" className="fill-[var(--panel,#fff)]" stroke="currentColor" strokeOpacity=".45" strokeWidth="2" />
      <path d="M42 34l4 4 7-8M42 52l4 4 7-8M42 70l4 4 7-8" stroke="var(--accent,#3b82f6)" strokeWidth="2.5" />
      <path d="M60 35h18M60 53h14M60 71h16" stroke="currentColor" strokeOpacity=".35" strokeWidth="3" />
      <circle cx="96" cy="22" r="3" className="fill-current opacity-20" />
      <circle cx="22" cy="40" r="2" className="fill-current opacity-20" />
    </svg>
  );
}

const TAB_LABELS: Record<TaskTab, string> = {
  uploads: tr("Uploads"),
  files: tr("Files"),
  other: tr("Other"),
};

const EMPTY: Record<TaskTab, string> = {
  uploads: tr("No uploads from this browser."),
  files: tr("No file tasks (copies, archives, extractions…)."),
  other: tr("No other tasks (backups, updates, apps…)."),
};

export function JobsMenu() {
  const { jobs } = useJobs();
  const ups = useUploads();
  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState<TaskTab>("other");
  const [detail, setDetail] = useState<string | null>(null);
  const running = jobs.filter((j) => j.status === "running");
  const upRunning = ups.filter((u) => u.status === "running");
  const busy = running.length + upRunning.length;
  const ref = useRef<HTMLDivElement>(null);
  useDismiss(ref, open && !detail, () => setOpen(false));
  const { data: job } = useQuery({
    queryKey: ["job", detail],
    queryFn: () => api.get<Job>(`/api/jobs/${detail}`),
    enabled: !!detail,
    refetchInterval: (q) => (q.state.data?.status === "running" ? 1500 : false),
  });
  const byTab = (t: TaskTab) => jobs.filter((j) => tabOfJob(j.type) === t);
  const counts = {
    uploads: { running: upRunning.length, total: ups.length + byTab("uploads").length },
    files: { running: byTab("files").filter((j) => j.status === "running").length, total: byTab("files").length },
    other: { running: byTab("other").filter((j) => j.status === "running").length, total: byTab("other").length },
  };
  const toggle = () => {
    if (!open) setTab(firstTab(counts));
    setOpen(!open);
  };
  const list = byTab(tab);
  const empty = list.length === 0 && (tab !== "uploads" || ups.length === 0);
  return (
    <div className="relative" ref={ref}>
      <button onClick={toggle} aria-expanded={open} aria-label={busy ? tr("Tasks ({0} running)", busy) : tr("Tasks")} title={tr("Tasks")} className="relative flex h-9 items-center gap-2 rounded-lg px-2.5 text-muted hover:bg-panel-2 hover:text-fg">
        {busy > 0 ? <Loader2 size={17} className="animate-spin text-accent" /> : <ListChecks size={17} />}
        <span className="hidden text-[13px] sm:inline">{tr("Tasks")}</span>
        {busy > 0 && <span className="rounded-full bg-accent px-1.5 text-[11px] font-semibold text-white">{busy}</span>}
      </button>
      {open && (
        <div role="dialog" aria-label={tr("Task Center")} data-task-center className="card absolute right-0 top-11 z-40 flex w-[440px] max-w-[calc(100vw-1rem)] flex-col p-2 text-fg max-sm:fixed max-sm:inset-x-2 max-sm:top-14 max-sm:w-auto">
          <div className="flex items-center px-2 pb-2 pt-1">
            <span className="flex-1 text-[13.5px] font-semibold">{tr("Task Center")}</span>
            {tab === "uploads" && ups.some((u) => u.status !== "running") && (
              <button type="button" onClick={clearFinishedUploads} className="rounded-md px-2 py-1 text-[12px] text-muted hover:bg-panel-2 hover:text-fg">{tr("Clear finished")}</button>
            )}
          </div>
          <div role="tablist" aria-label={tr("Kinds of tasks")} className="mx-1 mb-1 grid grid-cols-3 gap-1 rounded-lg bg-panel-2 p-1">
            {TASK_TABS.map((t) => (
              <button key={t} type="button" role="tab" id={`task-tab-${t}`} aria-selected={tab === t} aria-controls="task-panel" data-task-tab={t} onClick={() => setTab(t)}
                className={cx("flex items-center justify-center gap-1.5 rounded-md px-2 py-1.5 text-[12.5px] transition", tab === t ? "bg-panel font-medium text-fg shadow-sm" : "text-muted hover:text-fg")}>
                {TAB_LABELS[t]}
                {counts[t].running > 0 && <span className="rounded-full bg-accent px-1.5 text-[10.5px] font-semibold leading-4 text-white">{counts[t].running}</span>}
              </button>
            ))}
          </div>
          <div id="task-panel" role="tabpanel" aria-labelledby={`task-tab-${tab}`} className="max-h-[min(420px,calc(100vh-200px))] min-h-[180px] overflow-y-auto">
            {empty && (
              <div className="flex flex-col items-center px-4 py-6 text-center text-muted" data-tasks-empty>
                <NoTasksPicture className="mb-2 h-24 w-28 text-fg" />
                <div className="text-[13px] font-medium text-fg">{tr("No tasks")}</div>
                <div className="mt-0.5 text-[12px]">{EMPTY[tab]}</div>
              </div>
            )}
            {tab === "uploads" && ups.map((u) => (
              <div key={"u" + u.id} className="flex items-start gap-2.5 rounded-lg px-2 py-2" data-upload={u.name}>
                <JobIcon status={u.status} />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-[13px]">{u.name}</div>
                  <div className="text-[11.5px] text-muted">{u.status === "running" ? `${u.progress.toFixed(0)} %` : ago(u.started)}{u.error ? ` · ${srv(u.error)}` : ""}</div>
                  {u.status === "running" && <Progress className="mt-1.5" value={u.progress} />}
                </div>
              </div>
            ))}
            {list.slice(0, 30).map((j) => (
              <div key={j.id} className="flex w-full items-start gap-1 rounded-lg hover:bg-panel-2">
                <button onClick={() => setDetail(j.id)} className="flex min-w-0 flex-1 items-start gap-2.5 px-2 py-2 text-left">
                  <JobIcon status={j.status} />
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-[13px]">{srv(j.title)}</div>
                    <div className="text-[11.5px] text-muted">{ago(j.started)}{j.status === "cancelled" ? ` · ${tr("stopped by {0}", j.cancelledBy ?? "")}` : j.error ? ` · ${srv(j.error)}` : ""}</div>
                    {j.status === "running" && <Progress className="mt-1.5" value={j.progress} indeterminate={j.progress < 0} />}
                  </div>
                </button>
                {j.status === "running" && <StopJobButton job={j} className="mt-1.5 mr-1 shrink-0" />}
              </div>
            ))}
          </div>
        </div>
      )}
      <Modal open={!!detail} onClose={() => setDetail(null)} title={job ? srv(job.title) : tr("Task")} wide>
        {job && (
          <div className="space-y-3">
            {job.status === "running" && (
              <div className="flex items-center gap-3">
                <Progress className="flex-1" value={job.progress} indeterminate={job.progress < 0} />
                <StopJobButton job={job} variant="secondary" />
              </div>
            )}
            {job.status === "running" && job.cancellable === false && job.cancelReason && <div className="text-muted text-[12.5px]">{srv(job.cancelReason)}</div>}
            {job.status === "cancelled" && <div className="text-warn text-[13px]">{tr("Stopped by {0}", job.cancelledBy ?? "")}</div>}
            {job.error && <div className="text-danger text-[13px]">{srv(job.error)}</div>}
            <pre className="mono max-h-[50vh] overflow-auto whitespace-pre-wrap rounded-xl bg-[#0b0f1c] p-4 text-[#cbd3e6]">{jobLog(job.log, job.logKeys) || tr("(no output)")}</pre>
          </div>
        )}
      </Modal>
    </div>
  );
}
