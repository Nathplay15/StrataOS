import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeftRight, ChevronRight, CloudCog, CloudUpload, DatabaseBackup, FolderInput, History, MonitorSmartphone, Boxes } from "lucide-react";
import { api } from "../../lib/api";
import { ago } from "../../lib/format";
import { Card, ErrorBox, PageHeader, Stat } from "../../components/ui";
import { AppLink } from "../../components/AppLink";
import { tr, trn } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { ProtectionCard } from "../system/Protection";
import { useComputers } from "../system/Computers";
import { useDatastores } from "../system/Datastores";
import { byTarget, groupState, shareFolders, useBackups } from "./shared";
import { CreateMenu, RestoreMenu, useBackupDialogs } from "./dialogs";
import { StateBadge, targetIcon } from "./Tasks";

// Backup › Overview: is the data safe (the 3-2-1 rule), the state of the
// tasks, syncs and computers, and the places backups go to, each a click
// away from its page. New backup ▾ and Restore… ▾ are here too.

function Tile({ to, children }: { to: string; children: ReactNode }) {
  return <AppLink to={to} className="block rounded-[var(--radius-card)] transition hover:ring-2 hover:ring-accent/30">{children}</AppLink>;
}

export default function Overview() {
  const d = useBackupDialogs();
  const simple = simpleMode(useUILevel());
  const { data, error } = useBackups();
  const computers = useComputers();
  const stores = useDatastores();
  const vaults = useQuery({ queryKey: ["vaults"], queryFn: () => api.get<unknown[]>("/api/vaults") });
  const all = data ?? [];
  const tasks = all.filter((b) => b.kind !== "sync");
  const syncs = all.filter((b) => b.kind === "sync");
  const failed = tasks.filter((b) => b.history[0]?.status === "failed").length;
  const lastOK = all.flatMap((b) => b.history.filter((h) => h.status === "success").map((h) => h.started)).sort().pop();
  const late = computers.data?.computers.filter((c) => c.health === "late" || c.health === "failing").length ?? 0;
  const targets = byTarget(all, stores.data, d.sources.data);
  const repos = (stores.data?.length ?? 0) + (vaults.data?.length ?? 0);
  return (
    <div>
      <PageHeader title={tr("Backup")} subtitle={simple ? tr("Copies of your folders on a USB disk, another NAS or the cloud") : tr("Copies, versioned backups, replication and sync, to or from a disk, another NAS or the cloud")} icon={<DatabaseBackup size={20} />}
        actions={<><RestoreMenu d={d} /><CreateMenu d={d} /></>} />
      <ErrorBox error={error} />
      <ProtectionCard sources={d.sources.data ? shareFolders(d.sources.data).map((f) => f.path) : []} onPreset={(b) => d.create(undefined, b)} />
      <div className="mb-6 grid gap-3 sm:grid-cols-2 xl:grid-cols-4" data-backup-stats>
        <Tile to="/backup/tasks"><Stat icon={<DatabaseBackup size={20} />} tone={failed ? "danger" : "accent"} label={tr("Backups")} value={tasks.length} sub={failed ? trn(failed, "{0} failed", "{0} failed") : tasks.length ? tr("All went well") : tr("None yet")} /></Tile>
        <Tile to="/backup/sync"><Stat icon={<ArrowLeftRight size={20} />} label={tr("Folder sync")} value={syncs.length} sub={tr("Between NAS")} /></Tile>
        <Tile to="/backup/computers"><Stat icon={<MonitorSmartphone size={20} />} tone={late ? "warn" : "accent"} label={tr("Computers")} value={computers.data?.computers.length ?? "…"} sub={late ? trn(late, "{0} needs attention", "{0} need attention") : "\u00a0"} /></Tile>
        <Tile to="/backup/log"><Stat icon={<History size={20} />} tone={lastOK ? "ok" : "warn"} label={tr("Last backup")} value={lastOK ? ago(lastOK) : tr("Never")} sub={"\u00a0"} /></Tile>
      </div>
      <Card pad={false} title={tr("Where the backups go")}>
        {!targets.length ? (
          <div className="p-5 text-[13px] text-muted">{tr("RAID protects against a disk failure, not against deletion, ransomware or fire. Keep at least one copy elsewhere: USB disk, another NAS or the cloud.")}</div>
        ) : (
          <ul className="divide-y divide-line" data-backup-targets>
            {targets.map((g) => (
              <li key={g.target.key}>
                <AppLink to={g.tasks.every((b) => b.kind === "sync") ? "/backup/sync" : "/backup/tasks"} className="flex items-center gap-3 px-5 py-3 transition hover:bg-panel-2">
                  <span className="text-accent">{targetIcon[g.target.kind]}</span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-[13px] font-medium">{g.target.label}</span>
                    <span className="block truncate text-[12px] text-muted">{g.tasks.map((b) => b.name).join(", ")}</span>
                  </span>
                  <StateBadge state={groupState(g.tasks)} />
                  <ChevronRight size={16} className="shrink-0 text-muted" />
                </AppLink>
              </li>
            ))}
          </ul>
        )}
      </Card>
      <div className="mt-6 flex flex-wrap gap-x-5 gap-y-2 text-[13px]">
        <AppLink to="/migration" className="flex items-center gap-1.5 text-accent"><FolderInput size={15} />{tr("Import from another NAS")}</AppLink>
        {(!simple || repos > 0) && <AppLink to="/backup/repositories" className="flex items-center gap-1.5 text-accent"><Boxes size={15} />{tr("Backup repositories")}</AppLink>}
        {!simple && <AppLink to="/cloudmounts" className="flex items-center gap-1.5 text-accent"><CloudCog size={15} />{tr("Cloud folders")}</AppLink>}
        {!simple && <AppLink to="/tiering" className="flex items-center gap-1.5 text-accent"><CloudUpload size={15} />{tr("Cloud tiering")}</AppLink>}
      </div>
      {d.element}
    </div>
  );
}
