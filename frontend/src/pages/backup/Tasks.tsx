import type { ReactNode } from "react";
import { Cloud, DatabaseBackup, HardDrive, Server, Download, Vault as VaultIcon, Boxes } from "lucide-react";
import { Badge, Button, Card, Empty, ErrorBox, PageHeader, Spinner } from "../../components/ui";
import { tr, trn } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { useDatastores } from "../system/Datastores";
import { byTarget, groupState, useBackups, type Target } from "./shared";
import { CreateMenu, RestoreMenu, useBackupDialogs } from "./dialogs";
import { TaskCard } from "./TaskCard";

// Backup › Back up and restore: the backup tasks grouped by where they copy
// to (a USB disk, this NAS, another NAS, a cloud storage, a repository),
// with New backup ▾ and Restore… ▾ on top. Two-way syncs are in Sync.

export const targetIcon: Record<Target["kind"], ReactNode> = {
  usb: <HardDrive size={16} />, local: <DatabaseBackup size={16} />, nas: <Server size={16} />, cloud: <Cloud size={16} />,
  repository: <Boxes size={16} />, vault: <VaultIcon size={16} />, source: <Download size={16} />,
};

export function StateBadge({ state }: { state: ReturnType<typeof groupState> }) {
  if (state === "failed") return <Badge tone="danger">{tr("Failure")}</Badge>;
  if (state === "running") return <Badge tone="accent" dot>{tr("In progress")}</Badge>;
  if (state === "ok") return <Badge tone="ok">{tr("Normal")}</Badge>;
  return <Badge>{tr("Never run")}</Badge>;
}

export default function Tasks() {
  const d = useBackupDialogs();
  const { data, isLoading, error } = useBackups();
  const stores = useDatastores();
  const simple = simpleMode(useUILevel());
  const tasks = (data ?? []).filter((b) => b.kind !== "sync");
  const groups = byTarget(tasks, stores.data, d.sources.data);
  return (
    <div>
      <PageHeader title={tr("Back up and restore")} subtitle={simple ? tr("Copies of your folders on a USB disk, another NAS or the cloud") : tr("Copies, versioned backups, replication and sync, to or from a disk, another NAS or the cloud")} icon={<DatabaseBackup size={20} />}
        actions={<><RestoreMenu d={d} /><CreateMenu d={d} /></>} />
      <ErrorBox error={error || d.sources.error} />
      {isLoading ? <Spinner /> : !tasks.length ? (
        <Card><Empty icon={<DatabaseBackup />} title={tr("No backups")} text={tr("RAID protects against a disk failure, not against deletion, ransomware or fire. Keep at least one copy elsewhere: USB disk, another NAS or the cloud.")} action={<Button variant="primary" disabled={!d.ready} onClick={() => d.create()}>{tr("Create a backup")}</Button>} /></Card>
      ) : (
        <div className="space-y-6">
          {groups.map((g) => (
            <section key={g.target.key} data-backup-target={g.target.kind}>
              <h2 className="mb-2.5 flex flex-wrap items-center gap-2 text-[13.5px] font-semibold">
                <span className="text-accent">{targetIcon[g.target.kind]}</span>
                <span className="min-w-0 truncate">{g.target.label}</span>
                <span className="text-muted font-normal text-[12px]">{trn(g.tasks.length, "{0} task", "{0} tasks")}</span>
                <StateBadge state={groupState(g.tasks)} />
              </h2>
              <div className="@container"><div className="grid gap-4 @3xl:grid-cols-2">
                {g.tasks.map((b) => <TaskCard key={b.id} b={b} sources={d.sources.data} d={d} />)}
              </div></div>
            </section>
          ))}
        </div>
      )}
      {d.element}
    </div>
  );
}
