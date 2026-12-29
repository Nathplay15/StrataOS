import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, CheckCircle2, ChevronRight, Database, HardDrive, Plus, ShieldAlert, ShieldCheck, Thermometer, Usb, X, XCircle } from "lucide-react";
import { api } from "../../lib/api";
import type { Disk, RaidArray, ScheduleRun, Volume } from "../../lib/types";
import { ago, bytes, cx, pct } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { Badge, Button, Card, ErrorBox, MenuItem, Popover, Progress, Spinner } from "../../components/ui";
import { AppLink, useOpenPage } from "../../components/AppLink";
import { diskLevel, isExternal, plainLevel, storageStatus, type PlainLevel, type StorageLevel } from "./status";
import { volumeProtection } from "./Volumes";
import { addWidget, availableWidgets, parseWidgets, removeWidget, STORAGE_WIDGETS_KEY, type StorageWidget } from "./overviewWidgets";

// Storage overview (the landing page of the Storage window): a large status
// block in plain words (normal, warning, danger) with the issues behind it,
// the drives (a neutral drawing of the bays and one card per drive), then
// the widgets each person chooses ("Add a widget", kept in this browser).

const words: Record<PlainLevel, string> = { normal: tr("Normal"), warning: tr("Warning"), danger: tr("Danger") };
const tone: Record<PlainLevel, "ok" | "warn" | "danger"> = { normal: "ok", warning: "warn", danger: "danger" };

const banner: Record<StorageLevel, string> = {
  normal: tr("All volumes and drives work normally."),
  warning: tr("Your data is safe. Check the points below when you can."),
  critical: tr("Your data is still readable but has no second copy: act soon."),
  serious: tr("Some data cannot be read: act now, and do not unplug any disk."),
};

const WIDGET_TITLES: Record<StorageWidget, string> = {
  volumes: tr("Volumes"),
  external: tr("External storage"),
  temps: tr("Disk temperatures"),
  backups: tr("Last backups"),
};

type BackupView = { id: string; name: string; running?: boolean; history: ScheduleRun[] };

function readWidgets(): StorageWidget[] {
  try {
    return parseWidgets(localStorage.getItem(STORAGE_WIDGETS_KEY));
  } catch {
    return parseWidgets(null);
  }
}

