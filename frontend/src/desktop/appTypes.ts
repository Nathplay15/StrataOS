import type { ComponentType, ReactNode } from "react";
import type { Me } from "../lib/types";
import type { Leveled } from "../lib/uilevel";

// Shapes of the app registry (desktop/apps.tsx, desktop/appdefs/*,
// desktop/suites/*). Kept apart so that each app file imports only these.

export type PageComponent = ComponentType<{ me: Me }>;

/** A page with no props (most pages), typed as a page of the registry. */
export const page = (C: ComponentType<object>): PageComponent => C as PageComponent;

/** A tab across the top of a suite section (AppContent draws the tab bar). */
export interface SectionTab extends Leveled {
  id: string;
  label: string;
  component: PageComponent;
}

export interface Section extends Leveled {
  id: string;
  label: string;
  icon: ReactNode;
  component: PageComponent;
  /** Classic-mode route, used to translate links into windows. */
  path: string;
  /** Heading of the side-menu group this section belongs to (already
   *  translated). Consecutive sections with the same group are listed under
   *  one heading; sections without a group come first, with no heading. */
  group?: string;
  /** Tabs across the top of the section: the section's component is then
   *  not used directly, the current tab's is (the first tab by default). */
  tabs?: SectionTab[];
  /** Kept for its route only (an older address that now opens another
   *  section): not listed in the side menu. */
  hidden?: boolean;
}

export interface AppDef extends Leveled {
  id: string;
  title: string;
  icon: ComponentType<{ size?: number; className?: string; strokeWidth?: number }>;
  /** Two colors of the icon gradient. */
  colors: [string, string];
  admin: boolean;
  size: [number, number];
  /** A single page, or a suite of sections shown with a side menu (like DSM). */
  component?: PageComponent;
  path?: string;
  sections?: Section[];
  /** Landing page of a suite, shown before any section is picked (first
   *  entry of the side menu, labelled homeLabel or "Overview"). */
  home?: PageComponent;
  homeLabel?: string;
  /** Buttons pinned at the bottom of a suite's side menu, above Refresh
   *  (e.g. the suite's settings). Use side-item buttons, like SideNav's. */
  sideFooter?: PageComponent;
}
