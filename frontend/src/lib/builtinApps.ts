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
  { id: "health", title: tr("Health record"), description: tr("The family's vaccines, appointments, prescriptions and allergies, with reminders. Private to each person."), path: "/healthbook", settings: "/api/healthbook/settings" },
];
