// The apps made by StrataOS itself ("Apps StrataOS" in the App Center):
// features of the NAS, not containers. Each can be turned off by an
// administrator (its settings endpoint), which hides it from the users'
// menus (GET /api/ui appsOff).
import { tr } from "./i18n";

export interface BuiltinApp {
  id: string;
  title: string;
  description: string;
  /** Page of the app. */
  path: string;
  /** GET/PUT endpoint of its administrator settings ({ off: boolean, … }). */
  settings: string;
}

export const BUILTIN_APPS: BuiltinApp[] = [
  { id: "journal", title: tr("Journal"), description: tr("Family journal: memories with photos, places and \"on this day\"."), path: "/journal", settings: "/api/journal/settings" },
];
