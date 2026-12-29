import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { AppWindow, Eye, FolderMinus, FolderPlus, Image as ImageIcon, LayoutGrid, LayoutPanelLeft, Monitor as MonitorIcon, MonitorX, Pencil, SlidersHorizontal, Ungroup } from "lucide-react";
import logo from "../logo.svg";
import { api, errorDetail } from "../lib/api";
import type { AppStoreData, Me, Overview } from "../lib/types";
import { cx } from "../lib/format";
import { MenuItem, useUI } from "../components/ui";
import { TwoFactorPrompt } from "../components/TwoFactorPrompt";
import { PasswordExpiryNotice } from "../components/PasswordChange";
import { appById, appsFor, type AppDef } from "./apps";
import { AppIcon } from "./AppIcon";
import { DesktopTour } from "../components/DesktopTour";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { AppContent } from "./AppContent";
import { Window } from "./Window";
import { WindowManager, useWM } from "./wm";
import { setUIMode } from "./mode";
import { CELL_H, CELL_W, GRID_PAD, cellAt, gridSize, iconToward, layoutIcons, moveIcon, type Cell, type Direction, type Layout } from "./layout";
import { OpenPath } from "./context";
import { tr, srv } from "../lib/i18n";
import { Splash } from "../components/Splash";
import { WindowSwitcher, useSwitchKey } from "./WindowSwitcher";
import { useAccent, usePrefs, useSavePrefs, type DesktopPrefs } from "../lib/appearance";
import { WidgetEditor, WidgetPanel, useShownWidgets } from "./widgets";
import { DEFAULT_WALLPAPER, legacyWallpaper, wallpaperCSS } from "./wallpapers";
import { familyApps } from "./appdefs/family";
import { addToGroup, desktopEntries, dissolveGroup, groupIdOf, groupKey, groupOf, groupsOrDefault, isGroupKey, makeGroup, nextGroupName, removeFromGroup, renameGroup, type IconGroup } from "./groups";
import { ContextMenu, MenuSeparator, menuPoint } from "./ContextMenu";
import { GroupPopup, GroupTile, RenameGroup, groupName, type Member } from "./IconGroup";
import { Launchpad, WebAppIcon, type WebApp } from "./Launchpad";
import { TopBar } from "./TopBar";
import { MeDialogs, openMeWindow } from "./MeMenu";

/* ---------- Desktop ---------- */

const FAMILY_IDS = familyApps.map((a) => a.id);

