import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Check, CheckCircle2, GripVertical, Ellipsis, Minus, Pencil, Pin, PinOff, Plus, RefreshCw, Settings2, Trash2, XCircle } from "lucide-react";
import { api, errorDetail } from "../lib/api";
import type { Container, Disk, Me, Overview, ScheduleRun, SystemInfo } from "../lib/types";
import type { VMData } from "../pages/vms/types";
import type { LXCData } from "../pages/vms/containers/types";
import { ago, bytes, cx, duration, pct, rate } from "../lib/format";
import { MenuItem, Progress, useUI } from "../components/ui";
import { tr, srv } from "../lib/i18n";
import { usePrefs, useSavePrefs } from "../lib/appearance";
import { useWM } from "./wm";
import { dropWidget, galleryGroups, installedWidgets, moveWidget, setWidgetOpt, shownWidgets, toggleWidget, visibleWidgets, widgetLimit, type WidgetCategory, type WidgetId } from "./widgetList";
import { ContextMenu, MenuSeparator, menuPoint } from "./ContextMenu";
import { fetchStats } from "../lib/stats";
import { shown, useUILevel } from "../lib/uilevel";
import { StartTasks, useStartSteps } from "../components/GettingStarted";
import { openAccountDialog, revealElement } from "../lib/intent";
import { itemText, summary, SummaryIcon } from "../components/StatusBanner";

// Side panel of the desktop mode: widgets chosen and ordered by each user
// (kept on the NAS with the icon layout). A widget only polls while it is on
// screen and the browser tab is visible.

export const WIDGET_LABELS: Record<WidgetId, string> = {
  start: tr("Getting started"),
  device: tr("This NAS"),
  activity: tr("Account activity"),
  photos: tr("Recent photos"),
  status: tr("System status"),
  resources: tr("Resources"),
  storage: tr("Storage"),
  apps: tr("Applications"),
  network: tr("Network throughput"),
  docker: tr("Docker containers"),
  vms: tr("Virtual machines and containers"),
  ups: tr("UPS"),
  backups: tr("Last backups"),
  temps: tr("Disk temperatures"),
  notifications: tr("Notifications"),
};

/** True while the element is on screen (false when hidden, e.g. the panel on smaller screens). */
function useInView(ref: React.RefObject<HTMLElement | null>) {
  const [on, setOn] = useState(false);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const io = new IntersectionObserver((e) => setOn(e.some((x) => x.isIntersecting)));
    io.observe(el);
    return () => io.disconnect();
  }, [ref]);
  return on;
}

/** What a widget's frame needs to offer its menu (right click or the "…" button). */
interface FrameMenu {
  open: (p: { x: number; y: number }) => void;
  pinned: boolean;
}
const FrameCtx = createContext<FrameMenu | null>(null);

function Frame({ title, children, onClick }: { title: string; children: ReactNode; onClick?: () => void }) {
  // Given by the slot of the panel (WidgetSlot).
  const menu = useContext(FrameCtx);
  return (
    <section
      aria-label={title}
      className={cx("widget card group/w relative p-4 text-fg", onClick && "cursor-pointer transition hover:shadow-[var(--shadow-raised)]")}
      onClick={onClick}
      onContextMenu={menu ? (e) => { e.preventDefault(); e.stopPropagation(); menu.open(menuPoint(e)); } : undefined}
    >
      <h3 className="mb-3 flex items-center gap-1.5 pr-7 text-[13px] font-semibold">
        {/* The click on the whole card is for the mouse; the keyboard reaches this button. */}
        {onClick ? <button type="button" onClick={(e) => { e.stopPropagation(); onClick(); }} className="truncate rounded text-left outline-none focus-visible:ring-2 focus-visible:ring-accent">{title}</button> : <span className="truncate">{title}</span>}
        {menu?.pinned && <Pin size={12} className="shrink-0 text-muted" aria-label={tr("Pinned")} />}
      </h3>
      {menu && (
        <button type="button" aria-haspopup="menu" aria-label={tr("Options of {0}", title)} title={tr("Options")}
          onClick={(e) => { e.stopPropagation(); const r = e.currentTarget.getBoundingClientRect(); menu.open({ x: r.right - 240, y: r.bottom + 4 }); }}
          className="absolute right-2.5 top-2.5 rounded-md p-1 text-muted opacity-0 outline-none transition hover:bg-field hover:text-fg focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-accent group-hover/w:opacity-100">
          <Ellipsis size={16} />
        </button>
      )}
      {children}
    </section>
  );
}

function Bar({ value, label, sub }: { value: number; label: string; sub: string }) {
  return (
    <div>
      <div className="mb-1 flex justify-between gap-2 text-[12px]"><span className="truncate">{label}</span><span className="shrink-0 text-muted">{sub}</span></div>
      <Progress value={value} />
    </div>
  );
}

const Muted = ({ children }: { children: ReactNode }) => <div className="text-[12.5px] text-muted">{children}</div>;

/** Loading, error and empty states shared by the widgets. */
function State({ q, empty, children }: { q: { isLoading: boolean; error: unknown; data?: unknown }; empty?: string | false; children: () => ReactNode }) {
  if (q.isLoading && !q.data) return <Muted>{tr("Loading…")}</Muted>;
  if (q.error && !q.data) return <div className="flex items-center gap-1.5 text-[12.5px] text-warn"><AlertTriangle size={14} /> {" "}{tr("Unavailable")}</div>;
  if (empty) return <Muted>{empty}</Muted>;
  return <>{children()}</>;
}

