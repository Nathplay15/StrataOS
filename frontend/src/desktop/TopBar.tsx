import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { AppWindow, DatabaseBackup, FolderOpen, HardDrive, LayoutGrid, PanelRight, Usb } from "lucide-react";
import { EjectDialog, type EjectTarget } from "../components/EjectDialog";
import { postIntent } from "../lib/intent";
import type { Me, Overview } from "../lib/types";
import { bytes, cx, pct, rate } from "../lib/format";
import { tr, locale } from "../lib/i18n";
import { fetchStats } from "../lib/stats";
import { useDismiss } from "../lib/a11y";
import { usePrefs } from "../lib/appearance";
import { JobsMenu } from "../components/Layout";
import { GlobalSearch } from "../components/GlobalSearch";
import { NotificationCenter } from "../components/NotificationCenter";
import { TaskbarPlayer } from "../components/music/MusicPlayer";
import { AppIcon, appById } from "./apps";
import { TASKBAR, useWM } from "./wm";
import { barShown } from "./topbar";
import { useWidgetsOpen } from "./widgets";
import { MeButton } from "./MeMenu";

// The top bar of the desktop mode, left to right: one pill holding the apps
// button, "show the desktop" and, after a thin line, the open windows (icons
// only, their name in the tooltip), then the
// resource meters, external drives, widgets, tasks, notifications, search,
// an optional clock and the account. Optional items are chosen in
// Personal › Top bar (desktop/topbar.ts). The browser tests rely on
// #strata-taskbar and on its first button opening the apps.

const barBtn = "relative flex h-8 min-w-8 items-center justify-center gap-1.5 rounded-lg px-1.5 text-dk-fg/85 transition hover:bg-dk-hover hover:text-dk-fg";

function BarButton({ label, pressed, onClick, children, className }: { label: string; pressed?: boolean; onClick: () => void; children: ReactNode; className?: string }) {
  return (
    <button type="button" title={label} aria-label={label} aria-pressed={pressed} onClick={onClick} className={cx(barBtn, pressed && "bg-dk-active text-dk-fg", className)}>
      {children}
    </button>
  );
}

/** Minimises every window; pressed again, brings back the ones it hid. */
function useShowDesktop() {
  const wm = useWM()!;
  const hid = useRef<string[]>([]);
  const visible = wm.windows.filter((w) => !w.minimized);
  return () => {
    if (visible.length) {
      hid.current = visible.map((w) => w.app);
      for (const w of visible) wm.minimize(w.app);
    } else {
      for (const app of hid.current) if (wm.windows.some((w) => w.app === app)) wm.focus(app);
      hid.current = [];
    }
  };
}

/** A small level bar of the resource meters. */
function Level({ value, label }: { value: number; label: string }) {
  return (
    <span className="flex items-center gap-1">
      <span className="text-[10px] font-semibold uppercase tracking-wide text-dk-fg/70">{label}</span>
      <span className="relative h-1.5 w-7 overflow-hidden rounded-full bg-dk-active">
        <span className={cx("absolute inset-y-0 left-0 rounded-full", value >= 90 ? "bg-danger" : value >= 70 ? "bg-warn" : "bg-accent")} style={{ width: `${Math.min(100, Math.max(3, value))}%` }} />
      </span>
    </span>
  );
}

/** Processor and memory use with the network speed; opens the Task Manager. */
function ResourceMeters() {
  const wm = useWM()!;
  const visible = useVisible();
  const stats = useQuery({ queryKey: ["stats"], queryFn: fetchStats, refetchInterval: visible ? 5000 : false });
  const last = stats.data?.history.at(-1);
  if (!last) return null;
  const mem = pct(last.memUsed, last.memTotal);
  const text = tr("Processor {0} %, memory {1} %, receiving {2}, sending {3}. Open the Task Manager", last.cpu.toFixed(0), mem.toFixed(0), rate(last.netRx), rate(last.netTx));
  return (
    <button type="button" onClick={() => wm.open("monitor")} title={text} aria-label={text} className={cx(barBtn, "gap-2.5 px-2")} data-bar="gauges">
      <span className="flex flex-col gap-0.5">
        <Level value={last.cpu} label="CPU" />
        <Level value={mem} label="RAM" />
      </span>
      <span className="hidden w-[72px] flex-col text-left text-[10.5px] leading-[13px] tabular-nums text-dk-fg/80 xl:flex">
        <span className="truncate">↓ {rate(last.netRx)}</span>
        <span className="truncate">↑ {rate(last.netTx)}</span>
      </span>
    </button>
  );
}

