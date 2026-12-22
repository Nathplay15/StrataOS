import { tr } from "./i18n";

// The StrataOS apps built into the NAS (not containers): shown in the App
// Center "StrataOS apps" row. Each one has its page, and, when an
// administrator can turn it on or off, the setting that does it (GET
// returns { [field]: boolean }, PUT takes the same).

export type BuiltinApp = {
  id: string;
  name: () => string;
  description: () => string;
  /** Page of the interface (a route of App.tsx, an app of desktop/apps.tsx). */
  path: string;
  /** lucide icon name, for the row. */
  icon: string;
  /** Admin on/off switch; absent: always on. */
  toggle?: { url: string; field: string };
};

export const builtinApps: BuiltinApp[] = [
  {
    id: "albums",
    name: () => tr("Family albums"),
    description: () => tr("Albums shared with the family: everyone adds their photos, comments and likes; a slideshow on the TV."),
    path: "/albums",
    icon: "Heart",
    toggle: { url: "/api/photos/albums/settings", field: "family" },
  },
];
