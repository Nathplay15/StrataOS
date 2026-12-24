import { Suspense, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { LayoutGrid, RefreshCw } from "lucide-react";
import type { Me } from "../lib/types";
import { PageBoundary, Select, SideNav, Spinner, Tabs, type SideNavItem } from "../components/ui";
import { hiddenBySimpleMode, type AppDef, type Section } from "./apps";
import { shown, useUILevel } from "../lib/uilevel";
import { tr } from "../lib/i18n";
import { AdvancedBanner } from "../components/AdvancedFeatures";
import { useWM, type Win } from "./wm";

/** Section id of a suite's landing page (AppDef.home). */
export const HOME_SECTION = "home";

/** Body of a window: one page, or a suite: a side menu over the window's
 *  frosted frame (grouped headings, Refresh and the suite's own buttons
 *  pinned at the bottom) and the content inset on the right, with a rounded
 *  corner. A narrow window shows a drop-down list instead of the side menu. */
export function AppContent({ app, win, me }: { app: AppDef; win: Win; me: Me }) {
  const wm = useWM()!;
  const ui = useUILevel(me);
  if (app.component) {
    const C = app.component;
    return (
      <div className="h-full overflow-y-auto bg-bg px-5 py-5">
        {hiddenBySimpleMode(ui, app) && <AdvancedBanner me={me} />}
        <PageBoundary key={app.id}><C me={me} /></PageBoundary>
      </div>
    );
  }
  const sections = app.sections ?? [];
  const home = app.home && (!win.section || win.section === HOME_SECTION);
  const current = home ? undefined : sections.find((s) => s.id === win.section) ?? sections.find((s) => shown(ui, s)) ?? sections[0];
  // Simple mode keeps the advanced sections out of the side menu, but the
  // one opened from a link stays (with a banner saying why).
  const listed = sections.filter((s) => !s.hidden && (s.id === current?.id || shown(ui, s)));
  const items: SideNavItem[] = [
    ...(app.home ? [{ id: HOME_SECTION, label: app.homeLabel ?? tr("Overview"), icon: <LayoutGrid size={16} /> }] : []),
    ...listed.map((s) => ({ id: s.id, label: s.label, icon: s.icon, group: s.group })),
  ];
  const Home = app.home;
  const value = home ? HOME_SECTION : current!.id;
  const go = (id: string) => wm.setSection(app.id, id);
  const Footer = app.sideFooter;
  return (
    <div className="@container h-full">
    <div className="flex h-full flex-col @2xl:flex-row">
      <SideNav
        label={app.title}
        items={items}
        value={value}
        onChange={go}
        footer={<>{Footer && <Footer me={me} />}<RefreshButton /></>}
        className="hidden w-52 shrink-0 overflow-y-auto px-2 pb-2 pt-1 @2xl:flex [&_.side-item:not([aria-current]):hover]:bg-dk-hover"
      />
      <div className="shrink-0 px-3 pb-2 @2xl:hidden">
        <Select aria-label={app.title} value={value} onChange={(e) => go(e.target.value)} className="w-full">
          {sectionOptions(items)}
        </Select>
      </div>
      <div className="min-h-0 min-w-0 flex-1 overflow-y-auto border-t border-line bg-bg px-5 py-5 @2xl:rounded-tl-[12px] @2xl:border-l">
        <Suspense fallback={<Spinner />}>
          {home && Home ? (
            <PageBoundary key={HOME_SECTION}><Home me={me} /></PageBoundary>
          ) : (
            <>
              {hiddenBySimpleMode(ui, app, current!.id) && <AdvancedBanner me={me} />}
              <SectionBody key={current!.id} section={current!} me={me} />
            </>
          )}
        </Suspense>
      </div>
    </div>
    </div>
  );
}

/** A section's page, or its tabs and the current tab's page. */
function SectionBody({ section, me }: { section: Section; me: Me }) {
  const ui = useUILevel(me);
  const tabs = section.tabs?.filter((t) => shown(ui, t)) ?? [];
  const [tab, setTab] = useState(tabs[0]?.id ?? "");
  const cur = tabs.find((t) => t.id === tab) ?? tabs[0];
  const C = cur?.component ?? section.component;
  return (
    <>
      {tabs.length > 0 && <Tabs tabs={tabs.map((t) => ({ id: t.id, label: t.label }))} value={cur!.id} onChange={setTab} />}
      <PageBoundary key={cur?.id ?? section.id}><C me={me} /></PageBoundary>
    </>
  );
}

/** The entries of the side menu as options, grouped like it. */
function sectionOptions(items: SideNavItem[]) {
  const out: { group?: string; items: SideNavItem[] }[] = [];
  for (const it of items) {
    const last = out[out.length - 1];
    if (last && last.group === it.group) last.items.push(it);
    else out.push({ group: it.group, items: [it] });
  }
  const opt = (it: SideNavItem) => <option key={it.id} value={it.id}>{typeof it.label === "string" ? it.label : it.id}</option>;
  return out.map((g, i) => (g.group ? <optgroup key={i} label={g.group}>{g.items.map(opt)}</optgroup> : g.items.map(opt)));
}

/** Pinned at the bottom of the side menu: reloads what the window shows. */
function RefreshButton() {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const refresh = () => {
    setBusy(true);
    qc.invalidateQueries({ type: "active" }).finally(() => setBusy(false));
  };
  return (
    <button type="button" onClick={refresh} disabled={busy} className="side-item flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-left text-[13px] text-muted transition hover:bg-dk-hover hover:text-fg disabled:opacity-60">
      <RefreshCw size={16} className={busy ? "animate-spin" : undefined} />
      {tr("Refresh")}
    </button>
  );
}