/** Throughput as a small line chart (last minutes of the stats history). */
function Spark({ values, colour, tall }: { values: number[]; colour: string; tall?: boolean }) {
  const max = Math.max(1, ...values);
  const pts = values.map((v, i) => `${(i / Math.max(1, values.length - 1)) * 100},${30 - (v / max) * 28}`).join(" ");
  return <svg viewBox="0 0 100 30" preserveAspectRatio="none" className={cx("w-full", tall ? "h-14" : "h-8")}><polyline points={pts} fill="none" stroke={colour} strokeWidth={1.5} vectorEffect="non-scaling-stroke" /></svg>;
}

type BackupView = { id: string; name: string; enabled: boolean; running?: boolean; history: ScheduleRun[] };
type SessionView = { id: string; user: string; created: string; ip: string; device?: string; current: boolean };
type PhotoPage = { installed: boolean; total: number; items: { path: string; video?: boolean }[] };

type UPSView = { installed: boolean; config: { mode: string }; status?: { status: string; charge: number | null; runtime: number | null }; error?: string };

/** Queries behind each widget, refreshed by its "Refresh" item. */
const WIDGET_QUERIES: Partial<Record<WidgetId, string[]>> = {
  start: ["ui-start"],
  device: ["stats", "sysinfo", "overview"],
  status: ["overview", "sysinfo"],
  resources: ["stats"],
  network: ["stats"],
  storage: ["overview"],
  apps: ["overview"],
  docker: ["containers"],
  vms: ["vms", "lxc-list"],
  ups: ["ups"],
  backups: ["backups"],
  temps: ["disks"],
  notifications: ["overview"],
  activity: ["sessions"],
  photos: ["photos-widget"],
};

