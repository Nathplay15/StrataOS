import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { InWindow } from "../../desktop/context";
import { PageHeader, SideNav, Tabs, type SideNavItem } from "../../components/ui";
import { cx } from "../../lib/format";

// Building blocks of the system modules of the new layout (Network, Security,
// Hardware & power, Remote access) and of the system apps with a side menu
// (Task Manager, Antivirus, Logs, TV & HDMI).
//
// A module page is a header and tabs across the top; each tab is a page that
// also works alone at its own route (Guard, UPS, Energy…). Inside a module
// tab, such a page drops its big header and keeps its subtitle and buttons
// (SubHead), so the module does not show two titles.

/** True when the page is shown as a tab of a module page. */
const Embedded = createContext(false);

/** For a module built elsewhere (the Control Panel's tabs): wrap a page of
 *  this folder in it, and the page drops its big header (SubHead). */
export function InModuleTab({ children }: { children: ReactNode }) {
  return <Embedded.Provider value>{children}</Embedded.Provider>;
}

/** The header of a page that can also be a module tab. */
export function SubHead({ title, subtitle, icon, actions }: { title: string; subtitle?: string; icon?: ReactNode; actions?: ReactNode }) {
  if (!useContext(Embedded)) return <PageHeader title={title} subtitle={subtitle} icon={icon} actions={actions} />;
  if (!subtitle && !actions) return null;
  return (
    <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
      {subtitle ? <p className="text-muted text-[12.5px]">{subtitle}</p> : <span />}
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

/** A tab of a module, or an entry of an app's side menu. */
export interface ModuleTab {
  id: string;
  label: string;
  icon?: ReactNode;
  /** Heading in the side menu (apps only). */
  group?: string;
  /** go opens another tab or entry of the same page. */
  render: (go: (id: string) => void) => ReactNode;
}

/** The current tab, read from the address (#firewall…) so links can point at
 *  a tab. Outside a desktop window the address follows the tab; inside one it
 *  is left alone (the desktop's address is shared by every window). */
export function useHashTab(ids: string[], first: string): [string, (id: string) => void] {
  const inWindow = useContext(InWindow);
  const fromHash = () => {
    const h = location.hash.slice(1);
    return ids.includes(h) ? h : first;
  };
  const [tab, setTab] = useState(fromHash);
  const key = ids.join(" ");
  useEffect(() => {
    if (inWindow) return;
    const f = () => {
      const h = location.hash.slice(1);
      if (key.split(" ").includes(h)) setTab(h);
    };
    addEventListener("hashchange", f);
    return () => removeEventListener("hashchange", f);
  }, [inWindow, key]);
  // A tab that disappears (GPU unplugged, simple mode) falls back to the first.
  const cur = ids.includes(tab) ? tab : first;
  return [cur, (id) => {
    if (!inWindow) history.replaceState(null, "", id === first ? location.pathname + location.search : `#${id}`);
    setTab(id);
  }];
}

/** A module: header, tabs across the top, the current tab. */
export function ModulePage({ title, subtitle, icon, actions, tabs, before }: { title: string; subtitle?: string; icon?: ReactNode; actions?: ReactNode; tabs: ModuleTab[]; before?: ReactNode }) {
  const [tab, setTab] = useHashTab(tabs.map((t) => t.id), tabs[0].id);
  const cur = tabs.find((t) => t.id === tab) ?? tabs[0];
  return (
    <div data-module={title}>
      <PageHeader title={title} subtitle={subtitle} icon={icon} actions={actions} />
      {before}
      {tabs.length > 1 && <Tabs tabs={tabs.map((t) => ({ id: t.id, label: t.label }))} value={cur.id} onChange={setTab} />}
      <Embedded.Provider value>
        <div key={cur.id}>{cur.render(setTab)}</div>
      </Embedded.Provider>
    </div>
  );
}

/** An app with a side menu inside its page (Task Manager, Antivirus, Logs,
 *  TV & HDMI). Wide: the menu on the left. Narrow (phone, small window): the
 *  entries become tabs across the top. */
export function SideMenuApp({ title, subtitle, icon, actions, items, footer, label }: { title: string; subtitle?: string; icon?: ReactNode; actions?: ReactNode; items: ModuleTab[]; footer?: ReactNode; label: string }) {
  const [cur, setCur] = useHashTab(items.map((t) => t.id), items[0].id);
  const item = items.find((t) => t.id === cur) ?? items[0];
  const nav: SideNavItem[] = items.map((t) => ({ id: t.id, label: t.label, icon: t.icon, group: t.group }));
  return (
    <div className="@container" data-side-app={label}>
      <PageHeader title={title} subtitle={subtitle} icon={icon} actions={actions} />
      <div className="@2xl:hidden"><Tabs tabs={items.map((t) => ({ id: t.id, label: t.label }))} value={item.id} onChange={setCur} /></div>
      <div className="flex items-start gap-5">
        <SideNav label={label} items={nav} value={item.id} onChange={setCur} footer={footer}
          className={cx("card sticky top-0 hidden w-52 shrink-0 p-2 @2xl:flex")} />
        <div className="min-w-0 flex-1">
          <Embedded.Provider value>
            <div key={item.id}>{item.render(setCur)}</div>
          </Embedded.Provider>
        </div>
      </div>
    </div>
  );
}

/** A small figure tile (Task Manager, Antivirus overview). */
export function Tile({ label, value, sub, icon, tone }: { label: string; value: ReactNode; sub?: ReactNode; icon?: ReactNode; tone?: "ok" | "warn" | "danger" }) {
  return (
    <div className="rounded-[var(--radius-card)] bg-panel-2 p-3.5">
      <div className="flex items-center gap-2 text-[12px] text-muted">{icon}{label}</div>
      <div className={cx("mt-1 text-[20px] font-semibold tabular-nums", tone === "ok" && "text-ok", tone === "warn" && "text-warn", tone === "danger" && "text-danger")}>{value}</div>
      {sub && <div className="text-[11.5px] text-muted">{sub}</div>}
    </div>
  );
}
