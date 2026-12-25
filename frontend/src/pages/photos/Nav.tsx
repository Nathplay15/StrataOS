import type { ReactNode } from "react";
import { BookImage, Copy, Folder, Heart, History, Images, RefreshCcw, Settings, Sparkles, Users } from "lucide-react";
import { cx } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { SideNav } from "../../components/ui";
import { MobileTabs, useIsPhone } from "../../components/mobile/MobileTabs";

// The navigation of Photos: a side menu on a wide window, a tab bar at the
// bottom on a phone (or a narrow window), with chips for the sections that
// share a tab. The tab bar is local to Photos until the shared mobile tab
// bar of the new layout lands (B10 `MobileTabs`).

export type SectionId = "timeline" | "favorites" | "folders" | "people" | "memories" | "albums" | "shared" | "dupes" | "settings";

type Sec = { id: SectionId; label: string; icon: ReactNode; badge?: number };

export function sectionList(unread: number): Sec[] {
  return [
    { id: "timeline", label: tr("Timeline"), icon: <Images size={16} /> },
    { id: "favorites", label: tr("Favourites"), icon: <Heart size={16} /> },
    { id: "folders", label: tr("Folders"), icon: <Folder size={16} /> },
    { id: "people", label: tr("People & things"), icon: <Sparkles size={16} /> },
    { id: "memories", label: tr("Memories"), icon: <History size={16} /> },
    { id: "albums", label: tr("Albums"), icon: <BookImage size={16} /> },
    { id: "shared", label: tr("Shared"), icon: <Users size={16} />, badge: unread },
    { id: "dupes", label: tr("Duplicates"), icon: <Copy size={16} /> },
  ];
}

/** The phone tabs and the sections each one holds (first = where it opens). */
const TABS: { id: string; label: () => string; icon: ReactNode; sections: SectionId[] }[] = [
  { id: "timeline", label: () => tr("Timeline"), icon: <Images size={20} />, sections: ["timeline"] },
  { id: "browse", label: () => tr("Browse"), icon: <Sparkles size={20} />, sections: ["people", "folders", "memories", "dupes"] },
  { id: "albums", label: () => tr("Albums"), icon: <BookImage size={20} />, sections: ["albums", "favorites", "shared"] },
  { id: "settings", label: () => tr("Settings"), icon: <Settings size={20} />, sections: ["settings"] },
];

const tabOf = (s: SectionId) => TABS.find((t) => t.sections.includes(s)) ?? TABS[0];

const Label = ({ s }: { s: Sec }) => (
  <span data-photos-section={s.id} className="flex min-w-0 flex-1 items-center gap-2">
    <span className="truncate">{s.label}</span>
    {!!s.badge && <span className="ml-auto rounded-full bg-accent-fill px-1.5 text-[10.5px] font-medium text-white" title={tr("{0} new", s.badge)}>{s.badge}</span>}
  </span>
);

/** The side menu (wide windows): sections, then Settings and Refresh at the bottom. */
export function PhotosSideNav({ value, onChange, unread, onRefresh, refreshing }: { value: SectionId; onChange: (s: SectionId) => void; unread: number; onRefresh: () => void; refreshing?: boolean }) {
  const secs = sectionList(unread);
  const settings: Sec = { id: "settings", label: tr("Settings"), icon: <Settings size={16} /> };
  return (
    <SideNav
      label={tr("Photos")}
      className="photos-nav sticky top-0 hidden w-48 shrink-0 self-start @3xl:flex"
      items={secs.map((s) => ({ id: s.id, label: <Label s={s} />, icon: s.icon }))}
      value={value}
      onChange={(id) => onChange(id as SectionId)}
      footer={
        <div className="mt-3 space-y-0.5 border-t border-line pt-2">
          <button type="button" onClick={() => onChange("settings")} aria-current={value === "settings" ? "page" : undefined}
            className={cx("side-item flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-left text-[13px] transition", value === "settings" ? "bg-accent-soft font-medium text-accent" : "text-muted hover:bg-panel-2 hover:text-fg")}>
            {settings.icon}<Label s={settings} />
          </button>
          <button type="button" onClick={onRefresh} className="side-item flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-left text-[13px] text-muted transition hover:bg-panel-2 hover:text-fg">
            <RefreshCcw size={16} className={cx(refreshing && "animate-spin")} />{tr("Refresh")}
          </button>
        </div>
      }
    />
  );
}

/** Phone: the chips of the sections that share the current tab. */
export function PhotosChips({ value, onChange, unread }: { value: SectionId; onChange: (s: SectionId) => void; unread: number }) {
  const tab = tabOf(value);
  if (tab.sections.length < 2) return null;
  const secs = sectionList(unread).filter((s) => tab.sections.includes(s.id));
  secs.sort((a, b) => tab.sections.indexOf(a.id) - tab.sections.indexOf(b.id));
  return (
    <div className="photos-chips -mx-1 mb-3 flex gap-1.5 overflow-x-auto px-1 pb-1 @3xl:hidden" role="tablist" aria-label={tab.label()}>
      {secs.map((s) => (
        <button key={s.id} type="button" role="tab" aria-selected={s.id === value} onClick={() => onChange(s.id)}
          className={cx("flex shrink-0 items-center gap-1.5 rounded-full px-3 py-1.5 text-[13px] transition", s.id === value ? "bg-accent-fill font-medium text-white" : "bg-field text-fg hover:bg-field-hover")}>
          {s.icon}<Label s={s} />
        </button>
      ))}
    </div>
  );
}

/** Phone: the tab bar at the bottom of Photos (above the phone's own tab bar). */
export function PhotosTabBar({ value, onChange, unread, bottom }: { value: SectionId; onChange: (s: SectionId) => void; unread: number; bottom: number }) {
  const cur = tabOf(value);
  const phone = useIsPhone();
  // Phones: the app's tabs take the place of the main bar at the bottom.
  if (phone) {
    return (
      <MobileTabs label={tr("Photos")} value={cur.id} onChange={(id) => onChange(TABS.find((t) => t.id === id)!.sections[0])}
        tabs={TABS.map((t) => ({ id: t.id, label: t.label(), icon: t.icon, badge: t.id === "albums" ? unread : undefined }))} />
    );
  }
  return (
    <nav className="photos-tabbar sticky z-20 mt-4 @3xl:hidden" style={{ bottom: bottom + 8 }} aria-label={tr("Photos")}>
      <div className="card-raised mx-auto flex max-w-[480px] rounded-[var(--radius-card)] border border-line bg-panel p-1 shadow-[var(--shadow-raised)]">
        {TABS.map((t) => (
          <button key={t.id} type="button" onClick={() => onChange(t.sections[0])} aria-current={t === cur ? "page" : undefined}
            className={cx("relative flex flex-1 flex-col items-center gap-0.5 rounded-[var(--radius-ctl)] py-1.5 text-[11.5px] transition", t === cur ? "bg-accent-soft font-semibold text-accent" : "text-muted hover:text-fg")}>
            {t.icon}
            {t.label()}
            {t.id === "albums" && unread > 0 && <span className="absolute top-1 right-[calc(50%-20px)] h-2 w-2 rounded-full bg-danger" aria-hidden />}
          </button>
        ))}
      </div>
    </nav>
  );
}
