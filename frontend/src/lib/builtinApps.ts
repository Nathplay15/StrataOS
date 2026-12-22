// In-house StrataOS apps ("Apps StrataOS"): features of the NAS itself, not
// containers. The App Center lists them in their own row; each opens its
// page. `catalog` is the App Center catalog entry the app replaces there
// (its card opens the page instead of the generic install).

export interface BuiltinApp {
  id: string;
  /** English name, translated where shown with tr(). */
  name: string;
  description: string;
  path: string;
  /** lucide-react icon name. */
  icon: string;
  /** Only administrators see it. */
  admin: boolean;
  catalog?: string;
}

export const BUILTIN_APPS: BuiltinApp[] = [
  { id: "passwords", name: "Passwords", description: "The family's password vault, with the Bitwarden apps", path: "/passwords", icon: "KeyRound", admin: false, catalog: "vaultwarden" },
];