/** USB drives plugged in: open, back up, manage. Only shown while one is there. */
function ExternalDrives({ ov }: { ov?: Overview }) {
  const wm = useWM()!;
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useDismiss(ref, open, () => setOpen(false));
  const [eject, setEject] = useState<EjectTarget | null>(null);
  // Plugged in and mounted (an ejected or unplugged backup disk is not here).
  const usb = (ov?.volumes ?? []).filter((v) => v.usb && v.health !== "unmounted");
  // The dialog stays mounted when the last drive goes (its "You can unplug it").
  const dialog = <EjectDialog target={eject} onClose={() => setEject(null)} />;
  if (usb.length === 0) return <>{null}{dialog}</>;
  const go = (app: string, section?: string) => {
    setOpen(false);
    wm.open(app, section);
  };
  const filesAt = (dir: string) => {
    postIntent({ page: "files", dir });
    go("files");
  };
  const item = "flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-[12.5px] outline-none hover:bg-field focus-visible:bg-field";
  return (
    <>
      <div className="relative" ref={ref}>
        <BarButton label={tr("External drives ({0})", usb.length)} pressed={open} onClick={() => setOpen(!open)}><Usb size={17} /></BarButton>
        {open && (
          <div role="dialog" aria-label={tr("External drives")} className="card card-raised absolute right-0 top-10 z-[9999] w-72 p-2 text-fg">
            <div className="px-2.5 py-1.5 text-[12px] font-medium text-muted">{tr("External drives")}</div>
            {usb.map((v) => (
              <div key={v.name} className="flex items-start gap-1 rounded-lg px-2.5 py-2" data-topbar-drive={v.name}>
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2 text-[13px] font-medium"><HardDrive size={15} className="shrink-0 text-muted" /> <span className="truncate">{v.name}</span></div>
                  <div className="mb-1 ml-[23px] text-[11.5px] text-muted">{tr("{0} free of {1}", bytes(v.free), bytes(v.total))}</div>
                </div>
                <button type="button" title={tr("Open in Files")} aria-label={tr("Open {0} in Files", v.name)} className="rounded-md p-1.5 text-muted hover:bg-field hover:text-fg" onClick={() => filesAt(v.mountPoint)}><FolderOpen size={15} /></button>
                <button type="button" title={tr("Eject")} aria-label={tr("Eject {0}", v.name)} className="rounded-md p-1.5 text-muted hover:bg-field hover:text-fg" data-eject onClick={() => { setOpen(false); setEject({ mount: v.mountPoint, label: v.name }); }}><Usb size={15} /></button>
              </div>
            ))}
            <div className="border-t border-line pt-1">
              <button type="button" className={item} onClick={() => go("backup")}><DatabaseBackup size={15} /> {tr("Back up to a drive")}</button>
              <button type="button" className={item} onClick={() => go("storage")}><HardDrive size={15} /> {tr("Manage in Storage")}</button>
            </div>
          </div>
        )}
      </div>
      {dialog}
    </>
  );
}

function useVisible() {
  const [v, setV] = useState(!document.hidden);
  useEffect(() => {
    const h = () => setV(!document.hidden);
    document.addEventListener("visibilitychange", h);
    return () => document.removeEventListener("visibilitychange", h);
  }, []);
  return v;
}

