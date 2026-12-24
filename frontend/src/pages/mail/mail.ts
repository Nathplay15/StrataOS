import { tr } from "../../lib/i18n";

// The mail server (GET /api/mail, h_mail.go) and the plain words and small
// rules of its page (Mail.tsx).

export interface MailDomain { name: string; dkimSelector?: string; catchAll?: string }
export interface MailAccount { user: string; quotaMB?: number }
export interface MailAlias { address: string; to: string[] }
export interface MailRelay { host?: string; port?: number; user?: string; password?: string }
export interface MailSpam { off?: boolean; level?: "" | "relaxed" | "normal" | "strict"; noReject?: boolean; greylist?: boolean }

export interface MailConfig {
  enabled: boolean;
  hostname: string;
  domains: MailDomain[];
  accounts: MailAccount[];
  aliases: MailAlias[];
  postmaster?: string;
  volume?: string;
  quotaMB?: number;
  maxMessageMB?: number;
  spam: MailSpam;
  relay: MailRelay;
  pop3?: boolean;
  imap143?: boolean;
}

export interface MailRecord {
  domain: string;
  kind: "a" | "mx" | "spf" | "dkim" | "dmarc" | "srv-submission" | "srv-imaps";
  type: string;
  name: string;
  host: string;
  value: string;
  priority?: number;
  zone: string;
  advanced?: boolean;
  status?: "ok" | "missing" | "different" | "error";
  found?: string;
}

export interface MailState {
  installed: boolean;
  config: MailConfig;
  mailboxes: { user: string; fullName?: string; addresses: string[]; quotaMB: number; used: number }[];
  accounts: { user: string; fullName?: string; admin?: boolean }[];
  volumes: { path: string; name: string }[];
  root: string;
  hasMail: boolean;
  services?: Record<string, boolean>;
  postmaster: string;
  records: MailRecord[];
  cert: { names: string[]; covers: boolean; selfSigned: boolean; letsEncrypt?: boolean; notAfter?: string };
  firewall: boolean;
  /** The mail page's rule is in the NAS firewall (firewallCurrent: and opens every port in use now). */
  firewallOpen?: boolean;
  firewallCurrent?: boolean;
  firewallPorts?: number[];
  /** The mail is being copied to another volume. */
  moving?: boolean;
  /** The copy left on the previous volume by a move (until deleted). */
  oldCopy?: string;
  oldCopySize?: number;
  webmail: { installed: boolean; stack?: string; port?: string };
  docker: boolean;
  relaySPF: string;
}

/** Outgoing servers of common providers (the relay presets). */
export const RELAY_PRESETS: { id: string; label: string; host: string; port: number }[] = [
  { id: "gmail", label: "Gmail / Google Workspace", host: "smtp.gmail.com", port: 587 },
  { id: "outlook", label: "Outlook / Microsoft 365", host: "smtp.office365.com", port: 587 },
  { id: "ovh", label: "OVHcloud", host: "ssl0.ovh.net", port: 465 },
  { id: "gandi", label: "Gandi", host: "mail.gandi.net", port: 465 },
  { id: "ionos", label: "IONOS", host: "smtp.ionos.com", port: 587 },
  { id: "infomaniak", label: "Infomaniak", host: "mail.infomaniak.com", port: 587 },
  { id: "brevo", label: "Brevo", host: "smtp-relay.brevo.com", port: 587 },
  { id: "mailjet", label: "Mailjet", host: "in-v3.mailjet.com", port: 587 },
  { id: "fastmail", label: "Fastmail", host: "smtp.fastmail.com", port: 465 },
];

