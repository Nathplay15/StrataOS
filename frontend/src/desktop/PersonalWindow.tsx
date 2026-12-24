import { useState, type ReactNode } from "react";
import { Check, Globe, Image as ImageIcon, LayoutPanelLeft, Monitor, Moon, PanelTop, Palette, Sun } from "lucide-react";
import type { Me } from "../lib/types";
import type { AccountDialog } from "../lib/intent";
import { tr, srv } from "../lib/i18n";
import { cx } from "../lib/format";
import { errorDetail } from "../lib/api";
import { usePrefs, useSavePrefs } from "../lib/appearance";
import { useUILevel } from "../lib/uilevel";
import { Button, Modal, SideNav, Switch, useUI } from "../components/ui";
import { useTheme } from "../components/Layout";
import { LangSwitch } from "../components/LangSwitch";
import { StyleChoice, type Style } from "../components/StyleChoice";
import { AdvancedFeaturesCard } from "../components/AdvancedFeatures";
import { WindowOptions } from "../components/Appearance";
import { DEFAULT_WALLPAPER, WALLPAPERS, WALLPAPER_FITS, legacyWallpaper, wallpaperCSS } from "./wallpapers";
import { currentUIMode, defaultUIMode, setUIMode } from "./mode";
import { barShown, type BarItem } from "./topbar";
import { useWidgetsOpen } from "./widgets";

export type PersonalSection = "wallpaper" | "theme" | "topbar" | "widgets" | "language" | "interface";

function Heading({ title, text }: { title: string; text?: string }) {
  return (
    <div className="mb-3">
      <h3 className="text-[14.5px] font-semibold">{title}</h3>
      {text && <p className="mt-0.5 text-[12.5px] text-muted">{text}</p>}
    </div>
  );
}

function Choice({ on, onClick, children, label }: { on: boolean; onClick: () => void; children: ReactNode; label: string }) {
  return (
    <button type="button" aria-pressed={on} onClick={onClick} className={cx("overflow-hidden rounded-[var(--radius-card)] border-2 text-left transition", on ? "border-accent" : "border-line hover:border-accent/50")}>
      {children}
      <div className="flex items-center justify-between gap-2 px-3 py-2 text-[13px] font-medium">{label}{on && <Check size={15} className="text-accent" />}</div>
    </button>
  );
}

/**
 * Me › Personal: how the desktop looks for this account (wallpaper, theme,
 * top bar, widgets, language, desktop or classic interface). Kept on the
 * NAS with the other desktop preferences, except the theme and the
 * language, which this browser keeps.
 */
