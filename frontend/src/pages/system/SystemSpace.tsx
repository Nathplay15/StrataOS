import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Eraser, HardDrive } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { useJobs } from "../../lib/jobs";
import { bytes, dateTime } from "../../lib/format";
import { Badge, Button, Card, ErrorBox, Modal, Notice, Progress, Spinner, Switch } from "../../components/ui";
import { tr, trn } from "../../lib/i18n";

// System space (System → Updates, Storage → Disks): what takes room on the
// system disk, and the cleanup of what updates leave behind (old kernels,
// downloaded packages, logs). The server checks the list of packages again
// before removing anything (api/h_space.go, internal/oscleanup).

type SpaceMount = { path: string; size: number; free: number; separate: boolean };
type SpacePkg = { name: string; version?: string; size: number };
type SpaceRun = { at: string; reason: string; freed: number; removed?: string[]; kept?: string[]; refused?: string[]; failed?: string };
type SpacePlan = {
  mounts: SpaceMount[]; kernels: SpacePkg[]; packages: SpacePkg[]; kept: string[]; refused: string[];
  cache: number; logs: number; logsTotal: number; journalCap: number; docker: number; total: number;
  low: boolean; cleanupAfterUpdates: boolean; last?: SpaceRun;
};

const jobTitle = "Freeing up space on the system disk";

const sum = (ps: SpacePkg[]) => ps.reduce((n, p) => n + p.size, 0);

function Row({ label, hint, size, muted }: { label: string; hint?: string; size: number; muted?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-3 py-1.5">
      <div className="min-w-0"><div className={muted ? "text-muted" : ""}>{label}</div>{hint && <div className="text-muted text-[12px]">{hint}</div>}</div>
      <div className="mono shrink-0 text-[13px]">{size > 0 ? bytes(size) : "—"}</div>
    </div>
  );
}

function PackageList({ title, pkgs }: { title: string; pkgs: SpacePkg[] }) {
  if (!pkgs.length) return null;
  return (
    <div>
      <div className="mb-1 text-muted text-[12px]">{title}</div>
      <ul className="max-h-48 overflow-y-auto rounded-xl border border-line px-3 py-1.5 text-[12.5px]">
        {pkgs.map((p) => <li key={p.name} className="flex justify-between gap-3 py-0.5"><span className="mono truncate">{p.name}</span><span className="mono shrink-0 text-muted">{bytes(p.size)}</span></li>)}
      </ul>
    </div>
  );
}

/** What stays although apt sees it as unused, and why. */
function KeptNotice({ plan }: { plan: SpacePlan }) {
  if (plan.refused.length) return <Notice tone="warn">{tr("No package is removed: the safety check refused the list.")}<div className="mt-1 mono text-[12px]">{plan.refused.join(" · ")}</div></Notice>;
  if (!plan.kept.length) return null;
  return <Notice>{trn(plan.kept.length, "{0} unused package stays: StrataOS needs it or you installed it yourself.", "{0} unused packages stay: StrataOS needs them or you installed them yourself.")}<div className="mt-1 mono text-[12px]">{plan.kept.join(" · ")}</div></Notice>;
}

function CleanModal({ plan, onClose }: { plan: SpacePlan; onClose: () => void }) {
  const removable = !plan.refused.length;
  const names = removable ? [...plan.kernels, ...plan.packages].map((p) => p.name) : [];
  const clean = useAction(() => api.post("/api/system/space/clean", { packages: names }), { onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Free up space on the system disk")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" icon={<Eraser size={14} />} loading={clean.isPending} onClick={() => clean.mutate()}>{tr("Free up about {0}", bytes(plan.total))}</Button>
    </>}>
      <div className="space-y-3 text-[13px]">
        <p className="text-muted">{tr("What is listed here is removed. Your files, apps and settings are not touched; the kernel the NAS runs and one spare always stay.")}</p>
        {removable && <PackageList title={trn(plan.kernels.length, "{0} old kernel package", "{0} old kernel packages")} pkgs={plan.kernels} />}
        {removable && <PackageList title={trn(plan.packages.length, "{0} package no longer needed", "{0} packages no longer needed")} pkgs={plan.packages} />}
        <KeptNotice plan={plan} />
        <div className="divide-y divide-line rounded-xl border border-line px-3">
          <Row label={tr("Downloaded update files")} size={plan.cache} />
          <Row label={tr("Old logs")} hint={tr("The system log is kept under {0}.", bytes(plan.journalCap))} size={plan.logs} />
          {plan.docker >= 0 && <Row label={tr("Docker images no app uses")} size={plan.docker} />}
        </div>
        <div className="flex justify-between font-semibold"><span>{tr("Total")}</span><span className="mono">{bytes(plan.total)}</span></div>
      </div>
    </Modal>
  );
}