/** One cell of the icon grid: fixed size, icon centered, label on two lines at most. */
function DesktopIcon({ id, label, hint, cell, onOpen, onDragEnd, onMenu, tabbable, onFocus, onArrow, target, children }: {
  id: string;
  label: string;
  /** Said by screen readers and shown on hover, not under the icon. */
  hint?: string;
  cell: Cell;
  onOpen: () => void;
  onDragEnd: (x: number, y: number) => void;
  onMenu: (e: React.MouseEvent) => void;
  /** The icon reached by Tab (one per grid; arrows move between them). */
  tabbable: boolean;
  onFocus: () => void;
  onArrow: (d: Direction) => void;
  /** Another icon is dragged over this one: dropping makes a group. */
  target?: boolean;
  children: ReactNode;
}) {
  const drag = useRef<{ x: number; y: number; id: number; moved: boolean } | null>(null);
  const moved = useRef(false); // the click that ends a drag must not open the app
  const [offset, setOffset] = useState<[number, number] | null>(null);
  return (
    <button
      type="button"
      title={hint ?? label}
      aria-label={hint ?? label}
      data-icon={id}
      tabIndex={tabbable ? 0 : -1}
      onFocus={onFocus}
      onContextMenu={(e) => { e.preventDefault(); e.stopPropagation(); onMenu(e); }}
      onKeyDown={(e) => {
        const d = ({ ArrowLeft: "left", ArrowRight: "right", ArrowUp: "up", ArrowDown: "down" } as Record<string, Direction>)[e.key];
        if (d && !e.altKey && !e.ctrlKey && !e.metaKey) {
          e.preventDefault();
          onArrow(d);
        }
      }}
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        drag.current = { x: e.clientX, y: e.clientY, id: e.pointerId, moved: false };
        moved.current = false;
      }}
      onPointerMove={(e) => {
        const d = drag.current;
        if (!d || d.id !== e.pointerId) return;
        const dx = e.clientX - d.x, dy = e.clientY - d.y;
        if (!d.moved && Math.hypot(dx, dy) < 6) return;
        if (!d.moved) (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
        d.moved = true;
        setOffset([dx, dy]);
        window.dispatchEvent(new CustomEvent("strata:icon-drag", { detail: { id, x: e.clientX, y: e.clientY } }));
      }}
      onPointerUp={(e) => {
        const d = drag.current;
        drag.current = null;
        setOffset(null);
        window.dispatchEvent(new CustomEvent("strata:icon-drag", { detail: null }));
        if (d?.moved) {
          moved.current = true;
          onDragEnd(e.clientX, e.clientY);
        }
      }}
      onPointerCancel={() => { drag.current = null; setOffset(null); window.dispatchEvent(new CustomEvent("strata:icon-drag", { detail: null })); }}
      onClick={() => {
        if (moved.current) {
          moved.current = false;
          return;
        }
        onOpen();
      }}
      className={cx(
        "group absolute flex touch-none select-none flex-col items-center rounded-xl px-1 pt-2 text-center outline-none transition-colors hover:bg-white/10 focus-visible:bg-white/20 focus-visible:ring-2 focus-visible:ring-white/80",
        offset && "z-10 bg-white/10",
        target && "bg-white/25 ring-2 ring-white/70",
      )}
      style={{
        left: GRID_PAD + cell[0] * CELL_W, top: GRID_PAD + cell[1] * CELL_H, width: CELL_W - 4, height: CELL_H - 4,
        transform: offset ? `translate(${offset[0]}px, ${offset[1]}px)` : undefined,
      }}
    >
      <div className="flex h-14 w-14 shrink-0 items-center justify-center transition group-hover:scale-105 group-active:scale-95">{children}</div>
      <span className="mt-1.5 line-clamp-2 w-full break-words hyphens-auto text-[12px] leading-[15px] text-white [text-shadow:0_1px_3px_rgba(0,0,0,0.8)]">{label}</span>
    </button>
  );
}

const NO_LAYOUT: Layout = {};
const NO_IDS: string[] = [];

/** Size of an element, followed when it changes. */
function useSize(ref: React.RefObject<HTMLElement | null>) {
  const [size, setSize] = useState({ w: window.innerWidth, h: window.innerHeight - 40 });
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setSize({ w: el.clientWidth, h: el.clientHeight }));
    ro.observe(el);
    return () => ro.disconnect();
  }, [ref]);
  return size;
}

/** The middle of a cell's icon: dropping there makes a group, elsewhere moves the icon. */
function onIconOf(x: number, y: number, c: Cell): boolean {
  const cx0 = GRID_PAD + c[0] * CELL_W + (CELL_W - 4) / 2;
  const cy0 = GRID_PAD + c[1] * CELL_H + 8 + 28;
  return Math.abs(x - cx0) <= 30 && Math.abs(y - cy0) <= 30;
}

type IconMenu = { key: string; x: number; y: number; inGroup?: string };