export function PersonalWindow({ me, open, section = "wallpaper", onSection, onDialog, onWidgets, onClose }: {
  me: Me;
  open: boolean;
  section?: PersonalSection;
  onSection: (s: PersonalSection) => void;
  onDialog: (d: AccountDialog) => void;
  onWidgets: () => void;
  onClose: () => void;
}) {
  const prefs = usePrefs();
  const save = useSavePrefs();
  const { toast } = useUI();
  const [theme, setTheme] = useTheme();
  const [panel, setPanel] = useWidgetsOpen();
  const [style, setStyle] = useState<Style>(() => { const m = currentUIMode(); return m === "auto" ? defaultUIMode() : m; });
  const ui = useUILevel(me);
  const admin = me.role === "admin";
  const p = prefs.data;
  const wall = p?.wallpaper || legacyWallpaper() || DEFAULT_WALLPAPER;
  const fail = (e: unknown) => toast(srv((e as Error).message), "error", errorDetail(e));
  const setBar = (item: BarItem, on: boolean) => save({ bar: { ...(p?.bar ?? {}), [item]: on } }).catch(fail);
  const items = [
    { id: "wallpaper", label: tr("Wallpaper"), icon: <ImageIcon size={16} /> },
    { id: "theme", label: tr("Theme and colour"), icon: <Palette size={16} /> },
    { id: "topbar", label: tr("Top bar"), icon: <PanelTop size={16} /> },
    { id: "widgets", label: tr("Widgets"), icon: <LayoutPanelLeft size={16} /> },
    { id: "language", label: tr("Language"), icon: <Globe size={16} /> },
    { id: "interface", label: tr("Interface"), icon: <Monitor size={16} /> },
  ];
  const tile = "relative h-20 overflow-hidden rounded-xl border-2 transition";
  const bar: { id: BarItem; label: string; hint: string; admin?: boolean }[] = [
    { id: "gauges", label: tr("Resource meters"), hint: tr("Processor, memory and network use. A click opens the Resource Monitor."), admin: true },
    { id: "storage", label: tr("External drives"), hint: tr("Shown while a USB drive is plugged in: open it or back up to it."), admin: true },
    { id: "widgets", label: tr("Widgets button"), hint: tr("Shows or hides the widgets on the right of the desktop.") },
    { id: "player", label: tr("Music player"), hint: tr("The song playing, with play and pause.") },
    { id: "clock", label: tr("Clock"), hint: tr("The time and the date.") },
  ];
  return (
    <Modal open={open} onClose={onClose} title={tr("Personal")} wide="xl">
      <div className="flex min-h-[440px] flex-col gap-4 sm:flex-row" data-personal-window>
        <SideNav items={items} value={section} onChange={(id) => onSection(id as PersonalSection)} label={tr("Personal")} className="shrink-0 sm:w-52" />
        <div className="min-w-0 flex-1">
          {section === "wallpaper" && (
            <section>
              <Heading title={tr("Wallpaper")} text={tr("Shown behind the desktop, for your account on every browser.")} />
              <div className="grid grid-cols-2 gap-3 md:grid-cols-3">
                {Object.entries(WALLPAPERS).map(([id, w]) => (
                  <button key={id} type="button" onClick={() => save({ wallpaper: id }).catch(fail)} className={cx(tile, wall === id ? "border-accent" : "border-transparent hover:border-line")} style={{ background: w.css }} aria-pressed={wall === id}>
                    <span className="absolute inset-x-0 bottom-0 bg-black/45 px-2 py-1 text-left text-[11.5px] text-white">{w.label}</span>
                    {wall === id && <Check size={16} className="absolute right-1.5 top-1.5 rounded-full bg-accent p-0.5 text-white" />}
                  </button>
                ))}
                {p?.customWallpaper ? (
                  <button type="button" onClick={() => save({ wallpaper: "custom" }).catch(fail)} className={cx(tile, wall === "custom" ? "border-accent" : "border-transparent hover:border-line")} style={{ background: wallpaperCSS("custom", p.customWallpaper, p.wallpaperFit) }} aria-pressed={wall === "custom"}>
                    <span className="absolute inset-x-0 bottom-0 bg-black/45 px-2 py-1 text-left text-[11.5px] text-white">{tr("My image")}</span>
                    {wall === "custom" && <Check size={16} className="absolute right-1.5 top-1.5 rounded-full bg-accent p-0.5 text-white" />}
                  </button>
                ) : null}
              </div>
              {wall === "custom" && !!p?.customWallpaper && (
                <div className="mt-4">
                  <div className="mb-1.5 text-[12.5px] font-medium">{tr("How the image fills the screen")}</div>
                  <div className="seg inline-flex gap-1" role="radiogroup" aria-label={tr("How the image fills the screen")}>
                    {WALLPAPER_FITS.map((f) => (
                      <Button key={f.id} size="sm" variant={(p.wallpaperFit ?? "") === f.id ? "primary" : "secondary"} role="radio" aria-checked={(p.wallpaperFit ?? "") === f.id} onClick={() => save({ wallpaperFit: f.id }).catch(fail)}>{f.label}</Button>
                    ))}
                  </div>
                </div>
              )}
              <div className="mt-4"><Button size="sm" icon={<ImageIcon size={14} />} onClick={() => onDialog("appearance")}>{p?.customWallpaper ? tr("Replace my image…") : tr("Use my own image…")}</Button></div>
            </section>
          )}
          {section === "theme" && (
            <section className="space-y-5">
              <div>
                <Heading title={tr("Theme")} text={tr("Kept by this browser.")} />
                <div className="grid max-w-md grid-cols-2 gap-3">
                  <Choice on={theme === "light"} onClick={() => setTheme("light")} label={tr("Light theme")}>
                    <div className="flex h-20 items-center justify-center bg-[#f3f5f9] text-[#0f172a]"><Sun size={22} /></div>
                  </Choice>
                  <Choice on={theme === "dark"} onClick={() => setTheme("dark")} label={tr("Dark theme")}>
                    <div className="flex h-20 items-center justify-center bg-[#121829] text-[#e6e9f2]"><Moon size={22} /></div>
                  </Choice>
                </div>
              </div>
              <div>
                <Heading title={tr("Accent colour")} text={tr("Buttons, links and selections, and the look of the pages on phones.")} />
                <Button size="sm" icon={<Palette size={14} />} onClick={() => onDialog("appearance")}>{tr("Appearance…")}</Button>
              </div>
            </section>
          )}
          {section === "topbar" && (
            <section>
              <Heading title={tr("Top bar")} text={tr("Choose what the bar at the top of the desktop shows. The apps, open windows, tasks, notifications, search and your account are always there.")} />
              <div className="space-y-4">
                {bar.filter((b) => !b.admin || admin).map((b) => (
                  <Switch key={b.id} checked={barShown(p?.bar, b.id)} onChange={(v) => setBar(b.id, v)} label={b.label} hint={b.hint} />
                ))}
              </div>
              <div className="mt-6"><WindowOptions /></div>
            </section>
          )}
          {section === "widgets" && (
            <section className="space-y-4">
              <Heading title={tr("Widgets")} text={tr("Cards on the right of the desktop. Right-click a widget to make it larger, pin it or remove it. A pinned widget stays when the panel is hidden.")} />
              <Switch checked={panel} onChange={setPanel} label={tr("Show the widget panel")} />
              <Button size="sm" icon={<LayoutPanelLeft size={14} />} onClick={() => { onClose(); onWidgets(); }}>{tr("Choose the widgets…")}</Button>
            </section>
          )}
          {section === "language" && (
            <section>
              <Heading title={tr("Language")} text={tr("The page reloads in the chosen language.")} />
              <LangSwitch className="input flex max-w-xs items-center gap-2" />
            </section>
          )}
          {section === "interface" && (
            <section className="space-y-5">
              <div>
                <Heading title={tr("Change style")} text={tr("Desktop or simple, kept for your account on every browser. Phones always use the simple style.")} />
                <StyleChoice value={style} onChange={(s) => { setStyle(s); setUIMode(s); }} />
              </div>
              {admin ? <AdvancedFeaturesCard me={me} /> : (
                <p className="text-[12.5px] text-muted">{ui.level === "advanced" ? tr("Advanced features are shown on this NAS. An administrator chooses this.") : tr("This NAS shows the essentials only. An administrator can show the advanced features.")}</p>
              )}
            </section>
          )}
        </div>
      </div>
    </Modal>
  );
}
