import { useEffect, useMemo, useState } from "react";
import { MonitorDown, MonitorX, Search, AppWindow, X } from "lucide-react";
import { tr, locale } from "../lib/i18n";
import { MenuItem } from "../components/ui";
import { crumb, visibleMenu } from "../lib/simpleMenu";
import { AppIcon, appForPath, type AppDef } from "./apps";
import { useWM } from "./wm";
import { ContextMenu, menuPoint } from "./ContextMenu";

import { WebAppIcon, type WebApp } from "./WebAppIcon";

export { WebAppIcon, type WebApp };

// Large tiles (an 80 px icon in a cell of about 140 px), so fewer columns.
const ICON = 80;
const tile = "flex w-full flex-col items-center gap-2.5 rounded-3xl px-1 py-3 text-center outline-none transition hover:bg-white/10 focus-visible:bg-white/15 focus-visible:ring-2 focus-visible:ring-white/80";
const label = "line-clamp-2 text-[13.5px] leading-tight text-white [text-shadow:0_1px_2px_rgba(0,0,0,0.6)]";

/**
 * "All apps": a full-screen overlay over the blurred desktop (the top bar is
 * hidden while it is open; Esc, the close button or a click outside the
 * icons closes it), with a search field and every app. In simple mode the six places
 * of the classic menu, as sections (the browser test reads
 * [role=dialog] [data-simple-menu] section h3). Right-click an app to add it
 * to the desktop or remove it from there.
 */
