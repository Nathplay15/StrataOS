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
  { id: "garden", title: tr("Plants and garden"), description: tr("Plants with photos and watering reminders, a vegetable garden calendar and a garden journal."), path: "/garden", settings: "/api/garden/settings" },
];
