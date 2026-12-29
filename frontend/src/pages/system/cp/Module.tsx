import { Suspense, useEffect, useState, type ComponentType, type ReactNode } from "react";
import type { Me, Settings } from "../../../lib/types";
import { tr } from "../../../lib/i18n";
import { recentReveal } from "../../../lib/intent";
import { shown, useUILevel, type Leveled } from "../../../lib/uilevel";
import { AdvancedBanner } from "../../../components/AdvancedFeatures";
import { Button, ErrorBox, PageBoundary, PageHeader, Spinner, Tabs } from "../../../components/ui";
import { useSettingsForm, type SetSetting } from "../Settings";
import { placeOfCard } from "./places";
import { doneTab, wantedTab } from "./tabs";

export { requestTab } from "./tabs";

// A Control Panel module: tabs across the top (each one a page or a group
// of settings cards) and, for the settings forms, an Apply bar at the
// bottom. Works in a desktop window and as a classic page.

export interface CpTab extends Leveled {
  id: string;
  label: string;
  component: ComponentType<{ me: Me }>;
}

export function CpModule({ id, title, icon, tabs, me }: { id: string; title: string; icon?: ReactNode; tabs: CpTab[]; me: Me }) {
  const ui = useUILevel(me);
  const [tab, setTab] = useState(() => wantedTab(id, recentReveal()) ?? tabs.find((t) => shown(ui, t))?.id ?? tabs[0].id);
  useEffect(() => {
    doneTab(id);
    const onTab = (e: Event) => { if ((e as CustomEvent<string>).detail === id) { const t = wantedTab(id); doneTab(id); if (t) setTab(t); } };
    const onReveal = (e: Event) => { const p = placeOfCard((e as CustomEvent<string>).detail); if (p?.module === id && p.tab) setTab(p.tab); };
    window.addEventListener("strata:cp-tab", onTab);
    window.addEventListener("strata:reveal", onReveal);
    return () => { window.removeEventListener("strata:cp-tab", onTab); window.removeEventListener("strata:reveal", onReveal); };
  }, [id]);
  const cur = tabs.find((t) => t.id === tab) ?? tabs[0];
  // Simple mode lists the tabs of the essentials; a module made only of
  // advanced tabs (opened from a link) shows them all, and the tab
  // opened from a link stays.
  const anyShown = tabs.some((t) => shown(ui, t));
  const listed = tabs.filter((t) => t.id === cur.id || shown(ui, t) || !anyShown);
  const C = cur.component;
  return (
    <div data-cp-module={id}>
      {listed.length > 1
        ? <Tabs tabs={listed.map((t) => ({ id: t.id, label: t.label }))} value={cur.id} onChange={setTab} />
        : tabs.length === 1 && <PageHeader title={title} icon={icon} />}
      {anyShown && !shown(ui, cur) && <AdvancedBanner me={me} />}
      <Suspense fallback={<Spinner />}>
        <PageBoundary key={cur.id}><C me={me} /></PageBoundary>
      </Suspense>
    </div>
  );
}

/** Cards laid out as on the Settings page. */
export function CardGrid({ children }: { children: ReactNode }) {
  return <div className="@container"><div className="grid gap-5 @4xl:grid-cols-2">{children}</div></div>;
}

export type SettingsForm = { s: Settings; set: SetSetting; setS: (s: Settings) => void; saved?: Settings };

/** Cards that edit the NAS settings form, then the help blocks of the page
 *  (What it does, How to use it), with an Apply bar at the bottom (Cancel
 *  puts back the saved values). */
export function SettingsFormCards({ children, help }: { children: (f: SettingsForm) => ReactNode; help?: (f: SettingsForm) => ReactNode }) {
  const f = useSettingsForm();
  if (f.isLoading || !f.s) return <><ErrorBox error={f.error} /><Spinner /></>;
  const form = { s: f.s, set: f.set, setS: f.setS, saved: f.data };
  return (
    <>
      <ErrorBox error={f.error} />
      <CardGrid>{children(form)}</CardGrid>
      {help?.(form)}
      <ApplyBar dirty={f.dirty} busy={f.save.isPending} onApply={() => f.save.mutate()} onCancel={() => f.data && f.setS(f.data)} />
    </>
  );
}

/** Sticky footer of a settings form, at the bottom right of every
 *  Control Panel tab that edits settings: Apply, and Cancel (which puts
 *  back the saved values) once something changed. */
export function ApplyBar({ dirty, busy, onApply, onCancel }: { dirty: boolean; busy?: boolean; onApply: () => void; onCancel?: () => void }) {
  return (
    <div data-apply-bar className="sticky bottom-0 z-10 mt-5 flex items-center justify-end gap-2 rounded-[var(--radius-card)] border border-line bg-panel px-4 py-3 shadow-[var(--shadow)]">
      {dirty && <span className="mr-auto text-[12.5px] text-muted">{tr("Unsaved changes")}</span>}
      {onCancel && dirty && <Button disabled={busy} onClick={onCancel}>{tr("Cancel")}</Button>}
      <Button variant="primary" disabled={!dirty} loading={busy} onClick={onApply}>{tr("Apply")}</Button>
    </div>
  );
}
