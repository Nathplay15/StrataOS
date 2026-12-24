import { tr } from "../../lib/i18n";

export type SaaSData = "mail" | "contacts" | "calendars" | "files";
/** The four kinds of connection: one account or a whole organisation, per provider. */
export type Kind = "ms-user" | "ms-org" | "g-user" | "g-org";

export function kindOf(a: { provider: "microsoft" | "google"; mode: "user" | "org" }): Kind {
  return `${a.provider === "microsoft" ? "ms" : "g"}-${a.mode}` as Kind;
}

/** What a kind of data is called at the provider. */
export function dataLabel(d: SaaSData, provider: "microsoft" | "google"): string {
  switch (d) {
    case "mail": return provider === "google" ? "Gmail" : tr("Mail");
    case "contacts": return tr("Contacts");
    case "calendars": return tr("Calendars");
    case "files": return provider === "google" ? "Google Drive" : "OneDrive";
  }
}

/** The Google APIs to turn on in the Cloud project for the chosen data. */
export function googleApis(data: SaaSData[], org: boolean): string[] {
  const names: Record<SaaSData, string> = { mail: "Gmail API", contacts: "People API", calendars: "Google Calendar API", files: "Google Drive API" };
  const out = (["mail", "contacts", "calendars", "files"] as SaaSData[]).filter((d) => data.includes(d)).map((d) => names[d]);
  return org ? ["Admin SDK API", ...out] : out;
}

/** A first name for the backup (the owner can change it). */
export function defaultName(kind: Kind, email: string, admin: string): string {
  if (email) return email;
  const domain = admin.split("@")[1] ?? "";
  if (kind === "ms-org") return tr("Microsoft 365 organisation");
  return domain ? tr("Google Workspace {0}", domain) : tr("Google Workspace organisation");
}