export default function StorageOverview() {
  const open = useOpenPage();
  const vols = useQuery({ queryKey: ["volumes"], queryFn: () => api.get<Volume[]>("/api/storage/volumes"), refetchInterval: 15000 });
  const disks = useQuery({ queryKey: ["disks"], queryFn: () => api.get<Disk[]>("/api/storage/disks"), refetchInterval: 15000 });
  const raids = useQuery({ queryKey: ["raid"], queryFn: () => api.get<RaidArray[]>("/api/storage/raid"), refetchInterval: 30000 });
  const [widgets, setWidgetsState] = useState<StorageWidget[]>(readWidgets);
  const setWidgets = (w: StorageWidget[]) => {
    setWidgetsState(w);
    try {
      localStorage.setItem(STORAGE_WIDGETS_KEY, JSON.stringify(w));
    } catch {
      /* storage unavailable: kept for this visit */
    }
  };
  if (vols.isLoading || disks.isLoading) return <Spinner />;
  const volumes = vols.data ?? [];
  const all = disks.data ?? [];
  const internal = all.filter((d) => !isExternal(d) && !d.dataOf);
  const st = storageStatus(volumes, all, raids.data ?? []);
  const level = plainLevel(st.level);
  const Icon = level === "normal" ? ShieldCheck : level === "warning" ? ShieldAlert : AlertTriangle;
  const data = volumes.filter((v) => !v.usb);

  return (
    <div className="space-y-5" data-storage-overview>
      <ErrorBox error={vols.error || disks.error} />
      <section aria-label={tr("Storage status")} data-storage-status={st.level} data-storage-state={level}
        className={cx("rounded-[var(--radius-card)] border px-5 py-5", level === "normal" ? "border-ok/30 bg-ok/10" : level === "warning" ? "border-warn/30 bg-warn/10" : "border-danger/40 bg-danger/10")}>
        <div className="flex flex-wrap items-center gap-4">
          <div className={cx("flex h-16 w-16 shrink-0 items-center justify-center rounded-full", level === "normal" ? "bg-ok/20 text-ok" : level === "warning" ? "bg-warn/20 text-warn" : "bg-danger/20 text-danger")}>
            <Icon size={32} />
          </div>
          <div className="min-w-0 flex-1">
            <div className="text-[12px] font-medium uppercase tracking-wide text-muted">{tr("Storage status")}</div>
            <div className={cx("text-[24px] font-semibold leading-tight", level === "normal" ? "text-ok" : level === "warning" ? "text-warn" : "text-danger")}>{words[level]}</div>
            <div className="text-[13px] text-fg/80">{banner[st.level]}</div>
          </div>
        </div>
        {st.issues.length > 0 && (
          <ul className="mt-4 space-y-1.5 border-t border-line pt-3">
            {st.issues.map((i) => (
              <li key={i.text} className="flex items-center gap-2 text-[13px] text-fg">
                <span className={cx("h-2 w-2 shrink-0 rounded-full", i.level === "warning" ? "bg-warn" : "bg-danger")} />
                <span className="min-w-0 flex-1">{i.text}</span>
                <AppLink to={i.to} className="shrink-0 font-medium text-accent hover:underline">{tr("Fix")}</AppLink>
              </li>
            ))}
          </ul>
        )}
      </section>

      {!data.length && (
        <Card>
          <div className="flex flex-wrap items-center gap-3">
            <Database size={20} className="text-accent" />
            <span className="min-w-0 flex-1 text-[13.5px]">{tr("No storage yet: create a volume on your disks to keep files on the NAS.")}</span>
            <Button variant="primary" icon={<Plus size={15} />} onClick={() => open("/storage/volumes")}>{tr("Create storage")}</Button>
          </div>
        </Card>
      )}

      <Card title={tr("Hard drives")} actions={<AppLink to="/storage/disks" className="flex items-center text-[12.5px] text-accent hover:underline">{tr("Manage")}<ChevronRight size={14} /></AppLink>}>
        {internal.length === 0 ? <div className="text-[13px] text-muted">{tr("No disks detected")}</div> : (
          <div className="space-y-4">
            <Bays disks={internal} />
            <div className="@container"><div className="grid gap-3 @lg:grid-cols-2 @3xl:grid-cols-3" data-disk-cards>
              {internal.map((d, i) => {
                const l = diskLevel(d);
                return (
                  <AppLink key={d.path} to="/storage/disks" className="flex items-center gap-3 rounded-[var(--radius-ctl)] border border-line bg-panel-2/60 px-3 py-2.5 hover:bg-panel-2" data-disk-card={d.name}>
                    <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-accent-soft text-[12px] font-semibold text-accent">{i + 1}</div>
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-[13px] font-medium" title={d.serial}>{d.model || d.name}</div>
                      <div className="text-[11.5px] text-muted">{bytes(d.size)}</div>
                    </div>
                    <div className="flex shrink-0 flex-col items-end gap-1">
                      <Badge tone={tone[l]} dot>{words[l]}</Badge>
                      <span className={cx("flex items-center gap-1 text-[11.5px] tabular-nums", l === "warning" && d.temperature >= 55 ? "text-warn" : "text-muted")}><Thermometer size={12} />{d.standby ? tr("Standby") : d.temperature ? tr("{0} °C", d.temperature) : "—"}</span>
                    </div>
                  </AppLink>
                );
              })}
            </div></div>
          </div>
        )}
      </Card>

      <div className="@container"><div className="grid gap-4 @2xl:grid-cols-2" data-storage-widgets>
        {widgets.map((id) => (
          <Card key={id} title={WIDGET_TITLES[id]} data-storage-widget={id} actions={
            <button type="button" onClick={() => setWidgets(removeWidget(widgets, id))} className="rounded-md p-1 text-muted hover:bg-field hover:text-fg" title={tr("Remove")} aria-label={tr("Remove {0}", WIDGET_TITLES[id])}><X size={15} /></button>
          }>
            {id === "volumes" ? <VolumesWidget volumes={data} raids={raids.data ?? []} />
              : id === "external" ? <ExternalWidget count={all.filter(isExternal).length} />
              : id === "temps" ? <TempsWidget disks={internal} />
              : <BackupsWidget />}
          </Card>
        ))}
        <AddWidget available={availableWidgets(widgets)} onAdd={(id) => setWidgets(addWidget(widgets, id))} />
      </div></div>
    </div>
  );
}

/** A neutral drawing of the drive bays: one slot per internal drive, its
 *  light in the colour of its state. Not a picture of any product. */
function Bays({ disks }: { disks: Disk[] }) {
  return (
    <div className="flex justify-center" aria-hidden data-bays>
      <div className="flex flex-wrap justify-center gap-1.5 rounded-xl border border-line bg-panel-2 p-2.5 shadow-inner">
        {disks.map((d, i) => {
          const l = diskLevel(d);
          return (
            <div key={d.path} className="flex h-16 w-9 flex-col items-center justify-between rounded-md border border-line bg-panel py-1.5" title={d.model || d.name}>
              <span className={cx("h-1.5 w-1.5 rounded-full", l === "normal" ? "bg-ok" : l === "warning" ? "bg-warn" : "bg-danger")} />
              <span className="flex flex-col gap-0.5">{[0, 1, 2].map((k) => <span key={k} className="h-[2px] w-4 rounded bg-line" />)}</span>
              <span className="text-[10px] font-medium text-muted">{i + 1}</span>
            </div>
          );
        })}
      </div>
    </div>
  );
}

