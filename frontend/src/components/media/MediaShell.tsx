// The frame of the Videos and Music apps (new layout, 0.23): a side menu on
// the left (its places, group headings, and a few entries pinned at the
// bottom such as the settings), a top bar with the search and the actions,
// and the page on the right. In a desktop window it fills the window edge
// to edge; in the classic interface it sits in the page. When it is
// narrow (a phone, or a small window) the side menu becomes a row of
// chips above the page, which scrolls sideways.
import { useContext, useEffect, useRef, type ReactNode } from "react";
import { Search } from "lucide-react";
import { InWindow } from "../../desktop/context";
import { cx } from "../../lib/format";
import { Input, SideNav, type SideNavItem } from "../ui";

export interface ShellItem extends SideNavItem {
  /** Pinned at the bottom of the side menu (settings, TVs…). */
  bottom?: boolean;
}

export function MediaShell({ title, label, items, value, onChange, search, actions, children, after }: {
  /** The app's name, shown in the classic interface (a window's title bar already shows it). */
  title: string;
  /** Accessible name of the side menu. */
  label: string;
  items: ShellItem[];
  value: string;
  onChange: (id: string) => void;
  search?: { value: string; onChange: (v: string) => void; placeholder: string };
  actions?: ReactNode;
  children: ReactNode;
  /** Below the page, kept in view (the music player: sticky in the scrolling column). */
  after?: ReactNode;
}) {
  const inWindow = useContext(InWindow);
  const top = items.filter((i) => !i.bottom);
  const bottom = items.filter((i) => i.bottom);
  const bottomButtons = bottom.map((b) => (
    <button key={b.id} type="button" onClick={() => onChange(b.id)} aria-current={b.id === value ? "page" : undefined}
      className={cx("side-item flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-left text-[13px] transition", b.id === value ? "bg-accent-soft font-medium text-accent" : "text-muted hover:bg-panel-2 hover:text-fg")}>
      {b.icon}{b.label}
    </button>
  ));
  const searchBox = search && (
    <div className="relative w-full min-w-0 @xl:w-72">
      <Search size={14} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" />
      <Input className="!pl-8" type="search" value={search.value} placeholder={search.placeholder} aria-label={search.placeholder} onChange={(e) => search.onChange(e.target.value)} />
    </div>
  );
  return (
    <div className={cx("@container", inWindow && "-m-5 h-[calc(100%+2.5rem)]")} data-media-shell>
      <div className={cx("flex", inWindow ? "h-full" : "items-start gap-5")}>
        <SideNav label={label} items={top} value={value} onChange={onChange} footer={bottomButtons.length ? bottomButtons : undefined}
          className={cx("hidden w-52 shrink-0 overflow-y-auto p-2 @3xl:flex", inWindow ? "h-full border-r border-line bg-panel" : "sticky top-4 max-h-[calc(100vh-6rem)] rounded-[var(--radius-card)] border border-line bg-panel shadow-[var(--shadow)]")} />
        <div className={cx("flex min-w-0 flex-1 flex-col", inWindow && "h-full overflow-y-auto px-5")} data-media-scroll>
          <div className={cx("flex flex-wrap items-center gap-2.5", inWindow ? "pt-4" : "mb-1")}>
            {!inWindow && <h1 className="mr-auto text-[20px] font-semibold tracking-tight">{title}</h1>}
            {searchBox}
            {actions && <div className={cx("flex flex-wrap items-center gap-2", inWindow && "ml-auto")}>{actions}</div>}
          </div>
          <nav aria-label={label} className={"flex gap-1.5 overflow-x-auto py-3 @3xl:hidden"} data-media-chips>
            {items.map((i) => (
              <button key={i.id} type="button" onClick={() => onChange(i.id)} aria-current={i.id === value ? "page" : undefined}
                className={cx("flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-3 py-1.5 text-[12.5px] font-medium transition", i.id === value ? "bg-accent text-white" : "bg-field text-muted hover:bg-field-hover hover:text-fg")}>
                {i.icon}{i.label}
              </button>
            ))}
          </nav>
          <div className={cx("min-w-0 flex-1 @3xl:pt-4", inWindow && "pb-5")}>{children}</div>
          {after && <div className="contents">{after}</div>}
        </div>
      </div>
    </div>
  );
}

/** A heading of a page of the apps, with an optional line under it and actions on the right. */
export function ShellHeading({ title, sub, actions }: { title: ReactNode; sub?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="mb-4 flex flex-wrap items-end justify-between gap-3">
      <div className="min-w-0">
        <h2 className="truncate text-[17px] font-semibold tracking-tight">{title}</h2>
        {sub && <div className="text-[12.5px] text-muted">{sub}</div>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

/** A row of the home page: a title, "See all", and cards that scroll sideways. */
export function ShelfRow({ title, onMore, moreLabel, children }: { title: ReactNode; onMore?: () => void; moreLabel?: string; children: ReactNode }) {
  return (
    <section className="mt-7 first:mt-0">
      <div className="mb-2.5 flex items-center justify-between gap-3">
        <h3 className="text-[14.5px] font-semibold">{title}</h3>
        {onMore && <button type="button" onClick={onMore} className="text-[12.5px] font-medium text-accent hover:underline">{moreLabel}</button>}
      </div>
      <div className="-mx-1 flex snap-x gap-3 overflow-x-auto px-1 pb-2">{children}</div>
    </section>
  );
}

// A place to open in an app once it shows (a link from another app: "Choose
// the speakers" in the music player opens Music on its speakers). Kept until
// the app takes it, whether it is open already or still loading.
const pendingPlace = new Map<string, string>();

export function requestPlace(app: string, place: string) {
  pendingPlace.set(app, place);
  window.dispatchEvent(new CustomEvent("strata:media-place", { detail: app }));
}

/** Calls open with the places asked for app, now and later. */
export function usePlaceRequests(app: string, open: (place: string) => void) {
  const ref = useRef(open);
  ref.current = open;
  useEffect(() => {
    const take = () => {
      const p = pendingPlace.get(app);
      if (p !== undefined) { pendingPlace.delete(app); ref.current(p); }
    };
    take();
    const on = (e: Event) => { if ((e as CustomEvent<string>).detail === app) take(); };
    window.addEventListener("strata:media-place", on);
    return () => window.removeEventListener("strata:media-place", on);
  }, [app]);
}