const domainRe = /^(?=.{3,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9-]*[a-z][a-z0-9-]*$/;

/** A domain name as the server accepts it (lowercase, at least two labels). */
export function validDomain(d: string): boolean {
  return domainRe.test(d.trim().toLowerCase().replace(/\.$/, ""));
}

/** The domain typed by a beginner: "https://www.Example.com/" → "example.com", an address → its domain. */
export function cleanDomain(input: string): string {
  let d = input.trim().toLowerCase();
  d = d.replace(/^[a-z]+:\/\//, "").replace(/\/.*$/, "");
  if (d.includes("@")) d = d.slice(d.lastIndexOf("@") + 1);
  d = d.replace(/^www\./, "").replace(/\.$/, "");
  return d;
}

/** Sizes in MB for people: 2048 → "2 GB", 0 → "no limit". */
export function quotaLabel(mb: number): string {
  if (!mb) return tr("no limit");
  if (mb >= 1024 && mb % 1024 === 0) return `${mb / 1024} GB`;
  return `${mb} MB`;
}

/** Share of the quota used (0–100), 0 without a quota. */
export function usedPct(used: number, quotaMB: number): number {
  if (!quotaMB) return 0;
  return Math.min(100, Math.round((used / (quotaMB * 1024 * 1024)) * 100));
}

/** What a record is for, in plain words. */
export function recordPurpose(kind: MailRecord["kind"]): string {
  switch (kind) {
    case "a": return tr("The address of your NAS on the Internet");
    case "mx": return tr("Tells the world that your NAS receives the mail of this domain");
    case "spf": return tr("Says which servers may send mail for this domain");
    case "dkim": return tr("The signature key: proves the mail really comes from you");
    case "dmarc": return tr("Tells other servers what to do with fake mail using your domain");
    default: return tr("Lets mail apps find the server by themselves (optional)");
  }
}

/** The records shown: the advanced ones (SRV) only in advanced mode. */
export function shownRecords(recs: MailRecord[], simple: boolean): MailRecord[] {
  return recs.filter((r) => !simple || !r.advanced);
}

/** The status of the DNS check of a domain: every shown record is published. */
export function dnsReady(recs: MailRecord[]): boolean {
  const req = recs.filter((r) => !r.advanced);
  return req.length > 0 && req.every((r) => r.status === "ok");
}

/** The configuration the beginner wizard sends: one domain, the chosen accounts, the relay if any. */
export function wizardConfig(cur: MailConfig, domain: string, users: string[], relay: MailRelay | null): MailConfig {
  const d = cleanDomain(domain);
  const domains = cur.domains.some((x) => x.name === d) ? cur.domains : [{ name: d }, ...cur.domains.filter((x) => x.name !== d)];
  return {
    ...cur,
    enabled: true,
    hostname: cur.hostname || `mail.${d}`,
    domains,
    accounts: users.map((user) => cur.accounts.find((a) => a.user === user) ?? { user }),
    relay: relay && relay.host ? { ...relay, port: relay.port || 587 } : {},
  };
}

/** An out-of-office reply (PUT /api/me/mail/vacation); dates are YYYY-MM-DD, both days included. */
export interface MailVacation {
  enabled: boolean;
  start?: string;
  end?: string;
  subject?: string;
  message: string;
  state?: "off" | "on" | "scheduled" | "ended";
}

/** The account's own mail (GET /api/me/mail). */
export interface MyMail {
  enabled: boolean;
  user?: string;
  addresses?: string[];
  aliases?: string[];
  server?: string;
  quotaMB?: number;
  used?: number;
  pop3?: boolean;
  webmailPort?: string;
  vacation?: MailVacation;
}

/** What is wrong with a reply before saving ("" when it can be saved). */
export function vacationProblem(v: MailVacation): string {
  if (v.enabled && !v.message.trim()) return tr("Write the message to send back.");
  if (v.start && v.end && v.end < v.start) return tr("The end date is before the start date.");
  return "";
}

/** The state of a reply in plain words. */
export function vacationStateText(v: MailVacation | undefined): string {
  switch (v?.state) {
    case "on": return v.end ? tr("On, until {0} included", v.end) : tr("On");
    case "scheduled": return tr("Starts on {0}", v.start ?? "");
    case "ended": return tr("Ended on {0}", v.end ?? "");
    default: return tr("Off");
  }
}

/** The firewall rule state: none, open (every port), or to update (ports added since). */
export function firewallState(s: Pick<MailState, "firewall" | "firewallOpen" | "firewallCurrent">): "off" | "closed" | "open" | "outdated" {
  if (!s.firewall) return "off";
  if (!s.firewallOpen) return "closed";
  return s.firewallCurrent ? "open" : "outdated";
}

/** The volumes the mail can move to: the others. */
export function moveTargets(s: Pick<MailState, "volumes" | "root">): { path: string; name: string }[] {
  return s.volumes.filter((v) => !s.root.startsWith(v.path + "/"));
}