function DesktopInner({ me }: { me: Me }) {
  const switchKey = useSwitchKey();
  const wm = useWM()!;
  const prefs = usePrefs();
  const savePrefs = useSavePrefs();
  const { toast } = useUI();
  useAccent();
  const wall = prefs.data?.wallpaper || legacyWallpaper() || DEFAULT_WALLPAPER;
  const [editWidgets, setEditWidgets] = useState(false);
  const [launcher, setLauncher] = useState(false);
  const [menu, setMenu] = useState<{ x: number; y: number } | null>(null);
  const [iconMenu, setIconMenu] = useState<IconMenu | null>(null);
  const [openGroup, setOpenGroup] = useState<string | null>(null);
  const [renaming, setRenaming] = useState<string | null>(null);
  const ui = useUILevel(me);
  const apps = useMemo(() => appsFor(ui, me.role === "admin"), [ui, me.role]);
  const ov = useQuery({ queryKey: ["overview"], queryFn: () => api.get<Overview>("/api/system/overview"), refetchInterval: 15000 });
  const store = useQuery({ queryKey: ["apps"], queryFn: () => api.get<AppStoreData>("/api/apps"), enabled: me.role === "admin" });
  const save = (p: Partial<Omit<DesktopPrefs, "customWallpaper">>) => savePrefs(p).catch((e) => toast(srv((e as Error).message), "error", errorDetail(e)));

  // Installed App Center applications get a desktop shortcut to their web interface.
  const webApps: WebApp[] = useMemo(() => {
    const d = store.data;
    if (!d) return [];
    // The published HTTPS domain when the app has one; else its plain-HTTP
    // port (the app port speaks HTTP even when this interface is HTTPS).
    const url = (stack: string, port: string | number) => {
      const e = d.exposure?.[stack];
      // A published app opens on its HTTPS name, even when its status is
      // broken (shown in the App Center): never a silent HTTP fallback.
      return e && e.mode !== "local" && e.url ? e.url : d.urls?.[stack] ?? `http://${location.hostname}:${port}`;
    };
    return [
      ...Object.keys(d.installed).flatMap((id) => {
        const a = d.apps.find((x) => x.id === id);
        const port = d.ports[id];
        return a && port ? [{ id, name: a.name, icon: a.icon, url: url(d.installed[id], port) }] : [];
      }),
      ...(d.custom ?? []).flatMap((c) => (c.webPort ? [{ id: "custom-" + c.stack, name: c.name, icon: c.icon ?? "", url: url(c.stack, c.webPort) }] : [])),
    ];
  }, [store.data]);

  // Groups and icons removed from the desktop (kept on the NAS).
  const groups = useMemo(() => groupsOrDefault(prefs.data?.groups, FAMILY_IDS), [prefs.data?.groups]);
  const hidden = prefs.data?.hidden ?? NO_IDS;
  const allIds = useMemo(() => [...apps.map((a) => a.id), ...webApps.map((w) => w.id)], [apps, webApps]);
  const ids = useMemo(() => desktopEntries(allIds, groups, hidden), [allIds, groups, hidden]);
  const memberOf = useCallback((id: string): Member | undefined => {
    const a = apps.find((x) => x.id === id);
    if (a) return { kind: "app", id, app: a };
    const w = webApps.find((x) => x.id === id);
    return w && { kind: "web", id, app: w };
  }, [apps, webApps]);
  const membersOf = (g: IconGroup) => g.apps.map(memberOf).filter((m): m is Member => !!m);
  const openMember = (m: Member) => (m.kind === "app" ? wm.open(m.id) : window.open(m.app.url, "_blank", "noopener"));

  // Icon positions, saved on the NAS per user (grid coordinates).
  const mainRef = useRef<HTMLElement>(null);
  const size = useSize(mainRef);
  // The widgets keep their place on the right.
  const panel = useShownWidgets(me).length > 0 || editWidgets;
  const { cols, rows } = gridSize(size.w - (panel ? 304 : 0), size.h);
  const saved = prefs.data?.icons ?? NO_LAYOUT;
  const layout = useMemo(() => layoutIcons(ids, saved, cols, rows), [ids, saved, cols, rows]);
  /** The layout to save from a changed one: icons hidden by a smaller screen or by simple mode keep their saved place. */
  const mergeLayout = (next: Layout, gone: string[] = []): Layout => {
    const merged: Layout = {};
    const taken = new Set<string>();
    for (const k of ids) {
      if (gone.includes(k)) continue;
      const changed = next[k] !== layout[k];
      const c = changed || !saved[k] ? next[k] : saved[k];
      if (!c || taken.has(c.join())) continue;
      merged[k] = c;
      taken.add(c.join());
    }
    for (const [k, c] of Object.entries(next)) {
      if (ids.includes(k) || gone.includes(k) || taken.has(c.join())) continue;
      merged[k] = c;
      taken.add(c.join());
    }
    for (const [k, c] of Object.entries(saved)) {
      if (merged[k] || ids.includes(k) || gone.includes(k) || taken.has(c.join())) continue;
      merged[k] = c;
      taken.add(c.join());
    }
    return merged;
  };
  const keyAt = (c: Cell) => Object.keys(layout).find((k) => layout[k][0] === c[0] && layout[k][1] === c[1]);
  const pointIn = (x: number, y: number) => {
    const r = mainRef.current?.getBoundingClientRect();
    return r ? { x: x - r.left, y: y - r.top } : null;
  };
  /** The icon a dragged one would join (dropped on the middle of another icon). */
  const joinTarget = (id: string, x: number, y: number): string | undefined => {
    const p = pointIn(x, y);
    if (!p || isGroupKey(id)) return undefined;
    const to = cellAt(p.x, p.y, cols, rows);
    const other = keyAt(to);
    return other && other !== id && onIconOf(p.x, p.y, to) ? other : undefined;
  };
  const drop = (id: string, x: number, y: number) => {
    const p = pointIn(x, y);
    if (!p || !prefs.data) return;
    const to = cellAt(p.x, p.y, cols, rows);
    const other = joinTarget(id, x, y);
    if (other) {
      if (isGroupKey(other)) {
        save({ groups: addToGroup(groups, groupIdOf(other), id), icons: mergeLayout(layout, [id]) });
      } else {
        const made = makeGroup(groups, other, id, nextGroupName(groups, tr("Group"), groupName));
        save({ groups: made.groups, icons: mergeLayout({ ...layout, [groupKey(made.id)]: layout[other] }, [id, other]) });
      }
      return;
    }
    save({ icons: mergeLayout(moveIcon(layout, id, to)) });
  };
  // Highlight of the icon a dragged one would join.
  const [hover, setHover] = useState<string | undefined>();
  const joinRef = useRef(joinTarget);
  joinRef.current = joinTarget;
  useEffect(() => {
    const h = (e: Event) => {
      const d = (e as CustomEvent<{ id: string; x: number; y: number } | null>).detail;
      setHover(d ? joinRef.current(d.id, d.x, d.y) : undefined);
    };
    window.addEventListener("strata:icon-drag", h);
    return () => window.removeEventListener("strata:icon-drag", h);
  }, []);

  // Removing from the desktop, and back (the launcher's menu).
  const onDesktop = (id: string) => !!groupOf(groups, id) || !hidden.includes(id);
  const setOnDesktop = (id: string, on: boolean) => {
    if (on) save({ hidden: hidden.filter((x) => x !== id) });
    else save({ hidden: [...hidden.filter((x) => x !== id), id], groups: removeFromGroup(groups, id) });
  };

  // Keyboard: one icon takes the Tab stop, the arrows move between icons.
  const [current, setCurrent] = useState<string | null>(null);
  const tabStop = current && layout[current] ? current : ids[0];
  const focusIcon = (id: string) => mainRef.current?.querySelector<HTMLElement>(`[data-icon="${CSS.escape(id)}"]`)?.focus();
  const iconProps = (id: string) => ({
    id,
    cell: layout[id] ?? ([0, 0] as Cell),
    onDragEnd: (x: number, y: number) => drop(id, x, y),
    onMenu: (e: React.MouseEvent) => { setMenu(null); setIconMenu({ key: id, ...menuPoint(e) }); },
    tabbable: id === tabStop,
    onFocus: () => setCurrent(id),
    onArrow: (d: Direction) => { const to = iconToward(layout, id, d); if (to) focusIcon(to); },
    target: hover === id,
  });

  // Desktop shortcuts: Alt+Shift+T the taskbar, Alt+Shift+D the icons,
  // Shift+F10 or the context menu key on the desktop opens its menu.
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (e.altKey && e.shiftKey && !e.ctrlKey && !e.metaKey && (e.code === "KeyT" || e.code === "KeyD")) {
        e.preventDefault();
        if (e.code === "KeyT") document.querySelector<HTMLElement>("#strata-taskbar button")?.focus();
        else if (tabStop) focusIcon(tabStop);
      }
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  });

  const closeLauncher = useCallback(() => setLauncher(false), []);
  // The widget edit mode, in place: the launcher and the menus close.
  const openWidgetEditor = useCallback(() => { setLauncher(false); setMenu(null); setEditWidgets(true); }, []);
  const closeWidgetEditor = useCallback(() => setEditWidgets(false), []);
  const closeGroup = useCallback(() => setOpenGroup(null), []);
  const shownGroup = openGroup ? groups.find((g) => g.id === openGroup) : undefined;
  const menuGroup = iconMenu && isGroupKey(iconMenu.key) ? groups.find((g) => g.id === groupIdOf(iconMenu.key)) : undefined;
  const otherGroups = iconMenu && !isGroupKey(iconMenu.key) ? groups.filter((g) => g.id !== iconMenu.inGroup) : [];
  const closeIconMenu = () => setIconMenu(null);

  return (
    <div className="fixed inset-0 flex flex-col overflow-hidden" style={{ background: wallpaperCSS(wall, prefs.data?.customWallpaper, prefs.data?.wallpaperFit) }} onContextMenu={(e) => {
      e.preventDefault();
      setIconMenu(null);
      setMenu(menuPoint(e));
    }}>
      <TopBar me={me} ov={ov.data} launcher={launcher} hidden={launcher} onLauncher={() => setLauncher(!launcher)} />
      <main ref={mainRef} className="relative flex-1" onMouseDown={() => setMenu(null)}>
        {/* Icons wait for the saved layout, so they do not jump once it arrives. */}
        <div role="group" aria-label={tr("Desktop icons")} aria-describedby="strata-desktop-keys" className={cx("absolute inset-0", prefs.isLoading && "invisible")}>
          <p id="strata-desktop-keys" className="sr-only">{tr("Arrow keys move between the icons, Enter opens. Alt+Shift+T goes to the taskbar, Ctrl+{0} switches between windows.", switchKey)}</p>
          {ids.map((key) => {
            if (isGroupKey(key)) {
              const g = groups.find((x) => x.id === groupIdOf(key));
              if (!g) return null;
              const members = membersOf(g);
              return (
                <DesktopIcon key={key} label={groupName(g)} hint={tr("{0} (group of {1} apps)", groupName(g), members.length)} onOpen={() => setOpenGroup(g.id)} {...iconProps(key)}>
                  <GroupTile members={members} />
                </DesktopIcon>
              );
            }
            const m = memberOf(key);
            if (!m) return null;
            return m.kind === "app" ? (
              <DesktopIcon key={key} label={m.app.title} onOpen={() => wm.open(m.id)} {...iconProps(key)}>
                <AppIcon app={m.app} size={56} />
              </DesktopIcon>
            ) : (
              <DesktopIcon key={key} label={m.app.name} hint={tr("{0} (opens in a new tab)", m.app.name)} onOpen={() => openMember(m)} {...iconProps(key)}>
                <WebAppIcon app={m.app} />
              </DesktopIcon>
            );
          })}
        </div>
        <WidgetPanel me={me} ov={ov.data} editing={editWidgets} onCustomize={openWidgetEditor} />
        {editWidgets && (
          <>
            {/* The windows step back while the widgets are edited. */}
            <div aria-hidden className="absolute inset-0 z-[8000] bg-black/30 backdrop-blur-[2px]" />
            <WidgetEditor me={me} ov={ov.data} onClose={closeWidgetEditor} />
          </>
        )}
        {shownGroup && (
          <GroupPopup group={shownGroup} members={membersOf(shownGroup)} onClose={closeGroup} onRename={() => setRenaming(shownGroup.id)}
            onOpen={(m) => { setOpenGroup(null); openMember(m); }}
            onItemMenu={(m, e) => setIconMenu({ key: m.id, inGroup: shownGroup.id, ...menuPoint(e) })} />
        )}
        {wm.windows.map((w) => {
          const a = appById(w.app);
          return a ? <Window key={w.app} win={w} app={a}><AppContent app={a} win={w} me={me} /></Window> : null;
        })}
        <div className="pointer-events-none absolute bottom-3 left-1/2 flex -translate-x-1/2 items-center gap-2 text-[11px] text-white/40">
          <img src={logo} alt="" className="h-4 w-4 opacity-60" /> StrataOS
        </div>
      </main>
      {launcher && <Launchpad apps={apps} webApps={webApps} simple={simpleMode(ui)} onDesktop={onDesktop} setOnDesktop={setOnDesktop} onClose={closeLauncher} />}
      {menu && (
        <ContextMenu x={menu.x} y={menu.y} label={tr("Desktop")} onClose={() => setMenu(null)}>
          <MenuItem icon={<ImageIcon size={15} />} onClick={() => { setMenu(null); openMeWindow({ kind: "personal", section: "wallpaper" }); }}>{tr("Change the wallpaper…")}</MenuItem>
          <MenuItem icon={<LayoutPanelLeft size={15} />} onClick={() => { setMenu(null); openWidgetEditor(); }}>{tr("Customize widgets")}</MenuItem>
          <MenuItem icon={<LayoutGrid size={15} />} onClick={() => { setMenu(null); save({ icons: {} }); }}>{tr("Rearrange icons")}</MenuItem>
          {hidden.length > 0 && <MenuItem icon={<Eye size={15} />} onClick={() => { setMenu(null); save({ hidden: [] }); }}>{tr("Show the removed icons ({0})", hidden.length)}</MenuItem>}
          <MenuSeparator />
          <MenuItem icon={<SlidersHorizontal size={15} />} onClick={() => { setMenu(null); openMeWindow({ kind: "personal" }); }}>{tr("Personal…")}</MenuItem>
          <MenuItem icon={<MonitorIcon size={15} />} onClick={() => setUIMode("classic")}>{tr("Classic interface")}</MenuItem>
        </ContextMenu>
      )}
      {iconMenu && (
        <ContextMenu x={iconMenu.x} y={iconMenu.y} label={tr("Icon")} onClose={closeIconMenu}>
          {menuGroup ? (
            <>
              <MenuItem icon={<AppWindow size={15} />} onClick={() => { closeIconMenu(); setOpenGroup(menuGroup.id); }}>{tr("Open")}</MenuItem>
              <MenuItem icon={<Pencil size={15} />} onClick={() => { closeIconMenu(); setRenaming(menuGroup.id); }}>{tr("Rename")}</MenuItem>
              <MenuSeparator />
              <MenuItem icon={<Ungroup size={15} />} onClick={() => { closeIconMenu(); save({ groups: dissolveGroup(groups, menuGroup.id), icons: mergeLayout(layout, [groupKey(menuGroup.id)]) }); }}>{tr("Ungroup")}</MenuItem>
            </>
          ) : (
            <>
              <MenuItem icon={<AppWindow size={15} />} onClick={() => { closeIconMenu(); const m = memberOf(iconMenu.key); if (m) { setOpenGroup(null); openMember(m); } }}>{tr("Open")}</MenuItem>
              {otherGroups.map((g) => (
                <MenuItem key={g.id} icon={<FolderPlus size={15} />} onClick={() => { closeIconMenu(); save({ groups: addToGroup(groups, g.id, iconMenu.key), icons: mergeLayout(layout, [iconMenu.key]) }); }}>{tr("Move to “{0}”", groupName(g))}</MenuItem>
              ))}
              {iconMenu.inGroup && <MenuItem icon={<FolderMinus size={15} />} onClick={() => { closeIconMenu(); save({ groups: removeFromGroup(groups, iconMenu.key) }); }}>{tr("Take out of the group")}</MenuItem>}
              <MenuSeparator />
              <MenuItem icon={<MonitorX size={15} />} onClick={() => { closeIconMenu(); setOnDesktop(iconMenu.key, false); }}>{tr("Remove from the desktop")}</MenuItem>
            </>
          )}
        </ContextMenu>
      )}
      {renaming && groups.find((g) => g.id === renaming) && (
        <RenameGroup group={groups.find((g) => g.id === renaming)!} onClose={() => setRenaming(null)} onSave={(name) => {
          const g = groups.find((x) => x.id === renaming)!;
          // The default name stays the default (translated in every language).
          const n = name.trim() === groupName({ ...g, name: "" }) ? "" : name;
          save({ groups: renameGroup(groups, renaming, n) });
          setRenaming(null);
        }} />
      )}
      <MeDialogs me={me} onWidgets={openWidgetEditor} />
      <WindowSwitcher />
      <DesktopTour />
      {prefs.isLoading && <Splash />}
    </div>
  );
}

function WithOpenPath({ children }: { children: ReactNode }) {
  const wm = useWM()!;
  return <OpenPath.Provider value={wm.openPath}>{children}</OpenPath.Provider>;
}

export function Desktop({ me }: { me: Me }) {
  const allowed = useCallback((a: AppDef) => !a.admin || me.role === "admin", [me.role]);
  return (
    <WindowManager allowed={allowed}>
      <WithOpenPath>
        <DesktopInner me={me} />
        <TwoFactorPrompt me={me} />
        <PasswordExpiryNotice me={me} />
      </WithOpenPath>
    </WindowManager>
  );
}