function WidgetBody({ id, me, ov, live, large }: { id: WidgetId; me: Me; ov?: Overview; live: boolean; large: boolean }) {
  const wm = useWM()!;
  const admin = me.role === "admin";
  const poll = (ms: number) => (live ? ms : false);
  const stats = useQuery({ queryKey: ["stats"], queryFn: fetchStats, refetchInterval: poll(5000), enabled: live && (id === "resources" || id === "network" || id === "device") });
  const info = useQuery({ queryKey: ["sysinfo"], queryFn: () => api.get<SystemInfo>("/api/system/info"), refetchInterval: poll(60000), enabled: live && (id === "status" || id === "device") });
  const sessions = useQuery({ queryKey: ["sessions"], queryFn: () => api.get<SessionView[]>("/api/sessions"), refetchInterval: poll(30000), enabled: live && id === "activity", retry: false });
  const photos = useQuery({ queryKey: ["photos-widget"], queryFn: () => api.get<PhotoPage>("/api/photos?limit=12"), refetchInterval: poll(300000), enabled: live && id === "photos", retry: false });
  const n = (m: number) => (large ? m * 2 : m);
  const docker = useQuery({ queryKey: ["containers"], queryFn: () => api.get<Container[]>("/api/docker/containers"), refetchInterval: poll(10000), enabled: live && admin && id === "docker", retry: false });
  const vms = useQuery({ queryKey: ["vms"], queryFn: () => api.get<VMData>("/api/vms"), refetchInterval: poll(10000), enabled: live && admin && id === "vms", retry: false });
  const lxc = useQuery({ queryKey: ["lxc-list"], queryFn: () => api.get<LXCData>("/api/lxc"), refetchInterval: poll(10000), enabled: live && admin && id === "vms", retry: false });
  const ups = useQuery({ queryKey: ["ups"], queryFn: () => api.get<UPSView>("/api/ups"), refetchInterval: poll(10000), enabled: live && admin && id === "ups", retry: false });
  const backups = useQuery({ queryKey: ["backups"], queryFn: () => api.get<BackupView[]>("/api/backups"), refetchInterval: poll(30000), enabled: live && admin && id === "backups", retry: false });
  const disks = useQuery({ queryKey: ["disks"], queryFn: () => api.get<Disk[]>("/api/storage/disks"), refetchInterval: poll(60000), enabled: live && admin && id === "temps", retry: false });
  const ovQ = { isLoading: !ov, error: null, data: ov };
  const start = useStartSteps(admin && id === "start");
  // Simple mode without Docker in use: the applications are the App Center's.
  const dockerShown = shown(useUILevel(me), { level: "advanced", feature: "docker" });
  const last = stats.data?.history.at(-1);

  switch (id) {
    case "start":
      if (!start) return null;
      return (
        <Frame title={WIDGET_LABELS.start} onClick={() => wm.open("overview")}>
          <div className="mb-2 text-[12.5px] text-muted">{start.done ? tr("Every step is done. You can hide this list.") : tr("{0} of {1} steps done", start.count, start.total)}</div>
          <StartTasks steps={start.steps.slice(0, large ? undefined : 6)} onGo={(s) => { if (s.dialog === "devices") openAccountDialog("devices"); else if (s.id === "storage" || !s.to || !wm.openPath(s.to)) wm.open("overview"); else if (s.hash) revealElement(s.hash); }} />
        </Frame>
      );
    case "device": {
      const space = ov?.status?.space;
      const temp = Math.max(0, ...(info.data?.temps ?? []).map((t) => t.value));
      return (
        <Frame title={WIDGET_LABELS.device} onClick={admin ? () => wm.open("monitor") : () => wm.open("overview")}>
          <div className="mb-3 min-w-0">
            <div className="truncate text-[15px] font-semibold">{info.data?.hostname ?? "…"}</div>
            <div className="truncate text-[12px] text-muted">{info.data ? tr("Running for {0}", duration(info.data.uptime)) : tr("Loading…")}</div>
          </div>
          <div className="space-y-2.5">
            {last && <Bar value={last.cpu} label={tr("Processor")} sub={`${last.cpu.toFixed(0)} %`} />}
            {last && <Bar value={pct(last.memUsed, last.memTotal)} label={tr("Memory")} sub={`${pct(last.memUsed, last.memTotal).toFixed(0)} %`} />}
            {space && space.total > 0 && <Bar value={pct(space.total - space.free, space.total)} label={tr("Space used")} sub={tr("{0} free", bytes(space.free))} />}
            {(temp > 0 || (large && last)) && (
              <div className="flex justify-between gap-2 text-[12px] text-muted">
                {temp > 0 && <span>{tr("Temperature")} <b className={cx("font-medium tabular-nums", temp >= 80 ? "text-danger" : temp >= 70 ? "text-warn" : "text-fg")}>{Math.round(temp)} °C</b></span>}
                {large && last && <span>↓ {rate(last.netRx)} · ↑ {rate(last.netTx)}</span>}
              </div>
            )}
            {large && info.data && <div className="truncate text-[11.5px] text-muted">{info.data.cpuModel} · {tr("{0} cores", info.data.cores)}</div>}
          </div>
        </Frame>
      );
    }
    case "activity": {
      const list = Array.isArray(sessions.data) ? [...sessions.data].sort((a, b) => b.created.localeCompare(a.created)) : [];
      return (
        <Frame title={WIDGET_LABELS.activity} onClick={() => openAccountDialog("sessions")}>
          <State q={sessions} empty={list.length === 0 && tr("No one signed in")}>{() => (
            <div className="space-y-2 text-[12.5px]">
              {list.slice(0, n(4)).map((x) => (
                <div key={x.id} className="flex items-center gap-2">
                  <span aria-hidden className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-accent-soft text-[11px] font-semibold text-accent">{x.user[0]?.toUpperCase()}</span>
                  <div className="min-w-0 flex-1">
                    <div className="truncate">{x.user}{x.current && <span className="text-muted"> · {tr("this browser")}</span>}</div>
                    <div className="truncate text-[11px] text-muted">{[x.device, x.ip].filter(Boolean).join(" · ")}</div>
                  </div>
                  <span className="shrink-0 text-[11px] text-muted">{ago(x.created)}</span>
                </div>
              ))}
            </div>
          )}</State>
        </Frame>
      );
    }
    case "photos": {
      const items = (photos.data?.items ?? []).slice(0, large ? 12 : 6);
      return (
        <Frame title={WIDGET_LABELS.photos} onClick={() => wm.open("photos")}>
          <State q={photos} empty={items.length === 0 && tr("No photos yet")}>{() => (
            <div className="grid grid-cols-3 gap-1.5">
              {items.map((p) => (
                <img key={p.path} src={`/api/photos/thumb?path=${encodeURIComponent(p.path)}&size=s`} alt="" loading="lazy" className="aspect-square w-full rounded-md bg-field object-cover" />
              ))}
            </div>
          )}</State>
        </Frame>
      );
    }
    case "status": {
      // The same answer as the Overview and the bell (StatusBanner).
      const sum = summary(ov?.status, (ov?.volumes ?? []).filter((v) => !v.usb).length === 0);
      const bg = { ok: "bg-ok/25 text-ok", warn: "bg-warn/25 text-warn", danger: "bg-danger/25 text-danger", setup: "bg-accent/25 text-accent" };
      return (
        <Frame title={WIDGET_LABELS.status} onClick={() => wm.open("overview")}>
          <div className="flex items-center gap-3">
            <div className={cx("flex h-11 w-11 items-center justify-center rounded-full", sum ? bg[sum.tone] : "bg-field")}>
              {sum && <SummaryIcon tone={sum.tone} size={22} />}
            </div>
            <div className="min-w-0">
              <div className="font-semibold">{sum?.title ?? "…"}</div>
              <div className="line-clamp-2 text-[12px] text-muted">{sum?.cause || (info.data ? tr("{0} · active since {1}", info.data.hostname, duration(info.data.uptime)) : "")}</div>
            </div>
          </div>
        </Frame>
      );
    }
    case "resources":
      return (
        <Frame title={WIDGET_LABELS.resources} onClick={admin ? () => wm.open("monitor") : undefined}>
          <State q={stats} empty={!last && tr("No data yet")}>{() => last && (
            <div className="space-y-3">
              <Bar value={last.cpu} label={tr("Processor")} sub={`${last.cpu.toFixed(0)} %`} />
              <Bar value={pct(last.memUsed, last.memTotal)} label={tr("Memory")} sub={`${bytes(last.memUsed)} / ${bytes(last.memTotal)}`} />
              <div className="flex justify-between text-[12px] text-muted"><span>↓ {rate(last.netRx)}</span><span>↑ {rate(last.netTx)}</span></div>
            </div>
          )}</State>
        </Frame>
      );
    case "network": {
      const h = stats.data?.history.slice(-60) ?? [];
      return (
        <Frame title={WIDGET_LABELS.network} onClick={admin ? () => wm.open("monitor") : undefined}>
          <State q={stats} empty={h.length < 2 && tr("No data yet")}>{() => (
            <div>
              <div className="flex justify-between text-[12.5px]"><span className="text-dk-rx">↓ {rate(last?.netRx ?? 0)}</span><span className="text-dk-tx">↑ {rate(last?.netTx ?? 0)}</span></div>
              <Spark values={h.map((s) => s.netRx)} colour="var(--dk-rx)" tall={large} />
              <Spark values={h.map((s) => s.netTx)} colour="var(--dk-tx)" tall={large} />
            </div>
          )}</State>
        </Frame>
      );
    }
    case "storage":
      return (
        <Frame title={WIDGET_LABELS.storage} onClick={admin ? () => wm.open("storage", "volumes") : undefined}>
          <State q={ovQ} empty={ov?.volumes.length === 0 && tr("No storage yet")}>{() => (
            <div className="space-y-3">
              {ov!.volumes.slice(0, n(4)).map((v) => <Bar key={v.name} value={pct(v.used, v.total)} label={v.name} sub={tr("{0} free", bytes(v.free))} />)}
            </div>
          )}</State>
        </Frame>
      );
    case "apps":
      return (
        <Frame title={WIDGET_LABELS.apps} onClick={() => (dockerShown ? wm.open("docker", "containers") : wm.open("appcenter"))}>
          <State q={ovQ} empty={!dockerShown && ov?.containers.total === 0 && tr("No app installed yet.")}>{() => <div className="text-[13px]"><b className="text-[20px]">{ov!.containers.running}</b> <span className="text-muted">/ {ov!.containers.total} {" "}{tr("active containers")}</span></div>}</State>
        </Frame>
      );
    case "docker": {
      const list = Array.isArray(docker.data) ? docker.data : [];
      const running = list.filter((c) => c.State === "running");
      return (
        <Frame title={WIDGET_LABELS.docker} onClick={() => wm.open("docker", "containers")}>
          <State q={docker} empty={list.length === 0 && tr("No containers")}>{() => (
            <div className="space-y-1.5 text-[12.5px]">
              <div className="text-muted">{tr("{0} running of {1}", running.length, list.length)}</div>
              {list.slice(0, n(5)).map((c) => (
                <div key={c.Id} className="flex items-center gap-2"><span className={cx("h-2 w-2 shrink-0 rounded-full", c.State === "running" ? "bg-ok" : "bg-muted/40")} /><span className="truncate">{(c.Names[0] ?? c.Id).replace(/^\//, "")}</span></div>
              ))}
            </div>
          )}</State>
        </Frame>
      );
    }
    case "vms": {
      const items = [...(vms.data?.vms ?? []).filter((v) => !v.template).map((v) => ({ name: v.name, on: v.state === "running", kind: "VM" })), ...(lxc.data?.containers ?? []).map((c) => ({ name: c.name, on: c.state === "running", kind: "LXC" }))];
      return (
        <Frame title={WIDGET_LABELS.vms} onClick={() => wm.open("vms")}>
          <State q={{ isLoading: vms.isLoading && lxc.isLoading, error: vms.error && lxc.error, data: vms.data ?? lxc.data }} empty={items.length === 0 && tr("No virtual machines or containers")}>{() => (
            <div className="space-y-1.5 text-[12.5px]">
              <div className="text-muted">{tr("{0} running of {1}", items.filter((x) => x.on).length, items.length)}</div>
              {items.slice(0, n(5)).map((x) => (
                <div key={x.kind + x.name} className="flex items-center gap-2"><span className={cx("h-2 w-2 shrink-0 rounded-full", x.on ? "bg-ok" : "bg-muted/40")} /><span className="truncate">{x.name}</span><span className="ml-auto text-[11px] text-muted">{x.kind}</span></div>
              ))}
            </div>
          )}</State>
        </Frame>
      );
    }
    case "ups": {
      const u = ups.data;
      const st = u?.status;
      return (
        <Frame title={WIDGET_LABELS.ups} onClick={() => wm.open("control", "ups")}>
          <State q={ups} empty={(!u?.installed || u.config.mode === "off") && tr("No UPS configured")}>{() => u?.error ? <div className="text-[12.5px] text-warn">{srv(u.error)}</div> : !st ? <Muted>{tr("Unavailable")}</Muted> : (
            <div className="space-y-2">
              <div className="flex items-center gap-2 text-[13px]">
                <span className={cx("h-2 w-2 rounded-full", st.status.includes("LB") ? "bg-danger" : st.status.startsWith("OB") ? "bg-warn" : "bg-ok")} />
                {st.status.includes("LB") ? tr("Low battery") : st.status.startsWith("OB") ? tr("On battery") : tr("On mains power")}
              </div>
              {st.charge != null && <Bar value={st.charge} label={tr("Battery")} sub={`${st.charge.toFixed(0)} %${st.runtime ? ` · ${duration(st.runtime)}` : ""}`} />}
            </div>
          )}</State>
        </Frame>
      );
    }
    case "backups": {
      const list = (backups.data ?? []).map((b) => ({ b, run: b.history.at(-1) })).sort((x, y) => (y.run?.started ?? "").localeCompare(x.run?.started ?? ""));
      return (
        <Frame title={WIDGET_LABELS.backups} onClick={() => wm.open("backup")}>
          <State q={backups} empty={list.length === 0 && tr("No backup tasks")}>{() => (
            <div className="space-y-1.5 text-[12.5px]">
              {list.slice(0, n(4)).map(({ b, run }) => (
                <div key={b.id} className="flex items-center gap-2">
                  {b.running ? <span className="h-2 w-2 shrink-0 animate-pulse rounded-full bg-accent" /> : run ? (run.status === "success" ? <CheckCircle2 size={13} className="shrink-0 text-ok" /> : <XCircle size={13} className="shrink-0 text-danger" />) : <span className="h-2 w-2 shrink-0 rounded-full bg-muted/40" />}
                  <span className="truncate">{b.name}</span>
                  <span className="ml-auto shrink-0 text-[11px] text-muted">{b.running ? tr("running") : run ? ago(run.started) : tr("never")}</span>
                </div>
              ))}
            </div>
          )}</State>
        </Frame>
      );
    }
    case "temps": {
      const list = (disks.data ?? []).filter((d) => d.temperature > 0);
      return (
        <Frame title={WIDGET_LABELS.temps} onClick={() => wm.open("storage", "disks")}>
          <State q={disks} empty={list.length === 0 && tr("No temperature reported")}>{() => (
            <div className="space-y-1.5 text-[12.5px]">
              {list.slice(0, n(6)).map((d) => (
                <div key={d.name} className="flex items-center gap-2">
                  <span className="truncate">{d.name}</span><span className="truncate text-[11px] text-muted">{d.model}</span>
                  <span className={cx("ml-auto shrink-0 font-medium tabular-nums", d.temperature >= 55 ? "text-danger" : d.temperature >= 45 ? "text-warn" : "text-fg")}>{d.standby ? "—" : `${d.temperature} °C`}</span>
                </div>
              ))}
            </div>
          )}</State>
        </Frame>
      );
    }
    case "notifications":
      return (
        <Frame title={WIDGET_LABELS.notifications}>
          <State q={ovQ}>{() => (ov!.status?.items.length ?? 0) === 0 ? (
            <div className="flex items-center gap-2 text-[12.5px] text-ok"><CheckCircle2 size={15} /> {" "}{tr("Everything is fine")}</div>
          ) : (
            <div className="space-y-1.5 text-[12.5px]">
              {ov!.status.items.slice(0, n(5)).map((it, i) => (
                <div key={`${it.key}-${i}`} className="flex items-start gap-2">
                  {it.level === "error" ? <XCircle size={14} className="mt-0.5 shrink-0 text-danger" /> : <AlertTriangle size={14} className="mt-0.5 shrink-0 text-warn" />}
                  <span className="line-clamp-2">{itemText(it)}</span>
                </div>
              ))}
            </div>
          )}</State>
        </Frame>
      );
  }
}

const OPEN_KEY = "strata-widgets-open";

function readOpen(): boolean {
  try {
    const v = localStorage.getItem(OPEN_KEY);
    if (v === "1" || v === "0") return v === "1";
  } catch {
    /* storage unavailable */
  }
  return window.innerWidth >= 1280;
}

/** Whether the widget panel is open (this browser; the top-bar button toggles it). Pinned widgets stay when it is closed. */
export function useWidgetsOpen(): [boolean, (v: boolean) => void] {
  const [open, setOpen] = useState(readOpen);
  useEffect(() => {
    const h = () => setOpen(readOpen());
    window.addEventListener("strata:widgets-open", h);
    return () => window.removeEventListener("strata:widgets-open", h);
  }, []);
  const set = (v: boolean) => {
    try {
      localStorage.setItem(OPEN_KEY, v ? "1" : "0");
    } catch {
      /* storage unavailable */
    }
    window.dispatchEvent(new Event("strata:widgets-open"));
  };
  return [open, set];
}

/** The widgets on the desktop now (all, or the pinned ones while the panel is closed). */
export function useShownWidgets(me: Me): WidgetId[] {
  const prefs = usePrefs();
  const [open] = useWidgetsOpen();
  const ui = useUILevel(me);
  if (!prefs.data) return [];
  return visibleWidgets(installedWidgets(shownWidgets(prefs.data.widgets, me.role === "admin"), ui.notInstalled), prefs.data.widgetOpts, open);
}

function WidgetSlot({ id, me, ov, onCustomize }: { id: WidgetId; me: Me; ov?: Overview; onCustomize: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const live = useInView(ref);
  const prefs = usePrefs();
  const save = useSavePrefs();
  const qc = useQueryClient();
  const { toast } = useUI();
  const [at, setAt] = useState<{ x: number; y: number } | null>(null);
  const opt = prefs.data?.widgetOpts?.[id] ?? {};
  const fail = (e: unknown) => toast(srv((e as Error).message), "error", errorDetail(e));
  const setOpt = (patch: { size?: "m" | "l"; pinned?: boolean }) => save({ widgetOpts: setWidgetOpt(prefs.data?.widgetOpts, id, patch) }).catch(fail);
  const remove = () => {
    const list = shownWidgets(prefs.data?.widgets, me.role === "admin").filter((x) => x !== id);
    save({ widgets: list, widgetOpts: setWidgetOpt(prefs.data?.widgetOpts, id, { size: "m", pinned: false }) }).catch(fail);
  };
  const close = () => setAt(null);
  const large = opt.size === "l";
  // empty:hidden: a widget with nothing to show (the getting-started list once hidden) takes no room.
  return (
    <div ref={ref} className="empty:hidden" data-widget={id} data-size={large ? "l" : "m"}>
      <FrameCtx.Provider value={{ open: setAt, pinned: !!opt.pinned }}>
        <WidgetBody id={id} me={me} ov={ov} live={live} large={large} />
      </FrameCtx.Provider>
      {at && (
        <ContextMenu x={at.x} y={at.y} label={WIDGET_LABELS[id]} onClose={close}>
          <MenuItem role="menuitemradio" aria-checked={!large} icon={<span className="w-[15px] text-center">{!large ? "•" : ""}</span>} onClick={() => { setOpt({ size: "m" }); close(); }}>{tr("Medium")}</MenuItem>
          <MenuItem role="menuitemradio" aria-checked={large} icon={<span className="w-[15px] text-center">{large ? "•" : ""}</span>} onClick={() => { setOpt({ size: "l" }); close(); }}>{tr("Large")}</MenuItem>
          <MenuSeparator />
          <MenuItem icon={opt.pinned ? <PinOff size={15} /> : <Pin size={15} />} onClick={() => { setOpt({ pinned: !opt.pinned }); close(); }}>{opt.pinned ? tr("Unpin") : tr("Pin to the desktop")}</MenuItem>
          <MenuItem icon={<RefreshCw size={15} />} onClick={() => { for (const k of WIDGET_QUERIES[id] ?? []) qc.invalidateQueries({ queryKey: [k] }); close(); }}>{tr("Refresh")}</MenuItem>
          <MenuItem icon={<Pencil size={15} />} onClick={() => { close(); onCustomize(); }}>{tr("Edit widgets…")}</MenuItem>
          <MenuSeparator />
          <MenuItem danger icon={<Trash2 size={15} />} onClick={() => { close(); remove(); }}>{tr("Remove")}</MenuItem>
        </ContextMenu>
      )}
    </div>
  );
}


/** One line about each widget, in the gallery of the edit mode. */
export const WIDGET_DESCRIPTIONS: Record<WidgetId, string> = {
  start: tr("The first steps to set up a new NAS."),
  device: tr("Name, time running, processor, memory, space and temperature."),
  activity: tr("Who is signed in, and from where."),
  photos: tr("The latest pictures added to Photos."),
  status: tr("Whether everything is fine, in one sentence."),
  resources: tr("Processor and memory use, network speed."),
  storage: tr("Space used and free on each volume."),
  apps: tr("How many applications are running."),
  network: tr("Download and upload speed over the last minutes."),
  docker: tr("The containers and whether they run."),
  vms: tr("Virtual machines and LXC containers that are running."),
  ups: tr("Mains power or battery, and the charge left."),
  backups: tr("The result of the last backups."),
  temps: tr("The temperature of each disk."),
  notifications: tr("The problems to look at now."),
};

const CATEGORY_LABELS: Record<WidgetCategory, string> = {
  system: tr("System"),
  storage: tr("Storage and backups"),
  apps: tr("Applications"),
  personal: tr("For me"),
};

/** One docked widget in edit mode: a round "−" badge removes it, it can be dragged or moved with the arrow keys of its handle. */
function EditSlot({ id, index, count, dragging, onDragStart, onDragOver, onDragEnd, onMove, onRemove, children }: {
  id: WidgetId;
  index: number;
  count: number;
  dragging: boolean;
  onDragStart: () => void;
  onDragOver: () => void;
  onDragEnd: () => void;
  onMove: (delta: number) => void;
  onRemove: () => void;
  children: ReactNode;
}) {
  const name = WIDGET_LABELS[id];
  return (
    <div
      draggable
      onDragStart={(e) => { e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", id); onDragStart(); }}
      onDragOver={(e) => { e.preventDefault(); onDragOver(); }}
      onDragEnd={onDragEnd}
      onDrop={(e) => e.preventDefault()}
      data-edit-widget={id}
      className={cx("relative cursor-grab rounded-2xl ring-2 ring-white/50 transition active:cursor-grabbing", dragging && "opacity-50")}
    >
      {/* The card itself does nothing while editing: no click opens its app. */}
      <div className="pointer-events-none select-none" aria-hidden inert>{children}</div>
      <button type="button" onClick={onRemove} aria-label={tr("Remove {0}", name)} title={tr("Remove")}
        className="absolute -left-2 -top-2 z-[1] flex h-6 w-6 items-center justify-center rounded-full bg-danger text-white shadow-md outline-none transition hover:scale-110 focus-visible:ring-2 focus-visible:ring-white">
        <Minus size={15} strokeWidth={3} />
      </button>
      <button type="button" aria-label={tr("Move {0} (arrow keys, place {1} of {2})", name, index + 1, count)} title={tr("Drag to move")}
        onKeyDown={(e) => {
          if (e.key === "ArrowUp" || e.key === "ArrowDown") {
            e.preventDefault();
            onMove(e.key === "ArrowUp" ? -1 : 1);
            const btn = e.currentTarget;
            requestAnimationFrame(() => btn.focus());
          }
        }}
        className="absolute right-2 top-2 z-[1] flex h-7 w-7 items-center justify-center rounded-lg bg-panel/90 text-muted shadow-sm outline-none hover:text-fg focus-visible:ring-2 focus-visible:ring-accent">
        <GripVertical size={15} />
      </button>
    </div>
  );
}

/** The panel on the right of the desktop, below the top bar: open or closed with the top-bar button; pinned widgets always shown.
 *  In edit mode every chosen widget is shown, with its "−" badge, in an order that can be changed. */
export function WidgetPanel({ me, ov, editing, onCustomize }: { me: Me; ov?: Overview; editing: boolean; onCustomize: () => void }) {
  const [open] = useWidgetsOpen();
  const shownNow = useShownWidgets(me);
  const prefs = usePrefs();
  const save = useSavePrefs();
  const { toast } = useUI();
  const admin = me.role === "admin";
  const all = prefs.data ? shownWidgets(prefs.data.widgets, admin) : [];
  // While dragging, the order on screen (saved when the drag ends).
  const [order, setOrder] = useState<WidgetId[] | null>(null);
  const [drag, setDrag] = useState<WidgetId | null>(null);
  const fail = (e: unknown) => toast(srv((e as Error).message), "error", errorDetail(e));
  const saveList = (list: WidgetId[]) => save({ widgets: list }).catch(fail);
  if (editing) {
    const list = order ?? all;
    return (
      <aside aria-label={tr("Widgets (editing)")} data-widget-panel="edit" className="absolute bottom-3 right-3 top-3 z-[8001] w-72 space-y-4 overflow-y-auto px-2 pb-8 pt-2 [scrollbar-width:none]">
        {list.map((id, i) => (
          <EditSlot key={id} id={id} index={i} count={list.length} dragging={drag === id}
            onDragStart={() => { setDrag(id); setOrder(all); }}
            onDragOver={() => { if (drag && drag !== id) setOrder(dropWidget(list, drag, id)); }}
            onDragEnd={() => { if (order && order.join() !== all.join()) saveList(order); setDrag(null); setOrder(null); }}
            onMove={(d) => { const next = moveWidget(all, id, d); if (next !== all) saveList(next); }}
            onRemove={() => save({ widgets: all.filter((x) => x !== id), widgetOpts: setWidgetOpt(prefs.data?.widgetOpts, id, { size: "m", pinned: false }) }).catch(fail)}
          >
            <WidgetSlot id={id} me={me} ov={ov} onCustomize={onCustomize} />
          </EditSlot>
        ))}
        {list.length === 0 && (
          <div className="rounded-2xl border-2 border-dashed border-white/50 bg-black/20 px-4 py-8 text-center text-[13px] text-white [text-shadow:0_1px_2px_rgba(0,0,0,0.6)]">
            {tr("No widgets yet. Add some from the list on the left.")}
          </div>
        )}
      </aside>
    );
  }
  if (shownNow.length === 0) return null;
  return (
    <aside aria-label={tr("Widgets")} className="group/panel absolute bottom-3 right-3 top-3 z-[1] w-72 space-y-3 overflow-y-auto pb-8 [scrollbar-width:none]">
      {shownNow.map((id) => <WidgetSlot key={id} id={id} me={me} ov={ov} onCustomize={onCustomize} />)}
      {open && (
        <button type="button" onClick={onCustomize} className="mx-auto flex items-center gap-1.5 rounded-lg bg-panel/70 px-3 py-1.5 text-[12px] text-fg opacity-0 shadow-sm backdrop-blur transition hover:bg-panel focus-visible:opacity-100 group-hover/panel:opacity-100">
          <Settings2 size={14} /> {" "}{tr("Customize widgets")}
        </button>
      )}
    </aside>
  );
}

/** A live, scaled-down widget in the gallery (refreshes only while it is on screen). */
function Preview({ id, me, ov, large }: { id: WidgetId; me: Me; ov?: Overview; large: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  const live = useInView(ref);
  return (
    <div ref={ref} aria-hidden className="pointer-events-none relative h-[132px] select-none overflow-hidden rounded-xl bg-field/60" inert>
      <div className="absolute left-1/2 top-2 w-72 origin-top -translate-x-1/2 scale-[0.72]">
        <WidgetBody id={id} me={me} ov={ov} live={live} large={large} />
      </div>
      <div className="absolute inset-x-0 bottom-0 h-8 bg-gradient-to-t from-panel to-transparent" />
    </div>
  );
}

/** One entry of the gallery: preview, name, one line, the sizes, and Add (or Added). */
function GalleryEntry({ id, me, ov, docked, size, onAdd, onSize, onRemove }: {
  id: WidgetId;
  me: Me;
  ov?: Overview;
  docked: boolean;
  size: "m" | "l";
  onAdd: (size: "m" | "l") => void;
  onSize: (size: "m" | "l") => void;
  onRemove: () => void;
}) {
  const [pick, setPick] = useState<"m" | "l">(size);
  useEffect(() => setPick(size), [size]);
  const cur = docked ? size : pick;
  const choose = (s: "m" | "l") => (docked ? onSize(s) : setPick(s));
  const seg = (s: "m" | "l", label: string) => (
    <button type="button" role="radio" aria-checked={cur === s} onClick={() => choose(s)}
      className={cx("rounded-md px-2 py-0.5 text-[11.5px] transition", cur === s ? "bg-panel text-fg shadow-sm" : "text-muted hover:text-fg")}>{label}</button>
  );
  return (
    <li className="rounded-xl border border-line bg-panel-2/60 p-2.5" data-gallery-widget={id}>
      <Preview id={id} me={me} ov={ov} large={cur === "l"} />
      <div className="mt-2 flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <div className="truncate text-[13px] font-medium">{WIDGET_LABELS[id]}</div>
          <div className="line-clamp-2 text-[11.5px] text-muted">{WIDGET_DESCRIPTIONS[id]}</div>
        </div>
        {docked ? (
          <button type="button" onClick={onRemove} aria-label={tr("Remove {0}", WIDGET_LABELS[id])} title={tr("Remove")}
            className="flex h-7 shrink-0 items-center gap-1 rounded-full bg-ok/15 px-2.5 text-[12px] font-medium text-ok hover:bg-danger/15 hover:text-danger">
            <Check size={13} /> {" "}{tr("On the desktop")}
          </button>
        ) : (
          <button type="button" onClick={() => onAdd(pick)} aria-label={tr("Add {0}", WIDGET_LABELS[id])}
            className="flex h-7 shrink-0 items-center gap-1 rounded-full bg-accent px-2.5 text-[12px] font-medium text-white hover:opacity-90">
            <Plus size={13} /> {" "}{tr("Add")}
          </button>
        )}
      </div>
      <div role="radiogroup" aria-label={tr("Size of {0}", WIDGET_LABELS[id])} className="mt-2 inline-flex gap-0.5 rounded-lg bg-field p-0.5">
        {seg("m", tr("Medium"))}
        {seg("l", tr("Large"))}
      </div>
    </li>
  );
}

/**
 * The edit mode of the widgets, in place on the desktop: the gallery on the
 * left (grouped, each widget with a live preview, a line about it and its
 * sizes), the chosen widgets on the right with their "−" badges (WidgetPanel
 * with editing). Every change is saved at once; Done (or Esc) leaves.
 */
export function WidgetEditor({ me, ov, onClose }: { me: Me; ov?: Overview; onClose: () => void }) {
  const prefs = usePrefs();
  const save = useSavePrefs();
  const { toast } = useUI();
  const admin = me.role === "admin";
  const list = prefs.data ? shownWidgets(prefs.data.widgets, admin) : [];
  const opts = prefs.data?.widgetOpts;
  const fail = (e: unknown) => toast(srv((e as Error).message), "error", errorDetail(e));
  const done = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !document.querySelector("[role=menu]")) onClose();
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, [onClose]);
  useEffect(() => done.current?.focus(), []);
  const limit = widgetLimit(admin);
  // Not the widgets of the apps uninstalled from the App Center.
  const notInstalled = useUILevel(me).notInstalled;
  const groups = galleryGroups(admin).map((g) => ({ ...g, ids: installedWidgets(g.ids, notInstalled) })).filter((g) => g.ids.length > 0);
  return (
    <section role="region" aria-label={tr("Edit the widgets")} data-widget-editor
      className="card card-raised absolute bottom-3 left-3 top-3 z-[8001] flex w-[360px] max-w-[calc(100%-1.5rem)] flex-col overflow-hidden text-fg max-md:inset-x-3 max-md:top-auto max-md:h-[60%] max-md:w-auto">
      <header className="flex items-center gap-2 border-b border-line px-4 py-3">
        <h2 className="flex-1 text-[14.5px] font-semibold">{tr("Widgets")} <span className="font-normal text-muted tabular-nums" data-widget-count>({list.length}/{limit})</span></h2>
        <button type="button" onClick={() => save({ widgets: shownWidgets(null, admin) }).catch(fail)} className="rounded-md px-2 py-1 text-[12px] text-muted hover:bg-panel-2 hover:text-fg">{tr("Default widgets")}</button>
      </header>
      <p className="px-4 pt-3 text-[12px] text-muted">{tr("Add widgets from this list. On the right, drag them to change their order, or remove them with −.")}</p>
      <div className="min-h-0 flex-1 overflow-y-auto px-3 pb-3">
        {groups.map((g) => (
          <section key={g.category} aria-label={CATEGORY_LABELS[g.category]}>
            <h3 className="px-1 pb-1.5 pt-3 text-[11px] font-semibold uppercase tracking-wider text-muted">{CATEGORY_LABELS[g.category]}</h3>
            <ul className="space-y-2">
              {g.ids.map((id) => (
                <GalleryEntry key={id} id={id} me={me} ov={ov} docked={list.includes(id)} size={opts?.[id]?.size === "l" ? "l" : "m"}
                  onAdd={(size) => save({ widgets: toggleWidget(list, id, true), widgetOpts: setWidgetOpt(opts, id, { size }) }).catch(fail)}
                  onSize={(size) => save({ widgetOpts: setWidgetOpt(opts, id, { size }) }).catch(fail)}
                  onRemove={() => save({ widgets: toggleWidget(list, id, false), widgetOpts: setWidgetOpt(opts, id, { size: "m", pinned: false }) }).catch(fail)} />
              ))}
            </ul>
          </section>
        ))}
      </div>
      <footer className="flex justify-center border-t border-line p-3">
        <button ref={done} type="button" onClick={onClose} className="h-9 rounded-full bg-accent px-8 text-[13px] font-medium text-white shadow-sm outline-none hover:opacity-90 focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2">{tr("Done")}</button>
      </footer>
    </section>
  );
}
