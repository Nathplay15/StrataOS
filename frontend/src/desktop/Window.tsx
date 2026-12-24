import { Suspense, useEffect, useRef, useState, type PointerEvent as RPointerEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { CircleHelp, Maximize2, Minimize2, Minus, X } from "lucide-react";
import { cx } from "../lib/format";
import { Spinner } from "../components/ui";
import { AppIcon, type AppDef } from "./apps";
import { InWindow, TASKBAR, useWM, type Geometry, type Win } from "./wm";
import { lang, tr } from "../lib/i18n";
import { postIntent } from "../lib/intent";
import { helpAnchor } from "./helpTopics";
import { useMergeMaximized, useSolidFrames } from "./windowPrefs";

type Edge = "n" | "s" | "e" | "w" | "ne" | "nw" | "se" | "sw";
const edges: { e: Edge; cls: string; cursor: string }[] = [
  { e: "n", cls: "top-0 left-2 right-2 h-1.5", cursor: "ns-resize" },
  { e: "s", cls: "bottom-0 left-2 right-2 h-1.5", cursor: "ns-resize" },
  { e: "e", cls: "right-0 top-2 bottom-2 w-1.5", cursor: "ew-resize" },
  { e: "w", cls: "left-0 top-2 bottom-2 w-1.5", cursor: "ew-resize" },
  { e: "ne", cls: "right-0 top-0 h-3 w-3", cursor: "nesw-resize" },
  { e: "sw", cls: "left-0 bottom-0 h-3 w-3", cursor: "nesw-resize" },
  { e: "nw", cls: "left-0 top-0 h-3 w-3", cursor: "nwse-resize" },
  { e: "se", cls: "right-0 bottom-0 h-3 w-3", cursor: "nwse-resize" },
];

const GUARD_MS = 400;

/** A desktop window: drag by the title bar, resize from any edge, double-click to maximize.
 *  The title bar: the app's icon and title in the middle, then help ("?")
 *  and the window buttons on the right. The frame is frosted (the wallpaper
 *  shows through the title bar and a suite's side menu), opaque when
 *  transparency is reduced. With "maximised windows join the top bar", a
 *  maximised window has no title bar: its buttons go to the top bar. */
export function Window({ win, app, children }: { win: Win; app: AppDef; children: ReactNode }) {
  const wm = useWM()!;
  const [live, setLive] = useState<Geometry | null>(null); // geometry while dragging/resizing
  const drag = useRef<{ mode: "move" | Edge; sx: number; sy: number; g: Geometry; px: number; py: number } | null>(null);
  const [snap, setSnap] = useState<"max" | "left" | "right" | null>(null);
  const focused = wm.focused === win.app;
  const g = live ?? win;
  const box = useRef<HTMLDivElement>(null);
  const solid = useSolidFrames();
  const merged = useMergeMaximized() && win.maximized;

  // The window brought to the front (taskbar, Ctrl+`, a link) takes the
  // keyboard focus, unless the focus is already inside it.
  useEffect(() => {
    const el = box.current;
    if (focused && el && !el.contains(document.activeElement)) el.focus({ preventScroll: true });
  }, [focused]);

  // Just after opening, the second click of a double-click on a desktop icon
  // (or a launcher entry) would land inside the new window: swallow it.
  const [guard, setGuard] = useState(() => Date.now() - win.openedAt < GUARD_MS);
  useEffect(() => {
    const left = GUARD_MS - (Date.now() - win.openedAt);
    if (left <= 0) return;
    setGuard(true);
    const t = setTimeout(() => setGuard(false), left);
    return () => clearTimeout(t);
  }, [win.openedAt]);

  // Keep windows reachable when the browser window shrinks.
  useEffect(() => {
    const h = () => wm.setGeometry(win.app, {}, false);
    window.addEventListener("resize", h);
    return () => window.removeEventListener("resize", h);
  }, [wm, win.app]);

  const start = (mode: "move" | Edge) => (e: RPointerEvent) => {
    if (e.button !== 0 || win.maximized) return;
    e.preventDefault();
    (e.target as HTMLElement).setPointerCapture(e.pointerId);
    drag.current = { mode, sx: e.clientX, sy: e.clientY, px: e.clientX, py: e.clientY, g: { x: win.x, y: win.y, w: win.w, h: win.h } };
    wm.focus(win.app);
  };
  const move = (e: RPointerEvent) => {
    const d = drag.current;
    if (!d) return;
    const dx = e.clientX - d.sx, dy = e.clientY - d.sy;
    d.px = e.clientX;
    d.py = e.clientY;
    if (d.mode === "move") {
      // Aero-snap preview: top edge maximizes, side edges tile half the screen.
      setSnap(e.clientY <= TASKBAR + 2 ? "max" : e.clientX <= 2 ? "left" : e.clientX >= window.innerWidth - 3 ? "right" : null);
    }
    const n = { ...d.g };
    if (d.mode === "move") {
      n.x = d.g.x + dx;
      n.y = Math.max(0, d.g.y + dy);
    } else {
      if (d.mode.includes("e")) n.w = Math.max(420, d.g.w + dx);
      if (d.mode.includes("s")) n.h = Math.max(280, d.g.h + dy);
      if (d.mode.includes("w")) { n.w = Math.max(420, d.g.w - dx); n.x = d.g.x + d.g.w - n.w; }
      if (d.mode.includes("n")) { n.h = Math.max(280, d.g.h - dy); n.y = Math.max(0, d.g.y + d.g.h - n.h); }
    }
    setLive(n);
  };
  const end = () => {
    const a = wm.area();
    if (drag.current && snap === "max") wm.toggleMaximize(win.app);
    else if (drag.current && snap) wm.setGeometry(win.app, { x: snap === "left" ? 0 : Math.floor(a.w / 2), y: 0, w: Math.ceil(a.w / 2), h: a.h });
    else if (drag.current && live) wm.setGeometry(win.app, live);
    drag.current = null;
    setLive(null);
    setSnap(null);
  };

  const style = win.maximized ? { left: 0, top: 0, width: "100%", height: "100%", zIndex: win.z } : { left: g.x, top: g.y, width: g.w, height: g.h, zIndex: win.z };
  const help = app.id === "help" ? undefined : () => openHelp(wm, win);
  const controls = <WindowControls win={win} help={help} />;

  return (
    <>
    {snap && (
      <div
        className="pointer-events-none absolute rounded-xl border-2 border-accent/70 bg-accent/15 backdrop-blur-sm transition-all"
        style={{ zIndex: win.z, top: 4, bottom: 4, left: snap === "right" ? "50%" : 4, right: snap === "left" ? "50%" : 4 }}
      />
    )}
    <div
      ref={box}
      role="dialog"
      aria-labelledby={`win-title-${win.app}`}
      inert={win.minimized}
      tabIndex={-1}
      data-window={win.app}
      className={cx(
        "win-frame absolute flex flex-col overflow-hidden border text-fg outline-none transition-[box-shadow,opacity,transform] duration-150",
        solid ? "bg-bg-soft dark:bg-panel" : "bg-bg-soft/[0.88] backdrop-blur-2xl backdrop-saturate-150 dark:bg-panel/[0.88]",
        win.maximized ? "rounded-none border-transparent" : "rounded-[12px]",
        focused ? "border-dk-line-strong shadow-[var(--dk-win-shadow)]" : "border-dk-line shadow-[var(--dk-win-shadow-idle)]",
        win.minimized && "pointer-events-none scale-95 opacity-0",
      )}
      style={style}
      onPointerDown={() => !focused && wm.focus(win.app)}
      onPointerMove={move}
      onPointerUp={end}
    >
      {merged ? (
        <span id={`win-title-${win.app}`} className="sr-only">{app.title}</span>
      ) : (
        <header
          className="grid h-10 shrink-0 select-none grid-cols-[1fr_auto_1fr] items-center gap-2 px-2"
          onPointerDown={start("move")}
          onDoubleClick={() => wm.toggleMaximize(win.app)}
        >
          <span />
          <span className={cx("flex min-w-0 items-center justify-center gap-2", !focused && "opacity-60")}>
            <span aria-hidden className="shrink-0"><AppIcon app={app} size={18} /></span>
            <span id={`win-title-${win.app}`} className="truncate text-[13px] font-semibold">{app.title}</span>
          </span>
          <span className="flex justify-end">{controls}</span>
        </header>
      )}
      <div className="relative min-h-0 flex-1">
        <InWindow.Provider value={true}>
          <Suspense fallback={<Spinner />}>{children}</Suspense>
        </InWindow.Provider>
        {/* While dragging, an overlay keeps iframes/terminals from swallowing pointer events. */}
        {live && <div className="absolute inset-0" />}
      </div>
      {guard && <div className="absolute inset-0 z-20 select-none" onPointerDown={(e) => { e.preventDefault(); e.stopPropagation(); }} onDoubleClick={(e) => e.preventDefault()} />}
      {!win.maximized && edges.map((x) => <div key={x.e} className={cx("absolute z-10", x.cls)} style={{ cursor: x.cursor }} onPointerDown={start(x.e)} />)}
    </div>
    {merged && focused && <TopBarControls app={app} win={win}>{controls}</TopBarControls>}
    </>
  );
}

/** Opens Help at the part of the guide about this window (its app, or the
 *  section of a suite shown). */
function openHelp(wm: NonNullable<ReturnType<typeof useWM>>, win: Win) {
  const anchor = helpAnchor(win.app, win.section, lang);
  wm.open("help");
  if (anchor) postIntent({ page: "help", anchor });
}

/** Help, a divider, then minimise, maximise/restore and close. */
function WindowControls({ win, help }: { win: Win; help?: () => void }) {
  const wm = useWM()!;
  return (
    <div role="group" aria-label={tr("Window controls")} className="flex items-center gap-0.5" onPointerDown={(e) => e.stopPropagation()} onDoubleClick={(e) => e.stopPropagation()}>
      {help && (
        <>
          <WinBtn title={tr("Help about this window")} onClick={help}><CircleHelp size={15} /></WinBtn>
          <span aria-hidden className="mx-1 h-4 w-px bg-dk-line-strong" />
        </>
      )}
      <WinBtn title={tr("Collapse")} onClick={() => wm.minimize(win.app)}><Minus size={14} /></WinBtn>
      <WinBtn title={win.maximized ? tr("Restore") : tr("Expand")} onClick={() => wm.toggleMaximize(win.app)}>{win.maximized ? <Minimize2 size={13} /> : <Maximize2 size={13} />}</WinBtn>
      <WinBtn title={tr("Close")} danger onClick={() => wm.close(win.app)}><X size={15} /></WinBtn>
    </div>
  );
}

/** The maximised window in front, at the right end of the top bar: its icon
 *  and title (double-click restores it) and its buttons. */
function TopBarControls({ app, win, children }: { app: AppDef; win: Win; children: ReactNode }) {
  const wm = useWM()!;
  const [bar, setBar] = useState<HTMLElement | null>(null);
  useEffect(() => setBar(document.getElementById("strata-taskbar")), []);
  if (!bar) return null;
  return createPortal(
    <div data-merged-window={win.app} className="ml-1 flex min-w-0 shrink-0 items-center gap-1.5 border-l border-dk-line pl-2">
      <span className="flex min-w-0 select-none items-center gap-1.5" onDoubleClick={() => wm.toggleMaximize(win.app)}>
        <span aria-hidden className="shrink-0"><AppIcon app={app} size={18} /></span>
        <span className="max-w-[12rem] truncate text-[13px] font-semibold">{app.title}</span>
      </span>
      {children}
    </div>,
    bar,
  );
}

function WinBtn({ title, onClick, danger, children }: { title: string; onClick: () => void; danger?: boolean; children: ReactNode }) {
  return (
    <button type="button" title={title} aria-label={title} onClick={onClick} className={cx("flex h-7 w-7 items-center justify-center rounded-[var(--radius-ctl)] text-muted outline-none transition focus-visible:ring-2 focus-visible:ring-accent", danger ? "hover:bg-danger hover:text-white" : "hover:bg-dk-hover hover:text-fg")}>
      {children}
    </button>
  );
}