export function Launchpad({ apps, webApps, simple, onDesktop, setOnDesktop, onClose }: {
  apps: AppDef[];
  webApps: WebApp[];
  simple: boolean;
  /** Whether an icon is on the desktop (alone or in a group). */
  onDesktop: (id: string) => boolean;
  setOnDesktop: (id: string, on: boolean) => void;
  onClose: () => void;
}) {
  const wm = useWM()!;
  const [q, setQ] = useState("");
  const [menu, setMenu] = useState<{ id: string; x: number; y: number; open: () => void } | null>(null);
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !menu) onClose();
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, [onClose, menu]);

  const entries = useMemo(() => {
    const out: { app: AppDef; section?: string; label: string; sub?: string }[] = [];
    for (const a of apps) {
      out.push({ app: a, label: a.title });
      for (const s of a.sections ?? []) out.push({ app: a, section: s.id, label: s.label, sub: (simple && crumb(s.path)) || a.title });
    }
    return out;
  }, [apps, simple]);
  // Simple mode: the six places of the classic menu, their entries as icons.
  const places = useMemo(() => {
    if (!simple) return [];
    const paths = new Set(apps.flatMap((a) => (a.sections ? a.sections.map((s) => s.path) : a.path ? [a.path] : [])));
    return visibleMenu((p) => paths.has(p));
  }, [apps, simple]);
  const sorted = useMemo(() => [...apps].sort((a, b) => a.title.localeCompare(b.title, locale)), [apps]);
  const needle = q.trim().toLowerCase();
  const hits = needle ? entries.filter((e) => (e.label + " " + (e.sub ?? "")).toLowerCase().includes(needle)) : [];
  const webHits = needle ? webApps.filter((w) => w.name.toLowerCase().includes(needle)) : webApps;
  const go = (app: string, section?: string) => {
    wm.open(app, section);
    onClose();
  };
  const openWeb = (w: WebApp) => {
    window.open(w.url, "_blank", "noopener");
    onClose();
  };
  const ctx = (id: string, open: () => void) => (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    setMenu({ id, open, ...menuPoint(e) });
  };
  const grid = "grid grid-cols-[repeat(auto-fill,minmax(132px,1fr))] gap-x-4 gap-y-5 max-sm:grid-cols-[repeat(auto-fill,minmax(104px,1fr))]";

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={tr("Main menu")}
      className="launchpad fixed inset-0 z-[9500] overflow-y-auto bg-slate-950/55 px-6 pb-12 pt-10 backdrop-blur-2xl"
      onMouseDown={(e) => e.target === e.currentTarget && onClose()}
      onContextMenu={(e) => e.preventDefault()}
    >
      <button type="button" onClick={onClose} aria-label={tr("Close")} title={tr("Close (Esc)")}
        className="fixed right-5 top-4 flex h-9 w-9 items-center justify-center rounded-full bg-white/15 text-white outline-none transition hover:bg-white/25 focus-visible:ring-2 focus-visible:ring-white/80">
        <X size={18} />
      </button>
      <div className="mx-auto w-full max-w-4xl" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
        <div className="relative mx-auto mb-10 max-w-md">
          <Search size={16} className="absolute left-4 top-1/2 -translate-y-1/2 text-white/70" />
          <input
            autoFocus
            type="search"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== "Enter") return;
              if (hits[0]) go(hits[0].app.id, hits[0].section);
              else if (needle && webHits[0]) openWeb(webHits[0]);
            }}
            placeholder={tr("Search for an app or setting…")}
            aria-label={tr("Search for an app or setting…")}
            className="h-10 w-full rounded-full border border-white/25 bg-white/15 pl-10 pr-4 text-[14px] text-white outline-none placeholder:text-white/60 focus:border-white/60 focus:bg-white/20"
          />
        </div>
        {needle ? (
          <div className={grid}>
            {hits.length + webHits.length === 0 && <div className="col-span-full py-10 text-center text-[13.5px] text-white/75">{tr("No results")}</div>}
            {hits.map((h) => (
              <button key={h.app.id + (h.section ?? "")} type="button" onClick={() => go(h.app.id, h.section)} onContextMenu={h.section ? (e) => e.preventDefault() : ctx(h.app.id, () => go(h.app.id))} className={tile}>
                <AppIcon app={h.app} size={ICON} />
                <span className={label}>{h.label}</span>
                {h.sub && <span className="-mt-1.5 line-clamp-1 text-[11px] text-white/65">{h.sub}</span>}
              </button>
            ))}
            {webHits.map((w) => (
              <button key={w.id} type="button" onClick={() => openWeb(w)} onContextMenu={ctx(w.id, () => openWeb(w))} className={tile} title={tr("{0} (opens in a new tab)", w.name)}>
                <WebAppIcon app={w} size={ICON} />
                <span className={label}>{w.name}</span>
              </button>
            ))}
          </div>
        ) : simple ? (
          <div className="space-y-7" data-simple-menu>
            {places.map((s) => (
              <section key={s.id} aria-label={s.label}>
                <h3 className="mb-2 px-2 text-[12px] font-semibold uppercase tracking-wider text-white/75">{s.label}</h3>
                <div className={grid}>
                  {s.groups.map((g) => {
                    const hit = appForPath(g.paths[0]);
                    return hit && (
                      <button key={g.id} type="button" onClick={() => { wm.openPath(g.paths[0]); onClose(); }} className={tile}>
                        <AppIcon app={hit.app} size={ICON} />
                        <span className={label}>{g.label}</span>
                      </button>
                    );
                  })}
                </div>
              </section>
            ))}
            {webApps.length > 0 && (
              <section aria-label={tr("Installed applications")}>
                <h3 className="mb-2 px-2 text-[12px] font-semibold uppercase tracking-wider text-white/75">{tr("Installed applications")}</h3>
                <div className={grid}>
                  {webApps.map((w) => (
                    <button key={w.id} type="button" onClick={() => openWeb(w)} onContextMenu={ctx(w.id, () => openWeb(w))} className={tile} title={tr("{0} (opens in a new tab)", w.name)}>
                      <WebAppIcon app={w} size={ICON} />
                      <span className={label}>{w.name}</span>
                    </button>
                  ))}
                </div>
              </section>
            )}
          </div>
        ) : (
          <div className={grid}>
            {sorted.map((a) => (
              <button key={a.id} type="button" onClick={() => go(a.id)} onContextMenu={ctx(a.id, () => go(a.id))} className={tile}>
                <AppIcon app={a} size={ICON} />
                <span className={label}>{a.title}</span>
              </button>
            ))}
            {webApps.map((w) => (
              <button key={w.id} type="button" onClick={() => openWeb(w)} onContextMenu={ctx(w.id, () => openWeb(w))} className={tile} title={tr("{0} (opens in a new tab)", w.name)}>
                <WebAppIcon app={w} size={ICON} />
                <span className={label}>{w.name}</span>
              </button>
            ))}
          </div>
        )}
      </div>
      {menu && (
        <ContextMenu x={menu.x} y={menu.y} label={tr("App")} onClose={() => setMenu(null)}>
          <MenuItem icon={<AppWindow size={15} />} onClick={() => { setMenu(null); menu.open(); }}>{tr("Open")}</MenuItem>
          {onDesktop(menu.id) ? (
            <MenuItem icon={<MonitorX size={15} />} onClick={() => { setOnDesktop(menu.id, false); setMenu(null); }}>{tr("Remove from the desktop")}</MenuItem>
          ) : (
            <MenuItem icon={<MonitorDown size={15} />} onClick={() => { setOnDesktop(menu.id, true); setMenu(null); }}>{tr("Add to the desktop")}</MenuItem>
          )}
        </ContextMenu>
      )}
    </div>
  );
}