/** The System space card: free space of the system file systems, what can be freed, the cleanup setting. */
export function SystemSpaceCard({ className }: { className?: string }) {
  const { data, error, isLoading } = useQuery({ queryKey: ["system-space"], queryFn: () => api.get<SpacePlan>("/api/system/space") });
  const { jobs } = useJobs();
  const [open, setOpen] = useState(false);
  const save = useAction((on: boolean) => api.put("/api/system/space", { cleanupAfterUpdates: on }).then(() => on), {
    success: (on: boolean) => (on ? tr("The system disk will be cleaned up after updates") : tr("The system disk will no longer be cleaned up after updates")),
  });
  const running = jobs.find((j) => j.status === "running" && j.title === jobTitle);
  const title = <span className="flex items-center gap-2"><HardDrive size={16} className="text-accent" />{tr("System space")}{data?.low && <Badge tone="warn" dot>{tr("Nearly full")}</Badge>}</span>;
  if (error) return <Card className={className} title={title}><ErrorBox error={error} /></Card>;
  if (isLoading || !data) return <Card className={className} title={title}><Spinner /></Card>;
  const kernels = sum(data.kernels), pkgs = sum(data.packages);
  const pathLabel = (p: string) => p === "/" ? tr("System (/)") : p;
  // /var and /boot on their own file system get their bar; else they are part of /.
  const own = data.mounts.filter((m) => m.path === "/" || m.separate);
  const shared = data.mounts.filter((m) => m.path !== "/" && !m.separate).map((m) => m.path);
  return (
    <Card id="system-space" className={className} title={title}
      actions={<Button size="sm" variant={data.low ? "primary" : "secondary"} icon={<Eraser size={14} />} disabled={!!running || data.total <= 0} onClick={() => setOpen(true)}>{tr("Free up space")}</Button>}>
      <div className="grid gap-4 text-[13px] sm:grid-cols-3">
        {own.map((m) => (
          <div key={m.path}>
            <div className="flex justify-between gap-2"><span className="mono">{pathLabel(m.path)}</span><span className="text-muted">{tr("{0} free", bytes(Math.max(0, m.free)))}</span></div>
            {m.size > 0 && <Progress className="mt-1.5" value={100 - (100 * Math.max(0, m.free)) / m.size} />}
          </div>
        ))}
      </div>
      {shared.length > 0 && <div className="mt-2 text-muted text-[12.5px]"><span className="mono">{shared.join(" · ")}</span> — {tr("Part of /")}</div>}
      {running && <div className="mt-4"><div className="mb-1 text-muted text-[12.5px]">{tr("Freeing up space…")}</div><Progress value={running.progress} /></div>}
      <div className="mt-4 divide-y divide-line text-[13px]">
        <Row label={tr("Old kernels")} hint={data.kernels.length ? trn(data.kernels.length, "{0} package", "{0} packages") : undefined} size={kernels} muted={!kernels} />
        <Row label={tr("Packages no longer needed")} hint={data.packages.length ? trn(data.packages.length, "{0} package", "{0} packages") : undefined} size={pkgs} muted={!pkgs} />
        <Row label={tr("Downloaded update files")} size={data.cache} muted={!data.cache} />
        <Row label={tr("Logs")} hint={tr("{0} in all, {1} can go", bytes(data.logsTotal), bytes(data.logs))} size={data.logs} muted={!data.logs} />
        {data.docker >= 0 && <Row label={tr("Docker images no app uses")} size={data.docker} muted={!data.docker} />}
      </div>
      <div className="mt-3"><KeptNotice plan={data} /></div>
      <div className="mt-4 border-t border-line pt-4">
        <Switch checked={data.cleanupAfterUpdates} disabled={save.isPending} onChange={(v) => save.mutate(v)} label={tr("Clean up after updates")}
          hint={tr("After each update, and when the system disk is nearly full: removes the downloaded update files, old kernels and old logs. The running kernel and one spare always stay.")} />
      </div>
      {data.last && <div className="mt-3 text-muted text-[12.5px]">{tr("Last cleanup: {0} · {1} freed", dateTime(data.last.at), bytes(data.last.freed))}</div>}
      {open && <CleanModal plan={data} onClose={() => setOpen(false)} />}
    </Card>
  );
}
