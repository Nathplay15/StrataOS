import { Cctv, Container, DatabaseBackup, Download, FileText, HardDrive, Monitor, Network, Plug, Server, ShieldCheck, type LucideIcon } from "lucide-react";
import type { Settings } from "../lib/types";
import { tr } from "../lib/i18n";
import { kindsOff, toggleKind } from "../lib/notifGroups";
import { Notice, Switch } from "./ui";

// The kinds of NAS notifications (backend/internal/api/notif_kinds.go): their
// names and pictures in the bell, and their switches in the settings.

export const KINDS: Record<string, string> = {
  update: tr("Updates"),
  storage: tr("Storage"),
  backup: tr("Backups"),
  security: tr("Security"),
  vm: tr("Virtual machines"),
  docker: tr("Containers"),
  surveillance: tr("Surveillance"),
  network: tr("Network"),
  power: tr("Power"),
  report: tr("Reports"),
  system: tr("System"),
};

export const KIND_ICONS: Record<string, LucideIcon> = {
  update: Download, storage: HardDrive, backup: DatabaseBackup, security: ShieldCheck, vm: Monitor, docker: Container,
  surveillance: Cctv, network: Network, power: Plug, report: FileText, system: Server,
};

const HINTS: [string, string][] = [
  ["storage", tr("Disks, RAID, volumes filling up, quotas")],
  ["backup", tr("Backups, restore tests, cloud sync")],
  ["security", tr("New sign-ins, viruses, certificates, accounts")],
  ["update", tr("New versions of StrataOS and of the system")],
  ["docker", tr("App updates, apps that keep crashing")],
  ["vm", tr("Virtual machines moved or stopped")],
  ["surveillance", tr("Cameras and motion")],
  ["network", tr("Connection, VPN, high availability")],
  ["power", tr("Power cuts, UPS, scheduled shutdowns")],
  ["report", tr("Scheduled health and assistant reports")],
  ["system", tr("Everything else: failed tasks, processor and memory")],
];

/** One switch per kind of notification, saved with the settings form. */
export function NotificationKinds({ s, set }: { s: Settings; set: (k: "notifyKindsOff", v: string[]) => void }) {
  const off = kindsOff(s);
  return (
    <div className="mt-4 rounded-xl border border-line p-4" data-notif-kinds>
      <div className="text-[13px] font-medium">{tr("What to notify")}</div>
      <p className="mb-3 mt-1 text-[12px] text-muted">{tr("A kind turned off is no longer sent, and no longer shown in the bell. Problems stay visible on the Overview and in Logs.")}</p>
      <div className="grid gap-x-6 gap-y-3 sm:grid-cols-2">
        {HINTS.map(([id, hint]) => {
          const Icon = KIND_ICONS[id];
          return (
            <Switch key={id} checked={!off.includes(id)} onChange={(v) => set("notifyKindsOff", toggleKind(off, id, v))}
              label={<span className="inline-flex items-center gap-1.5"><Icon size={14} className="text-muted" />{KINDS[id]}</span>} hint={hint} />
          );
        })}
      </div>
      {["storage", "backup", "security"].some((k) => off.includes(k)) && <div className="mt-3"><Notice tone="warn">{tr("You will not be told about a failing disk, a failed backup or a security problem of the kinds turned off.")}</Notice></div>}
    </div>
  );
}
