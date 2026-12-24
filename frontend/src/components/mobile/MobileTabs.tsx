import { useEffect, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { NavLink } from "react-router-dom";
import { holdAppTabs, useIsPhone } from "./phone";

// Bottom tabs of an app on phones (Photos: Timeline / Categories / Albums /
// Settings, Media, Files…), in the place of the main bar, in the thumb's
// reach. Nothing is drawn on larger screens: the app shows its usual tabs
// there. Typical use:
//
//   const phone = useIsPhone();
//   {!phone && <Tabs tabs={…} value={tab} onChange={setTab} />}
//   <MobileTabs label={tr("Photos")} value={tab} onChange={setTab} tabs={[
//     { id: "timeline", label: tr("Timeline"), icon: <Images size={21} /> }, …]} />
//
// A tab with `to` is a link (the current route decides which tab is lit);
// otherwise `value` and `onChange` do. Up to five tabs fit on a phone.

export interface MobileTab<T extends string = string> {
  id: T;
  label: string;
  icon: ReactNode;
  /** A route: the tab is a link, lit when the route is shown. */
  to?: string;
  /** A small count on the icon (new items…); hidden at 0. */
  badge?: number;
}

export function MobileTabs<T extends string>({ tabs, value, onChange, label }: {
  tabs: MobileTab<T>[];
  value?: T;
  onChange?: (id: T) => void;
  /** Accessible name of the bar, usually the app's name. */
  label: string;
}) {
  const phone = useIsPhone();
  useEffect(() => (phone ? holdAppTabs() : undefined), [phone]);
  if (!phone) return null;
  const body = (t: MobileTab<T>) => (
    <>
      <span className="shell-tab-icon relative">
        {t.icon}
        {!!t.badge && <span className="absolute right-2.5 top-0 min-w-4 rounded-full bg-danger px-1 text-center text-[10px] font-semibold leading-4 text-white">{t.badge > 99 ? "99+" : t.badge}</span>}
      </span>
      <span className="max-w-full truncate px-1">{t.label}</span>
    </>
  );
  // A portal: a moving parent (page animation) would carry a fixed bar with it.
  return createPortal(
    <nav className="shell-tabbar shell-bar" aria-label={label} data-app-tabs>
      <div className="mx-auto flex max-w-[560px]">
        {tabs.map((t) =>
          t.to ? (
            <NavLink key={t.id} to={t.to} end className="shell-tab min-w-0 hover:text-fg">
              {body(t)}
            </NavLink>
          ) : (
            <button key={t.id} type="button" className="shell-tab min-w-0 hover:text-fg" aria-current={t.id === value ? "page" : undefined} onClick={() => onChange?.(t.id)}>
              {body(t)}
            </button>
          ),
        )}
      </div>
    </nav>,
    document.body,
  );
}

export { useIsPhone } from "./phone";