function AddWidget({ available, onAdd }: { available: StorageWidget[]; onAdd: (id: StorageWidget) => void }) {
  const btn = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  useEffect(() => { if (!available.length) setOpen(false); }, [available.length]);
  if (!available.length) return null;
  return (
    <>
      <button ref={btn} type="button" onClick={() => setOpen(!open)} aria-haspopup="menu" aria-expanded={open} data-add-widget
        className="flex min-h-[120px] flex-col items-center justify-center gap-1.5 rounded-[var(--radius-card)] border-2 border-dashed border-line text-[13px] text-muted transition hover:border-accent hover:text-accent">
        <Plus size={20} />{tr("Add a widget")}
      </button>
      {open && (
        <Popover anchor={btn} onClose={() => setOpen(false)} align="left" className="min-w-52 p-1" label={tr("Add a widget")}>
          {available.map((id) => <MenuItem key={id} onClick={() => { setOpen(false); onAdd(id); }}>{WIDGET_TITLES[id]}</MenuItem>)}
        </Popover>
      )}
    </>
  );
}

function VolumesWidget({ volumes, raids }: { volumes: Volume[]; raids: RaidArray[] }) {
  if (!volumes.length) return <Muted>{tr("No volumes")}</Muted>;
  const total = volumes.reduce((s, v) => s + (v.mounted ? v.usage.total : 0), 0);
  const used = volumes.reduce((s, v) => s + (v.mounted ? v.usage.used : 0), 0);
  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between text-[13px] text-muted">
        <span>{tr("{0} used of {1}", bytes(used), bytes(total))}</span>
        <AppLink to="/storage/volumes" className="flex items-center text-[12.5px] text-accent hover:underline">{tr("Manage")}<ChevronRight size={14} /></AppLink>
      </div>
      {volumes.map((v) => {
        const p = pct(v.usage.used, v.usage.total);
        return (
          <div key={v.id}>
            <div className="mb-1 flex justify-between gap-2 text-[13px]">
              <span className="truncate font-medium">{v.name}</span>
              <span className="shrink-0 text-muted">{v.mounted ? `${p < 1 && p > 0 ? "< 1" : Math.round(p)} %` : tr("Not mounted")} · {volumeProtection(v, raids) ? tr("Protected") : tr("Not protected")}</span>
            </div>
            <Progress value={p} tone={p >= 90 ? "danger" : p >= 80 ? "warn" : undefined} />
          </div>
        );
      })}
    </div>
  );
}

function ExternalWidget({ count }: { count: number }) {
  return (
    <AppLink to="/storage/external" className="flex items-center gap-3 text-[13px] hover:text-accent">
      <Usb size={18} className="text-muted" />
      <span className="flex-1">{count === 0 ? tr("No external disk connected") : count === 1 ? tr("1 external disk connected (USB)") : tr("{0} external disks connected (USB)", count)}</span>
      <ChevronRight size={14} className="text-muted" />
    </AppLink>
  );
}

function TempsWidget({ disks }: { disks: Disk[] }) {
  const list = disks.filter((d) => d.temperature > 0 || d.standby);
  if (!list.length) return <Muted>{tr("No temperature reported")}</Muted>;
  return (
    <div className="space-y-2 text-[12.5px]">
      {list.map((d) => (
        <div key={d.path} className="flex items-center gap-2">
          <HardDrive size={14} className="shrink-0 text-muted" />
          <span className="min-w-0 flex-1 truncate">{d.model || d.name}</span>
          <span className={cx("shrink-0 font-medium tabular-nums", d.temperature >= 55 ? "text-danger" : d.temperature >= 45 ? "text-warn" : "text-fg")}>{d.standby ? tr("Standby") : tr("{0} °C", d.temperature)}</span>
        </div>
      ))}
    </div>
  );
}

function BackupsWidget() {
  const q = useQuery({ queryKey: ["backups"], queryFn: () => api.get<BackupView[]>("/api/backups"), refetchInterval: 30000, retry: false });
  if (q.isLoading) return <Spinner />;
  if (q.error) return <Muted>{tr("Unavailable")}</Muted>;
  const list = (q.data ?? []).map((b) => ({ b, run: b.history.at(-1) })).sort((x, y) => (y.run?.started ?? "").localeCompare(x.run?.started ?? ""));
  if (!list.length) return <Muted>{tr("No backup tasks")}</Muted>;
  return (
    <div className="space-y-2 text-[12.5px]">
      {list.slice(0, 5).map(({ b, run }) => (
        <div key={b.id} className="flex items-center gap-2">
          {b.running ? <span className="h-2 w-2 shrink-0 animate-pulse rounded-full bg-accent" /> : run ? (run.status === "success" ? <CheckCircle2 size={14} className="shrink-0 text-ok" /> : <XCircle size={14} className="shrink-0 text-danger" />) : <span className="h-2 w-2 shrink-0 rounded-full bg-muted/40" />}
          <span className="min-w-0 flex-1 truncate">{b.name}</span>
          <span className="shrink-0 text-[11.5px] text-muted">{b.running ? tr("running") : run ? ago(run.started) : tr("never")}</span>
        </div>
      ))}
    </div>
  );
}

const Muted = ({ children }: { children: ReactNode }) => <div className="text-[13px] text-muted">{children}</div>;
