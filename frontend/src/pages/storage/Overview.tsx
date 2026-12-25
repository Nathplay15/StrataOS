import { useQuery } from "@tanstack/react-query";
import { AlertOctagon, AlertTriangle, CheckCircle2, ChevronRight, Database, HardDrive, Plus, ShieldAlert, Thermometer, Usb } from "lucide-react";
import { api } from "../../lib/api";
import type { Disk, RaidArray, Volume } from "../../lib/types";
import { bytes, cx, pct } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { Button, Card, ErrorBox, Progress, Spinner } from "../../components/ui";
import { AppLink, useOpenPage } from "../../components/AppLink";
import { storageStatus, isExternal, type StorageLevel } from "./status";
import { volumeProtection } from "./Volumes";

// Storage overview (the landing page of the Storage window): one status
// banner, the issues behind it with a link to fix each, then cards for the
// volumes, the drives and the external disks.

const banner: Record<StorageLevel, { title: string; text: string; cls: string; icon: typeof CheckCircle2 }> = {
  normal: { title: tr("Storage is healthy"), text: tr("All volumes and drives work normally."), cls: "border-ok/30 bg-ok/10 text-ok", icon: CheckCircle2 },
  warning: { title: tr("Something needs a look"), text: tr("Your data is safe. Check the points below when you can."), cls: "border-warn/30 bg-warn/10 text-warn", icon: AlertTriangle },
  critical: { title: tr("Protection lost"), text: tr("Your data is still readable but has no second copy: act soon."), cls: "border-danger/30 bg-danger/10 text-danger", icon: ShieldAlert },
  serious: { title: tr("Data at risk"), text: tr("Some data cannot be read: act now, and do not unplug any disk."), cls: "border-danger/40 bg-danger/15 text-danger", icon: AlertOctagon },
};

