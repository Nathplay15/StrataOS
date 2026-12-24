import { Suspense, useState } from "react";
import { LayoutGrid } from "lucide-react";
import type { Me } from "../lib/types";
import { PageBoundary, SideNav, Spinner, Tabs, type SideNavItem } from "../components/ui";
import { hiddenBySimpleMode, type AppDef, type Section } from "./apps";
import { shown, useUILevel } from "../lib/uilevel";
import { tr } from "../lib/i18n";
import { AdvancedBanner } from "../components/AdvancedFeatures";
import { useWM, type Win } from "./wm";

/** Section id of a suite's landing page (AppDef.home). */
export const HOME_SECTION = "home";

/** Body of a window: one page, or a suite with a side menu (DSM-style control panel). */
export function AppContent({ app, win, me }: { app: AppDef; win: Win; me: Me }) {
  const wm = useWM()!;
  const ui = useUILevel(me);
  if (app.component) {
    const C = app.component;
    return (
      <div className="h-full overflow-y-auto px-5 py-5">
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
  return (
    <div className="flex h-full">
      <SideNav items={items} value={home ? HOME_SECTION : current!.id} onChange={(id) => wm.setSection(app.id, id)} className="w-52 shrink-0 overflow-y-auto border-r border-line bg-panel p-2" />
      <div className="min-w-0 flex-1 overflow-y-auto px-5 py-5">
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
