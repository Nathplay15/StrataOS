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
  { id: "loans", title: tr("Loans"), description: tr("Who borrowed what and since when, with a reminder to get it back."), path: "/loans", settings: "/api/loans/settings" },
  { id: "library", title: tr("Home library"), description: tr("The family's books, comics, games and films: scan a barcode to add one, see where it is kept and who has it."), path: "/library", settings: "/api/library/settings" },
];