export default function StorageOverview() {
  const open = useOpenPage();
  const vols = useQuery({ queryKey: ["volumes"], queryFn: () => api.get<Volume[]>("/api/storage/volumes"), refetchInterval: 15000 });
  const disks = useQuery({ queryKey: ["disks"], queryFn: () => api.get<Disk[]>("/api/storage/disks"), refetchInterval: 15000 });
  const raids = useQuery({ queryKey: ["raid"], queryFn: () => api.get<RaidArray[]>("/api/storage/raid"), refetchInterval: 30000 });
  if (vols.isLoading || disks.isLoading) return <Spinner />;
  const volumes = vols.data ?? [];
  const all = disks.data ?? [];
  const internal = all.filter((d) => !isExternal(d) && !d.dataOf);
  const external = all.filter(isExternal);
  const st = storageStatus(volumes, all, raids.data ?? []);
  const b = banner[st.level];
  const Icon = b.icon;
  const data = volumes.filter((v) => !v.usb);
  const total = data.reduce((s, v) => s + (v.mounted ? v.usage.total : 0), 0);
  const used = data.reduce((s, v) => s + (v.mounted ? v.usage.used : 0), 0);
  const temps = internal.map((d) => d.temperature).filter((t) => t > 0);

  return (
    <div className="space-y-5" data-storage-overview>
      <ErrorBox error={vols.error || disks.error} />
      <div className={cx("rounded-[var(--radius-card)] border px-5 py-4", b.cls)} data-storage-status={st.level}>
        <div className="flex items-start gap-3">
          <Icon size={22} className="mt-0.5 shrink-0" />
          <div className="min-w-0 flex-1">
            <div className="text-[16px] font-semibold">{b.title}</div>
            <div className="text-[13px] text-fg/80">{b.text}</div>
          </div>
        </div>
        {st.issues.length > 0 && (
          <ul className="mt-3 space-y-1.5 border-t border-line pt-3">
            {st.issues.map((i) => (
              <li key={i.text} className="flex items-center gap-2 text-[13px] text-fg">
                <span className={cx("h-2 w-2 shrink-0 rounded-full", i.level === "warning" ? "bg-warn" : "bg-danger")} />
                <span className="min-w-0 flex-1">{i.text}</span>
                <AppLink to={i.to} className="shrink-0 font-medium text-accent hover:underline">{tr("Fix")}</AppLink>
              </li>
            ))}
          </ul>
        )}
      </div>

      {!data.length && (
        <Card>
          <div className="flex flex-wrap items-center gap-3">
            <Database size={20} className="text-accent" />
            <span className="min-w-0 flex-1 text-[13.5px]">{tr("No storage yet: create a volume on your disks to keep files on the NAS.")}</span>
            <Button variant="primary" icon={<Plus size={15} />} onClick={() => open("/storage/volumes")}>{tr("Create storage")}</Button>
          </div>
        </Card>
      )}

      <div className="@container"><div className="grid gap-4 @2xl:grid-cols-2">
        <Card title={tr("Volumes")} actions={<AppLink to="/storage/volumes" className="flex items-center text-[12.5px] text-accent hover:underline">{tr("Manage")}<ChevronRight size={14} /></AppLink>}>
          {data.length === 0 ? <div className="text-[13px] text-muted">{tr("No volumes")}</div> : (
            <div className="space-y-3">
              <div className="text-[13px] text-muted">{tr("{0} used of {1}", bytes(used), bytes(total))}</div>
              {data.map((v) => {
                const p = pct(v.usage.used, v.usage.total);
                return (
                  <div key={v.id}>
                    <div className="mb-1 flex justify-between gap-2 text-[13px]">
                      <span className="truncate font-medium">{v.name}</span>
                      <span className="shrink-0 text-muted">{v.mounted ? `${p < 1 && p > 0 ? "< 1" : Math.round(p)} %` : tr("Not mounted")} · {volumeProtection(v, raids.data ?? []) ? tr("Protected") : tr("Not protected")}</span>
                    </div>
                    <Progress value={p} tone={p >= 90 ? "danger" : p >= 80 ? "warn" : undefined} />
                  </div>
                );
              })}
            </div>
          )}
        </Card>

        <Card title={tr("Drives")} actions={<AppLink to="/storage/disks" className="flex items-center text-[12.5px] text-accent hover:underline">{tr("Manage")}<ChevronRight size={14} /></AppLink>}>
          <div className="grid grid-cols-3 gap-3 text-center">
            <Count icon={<HardDrive size={16} />} n={internal.length} label={tr("Drives")} />
            <Count icon={<ShieldAlert size={16} />} n={internal.filter((d) => d.healthy === false || d.health?.level === "now" || d.health?.level === "soon").length} label={tr("To watch")} />
            <Count icon={<Thermometer size={16} />} n={temps.length ? `${Math.max(...temps)} °C` : "—"} label={tr("Warmest")} />
          </div>
          <div className="mt-3 flex flex-wrap gap-1.5">
            {internal.map((d) => (
              <span key={d.path} title={d.serial} className="inline-flex items-center gap-1.5 rounded-[var(--radius-ctl)] bg-field px-2 py-1 text-[12px]">
                <span className={cx("h-2 w-2 rounded-full", d.healthy === false || d.health?.level === "now" ? "bg-danger" : d.health?.level === "soon" || d.warnings?.length ? "bg-warn" : "bg-ok")} />
                {d.model || d.name} · {bytes(d.size)}
              </span>
            ))}
          </div>
        </Card>

        <Card title={tr("External storage")} actions={<AppLink to="/storage/external" className="flex items-center text-[12.5px] text-accent hover:underline">{tr("Open")}<ChevronRight size={14} /></AppLink>}>
          <div className="flex items-center gap-3 text-[13px]">
            <Usb size={18} className="text-muted" />
            {external.length === 0 ? tr("No external disk connected") : external.length === 1 ? tr("1 external disk connected (USB)") : tr("{0} external disks connected (USB)", external.length)}
          </div>
        </Card>
      </div></div>
    </div>
  );
}

function Count({ icon, n, label }: { icon: React.ReactNode; n: number | string; label: string }) {
  return (
    <div className="rounded-[var(--radius-ctl)] bg-panel-2 px-2 py-2.5">
      <div className="flex items-center justify-center gap-1.5 text-muted">{icon}</div>
      <div className="mt-1 text-[17px] font-semibold">{n}</div>
      <div className="text-[11.5px] text-muted">{label}</div>
    </div>
  );
}