function Clock() {
  const [now, setNow] = useState(new Date());
  useEffect(() => {
    const t = setInterval(() => setNow(new Date()), 15000);
    return () => clearInterval(t);
  }, []);
  return (
    <div className="px-1.5 text-right leading-tight text-dk-fg" role="timer" aria-label={now.toLocaleString(locale, { weekday: "long", day: "numeric", month: "long", hour: "2-digit", minute: "2-digit" })}>
      <div className="text-[12.5px] font-medium" aria-hidden>{now.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" })}</div>
      <div className="text-[10px] text-dk-fg/70" aria-hidden>{now.toLocaleDateString(locale, { weekday: "short", day: "numeric", month: "short" })}</div>
    </div>
  );
}

export function TopBar({ me, ov, launcher, onLauncher, hidden }: { me: Me; ov?: Overview; launcher: boolean; onLauncher: () => void; /** Hidden behind the full-screen apps. */ hidden?: boolean }) {
  const wm = useWM()!;
  const prefs = usePrefs();
  const bar = prefs.data?.bar;
  const admin = me.role === "admin";
  const [widgets, setWidgets] = useWidgetsOpen();
  const showDesktop = useShowDesktop();
  const openPage = (p: string) => { if (!wm.openPath(p)) wm.open("overview"); };
  return (
    <nav
      id="strata-taskbar"
      aria-label={tr("Taskbar")}
      aria-hidden={hidden || undefined}
      className={cx("relative z-[9000] flex shrink-0 items-center gap-1 border-b border-dk-line bg-dk-bar px-2 text-dk-fg backdrop-blur-xl [&_button]:outline-none [&_button:focus-visible]:ring-2 [&_button:focus-visible]:ring-accent", hidden && "invisible")}
      style={{ height: TASKBAR }}
    >
      {/* The left pill: the apps (first button: the browser tests click it),
          "show the desktop", then the open windows as icons after a thin line. */}
      <div className="flex min-w-0 items-center gap-0.5 rounded-[10px] bg-dk-hover p-0.5" data-bar="pill">
        <button
          type="button"
          onClick={onLauncher}
          className={cx("flex h-7 w-8 shrink-0 items-center justify-center rounded-lg transition hover:bg-dk-active", launcher && "bg-dk-active")}
          title={tr("Main menu")}
          aria-label={tr("Main menu")}
          aria-haspopup="dialog"
          aria-expanded={launcher}
        >
          <LayoutGrid size={17} />
        </button>
        <button type="button" onClick={showDesktop} title={tr("Show the desktop")} aria-label={tr("Show the desktop")} className="flex h-7 w-8 shrink-0 items-center justify-center rounded-lg transition hover:bg-dk-active">
          <AppWindow size={17} />
        </button>
        {wm.windows.length > 0 && <span className="mx-1 h-4 w-px shrink-0 bg-dk-line-strong" aria-hidden />}
        {wm.windows.length > 0 && (
          <div role="toolbar" aria-label={tr("Open windows")} className="flex min-w-0 items-center gap-0.5 overflow-x-auto [scrollbar-width:none]">
            {wm.windows.map((w) => {
              const a = appById(w.app)!;
              const active = wm.focused === w.app && !w.minimized;
              const name = w.minimized ? tr("{0} (collapsed)", a.title) : a.title;
              return (
                <button key={w.app} type="button" onClick={() => (active ? wm.minimize(w.app) : wm.focus(w.app))} aria-pressed={active} aria-label={name} title={name} data-bar-window={w.app}
                  className={cx("relative flex h-7 w-8 shrink-0 items-center justify-center rounded-lg transition", active ? "bg-dk-active" : "hover:bg-dk-active/60")}>
                  <span className={cx(w.minimized && "opacity-60")}><AppIcon app={a} size={20} /></span>
                  <span aria-hidden className={cx("absolute bottom-0 left-1/2 h-[2.5px] -translate-x-1/2 rounded-full bg-dk-fg/70 transition-all", active ? "w-3" : "w-1")} />
                </button>
              );
            })}
          </div>
        )}
      </div>
      <div className="min-w-0 flex-1" aria-hidden />
      {barShown(bar, "player") && <TaskbarPlayer onOpen={() => wm.open("music")} />}
      {admin && barShown(bar, "gauges") && <ResourceMeters />}
      {admin && barShown(bar, "storage") && <ExternalDrives ov={ov} />}
      {barShown(bar, "widgets") && <BarButton label={widgets ? tr("Hide the widgets") : tr("Show the widgets")} pressed={widgets} onClick={() => setWidgets(!widgets)}><PanelRight size={17} /></BarButton>}
      {/* Tasks and search keep their own menus; only their buttons take the bar's look. */}
      <div className="[&>div>button:first-child]:h-8 [&>div>button:first-child]:px-1.5 [&>div>button:first-child>span:not(.rounded-full)]:hidden [&>div>button:first-child]:text-dk-fg/85 [&>div>button:first-child:hover]:bg-dk-hover [&>div>button:first-child:hover]:text-dk-fg [&>div>div.card]:top-10"><JobsMenu /></div>
      <div className="[&>div>button:first-child]:h-8 [&>div>button:first-child]:w-8"><NotificationCenter me={me} ov={ov} openPage={openPage} tray /></div>
      <div className="[&>button]:!h-8 [&>button]:!w-8 [&>button]:justify-center [&>button]:!bg-transparent [&>button]:!px-0 [&>button]:text-dk-fg/85 [&>button:hover]:!bg-dk-hover [&>button>span]:!hidden [&>button>kbd]:!hidden" title={tr("Search (Ctrl+K)")}>
        <GlobalSearch me={me} dark openPage={openPage} />
      </div>
      {barShown(bar, "clock") && <Clock />}
      <MeButton me={me} />
    </nav>
  );
}
