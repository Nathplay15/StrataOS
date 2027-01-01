// The ports of the NAS by service (GET /api/system/ports), used by the
// firewall's "Add services" window and About › Ports in use. Pure helpers,
// unit tested in ports.test.ts.
import { tr } from "./i18n";
import type { Rule } from "../pages/system/firewall/types";

export type PortSet = { proto: "tcp" | "udp"; ports: string };
export type PortService = { id: string; ports: PortSet[]; on: boolean; outside?: boolean };
export type PortApp = { name: string; ports: { host: number; container?: number; proto: "tcp" | "udp"; in?: string }[] };
export type PortsInfo = { services: PortService[]; apps: PortApp[]; others: PortApp[] };

const NAMES: Record<string, () => string> = {
  web: () => tr("StrataOS web interface"),
  smb: () => tr("Shared folders for Windows and Mac (SMB)"),
  discovery: () => tr("Showing the NAS in the network list of computers"),
  nfs: () => tr("Shared folders for Linux (NFS)"),
  webdav: () => tr("WebDAV and calendars"),
  ftp: () => tr("File transfer (FTP)"),
  ssh: () => tr("Command line and SFTP (SSH)"),
  dlna: () => tr("Media for TVs (DLNA)"),
  iscsi: () => tr("Network disks (iSCSI)"),
  s3: () => tr("S3 storage"),
  vpn: () => tr("VPN (WireGuard)"),
  domains: () => tr("Apps under a domain name (HTTP and HTTPS)"),
  mail: () => tr("Mail server"),
  websites: () => tr("Websites (HTTP and HTTPS)"),
  rdp: () => tr("Windows remote desktop"),
};

/** The name of a service, as the pages show it. */
export const serviceName = (id: string) => NAMES[id]?.() ?? id;

/** What a VM or a container may offer: the usual ports, nothing of this NAS. */
export const GUEST_SERVICES: PortService[] = [
  { id: "websites", on: false, ports: [{ proto: "tcp", ports: "80,443" }] },
  { id: "ssh", on: false, ports: [{ proto: "tcp", ports: "22" }] },
  { id: "rdp", on: false, ports: [{ proto: "tcp", ports: "3389" }, { proto: "udp", ports: "3389" }] },
  { id: "smb", on: false, ports: [{ proto: "tcp", ports: "139,445" }] },
  { id: "nfs", on: false, ports: [{ proto: "tcp", ports: "111,2049" }] },
  { id: "ftp", on: false, ports: [{ proto: "tcp", ports: "21" }] },
];

/** The ports of an app, by protocol; inside: those of its container. */
export function appSets(a: PortApp, inside = false): PortSet[] {
  return (["tcp", "udp"] as const).flatMap((proto) => {
    const list = [...new Set(a.ports.filter((p) => p.proto === proto).map((p) => (inside ? p.container ?? p.host : p.host)))].sort((x, y) => x - y);
    // A rule takes 32 ports at most.
    const out: PortSet[] = [];
    for (let i = 0; i < list.length; i += 32) out.push({ proto, ports: list.slice(i, i + 32).join(",") });
    return out;
  });
}

/** "TCP 139, 445 · UDP 1900", to read. */
export const portsText = (sets: PortSet[]) => sets.map((s) => `${s.proto.toUpperCase()} ${s.ports.replaceAll(",", ", ")}`).join(" · ");

/** The rules that let a service in: one per protocol, or one for both when
 *  they use the same ports. They only ever allow. */
export function serviceRules(name: string, sets: PortSet[], source: string): Rule[] {
  const same = sets.length === 2 && sets[0].ports === sets[1].ports;
  const list: { proto: Rule["proto"]; ports: string }[] = same ? [{ proto: "tcpudp", ports: sets[0].ports }] : sets;
  return list.map((s) => ({ dir: "in", action: "accept", proto: s.proto, ports: s.ports, source, comment: name }));
}

const limits = (r: Rule) => !!(r.ports || r.sports || r.source || r.dest || r.proto || r.group);

/** Adds rules at the end, but above a closing "refuse everything" rule,
 *  which would leave them without effect. Rules already there are not
 *  added twice; no existing rule is changed or moved below another. */
export function withRules(rules: Rule[], add: Rule[]): Rule[] {
  const fresh = add.filter((a) => !rules.some((r) => !r.disabled && !r.group && r.dir === a.dir && r.action === a.action && (r.proto ?? "") === a.proto && (r.ports ?? "") === a.ports && (r.source ?? "") === a.source && !r.dest && !r.sports));
  let at = rules.length;
  while (at > 0 && !rules[at - 1].disabled && rules[at - 1].action !== "accept" && rules[at - 1].dir === "in" && !limits(rules[at - 1])) at--;
  return [...rules.slice(0, at), ...fresh, ...rules.slice(at)];
}

export type PortRow = { name: string; ports: string; proto: string; app?: boolean };

/** The table of About › Ports in use: the running services, the Docker apps,
 *  then the other programs; one line per protocol. */
export function portRows(d: PortsInfo): PortRow[] {
  const rows = (name: string, sets: PortSet[], app?: boolean) => sets.map((s) => ({ name, ports: s.ports.replaceAll(",", ", "), proto: s.proto.toUpperCase(), ...(app ? { app } : {}) }));
  return [
    ...d.services.filter((s) => s.on).flatMap((s) => rows(serviceName(s.id), s.ports)),
    ...d.apps.flatMap((a) => rows(a.name, appSets(a), true)),
    ...d.others.flatMap((a) => rows(a.name, appSets(a))),
  ];
}

/** The same table as text, to paste in a note or a message. */
export const portsAsText = (rows: PortRow[]) => rows.map((r) => `${r.name || "?"}\t${r.ports}\t${r.proto}`).join("\n");
