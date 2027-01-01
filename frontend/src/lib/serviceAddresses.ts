// The addresses of this NAS for each way in (file-sharing protocols, the web
// interface), as computers of the local network reach it: its name
// (Windows discovery), its ".local" name (mDNS / Bonjour) and its local IP
// address — never the address of the browser bar, which may be localhost, a
// domain, a tunnel or a proxy (GET /api/connect). Pure: unit tested in
// serviceAddresses.test.ts and used by the "How to use it" blocks of the
// Control Panel (components/ServiceHelp.tsx).

export type ConnectInfo = { hostname: string; ips: string[]; httpPort?: string; httpsPort?: string };

/** One address to show, with its copy button. */
export type ServiceAddress = { label: string; value: string };

/** The names the NAS answers to on the local network. */
export function nasNames(info: ConnectInfo) {
  const host = info.hostname.trim() || "strataos";
  return { host, local: `${host}.local`, ip: info.ips[0] ?? "" };
}

/** ":port", or "" for the default port of the scheme. */
function port(p: string | number | undefined, dflt: number): string {
  const n = Number(p);
  return !p || !Number.isFinite(n) || n === dflt ? "" : `:${n}`;
}

/** Brackets around an IPv6 address in a URL. */
const urlHost = (h: string) => (h.includes(":") ? `[${h}]` : h);

export type Proto = "web" | "smb" | "nfs" | "webdav" | "caldav" | "carddav" | "ftp" | "sftp";

/** The addresses of one protocol: by name first, then by IP address.
 *  path: the shared folder (SMB), the exported folder (NFS). */
export function addressesFor(proto: Proto, info: ConnectInfo, opts: { path?: string; port?: string | number } = {}): { name: string; local: string; ip: string } {
  const { host, local, ip } = nasNames(info);
  const both = (f: (h: string) => string) => ({ name: f(host), local: f(local), ip: ip ? f(urlHost(ip)) : "" });
  const https = port(opts.port ?? info.httpsPort ?? "7443", 443);
  switch (proto) {
    case "web": {
      const http = port(opts.port ?? info.httpPort ?? "7070", 80);
      return both((h) => `http://${h}${http}`);
    }
    case "smb": {
      const share = opts.path ?? "";
      const enc = share ? `/${encodeURIComponent(share)}` : "";
      return { name: `\\\\${host}${share ? `\\${share}` : ""}`, local: `smb://${local}${enc}`, ip: ip ? `smb://${ip}${enc}` : "" };
    }
    case "nfs": {
      const p = opts.path ?? "/";
      return both((h) => `${h}:${p}`);
    }
    case "webdav":
      return both((h) => `https://${h}${https}/dav/`);
    case "caldav":
      return both((h) => `https://${h}${https}/caldav/`);
    case "carddav":
      return both((h) => `https://${h}${https}/carddav/`);
    case "ftp":
      return both((h) => `ftp://${h}${port(opts.port, 21)}`);
    case "sftp":
      return both((h) => `sftp://${h}${port(opts.port, 22)}`);
  }
}

/** The address list of a "How to use it" block: the .local name, then the
 *  IP address (when it differs), without duplicates or empty ones. */
export function addressList(a: { name: string; local: string; ip: string }, labels: { name?: string; local: string; ip: string }): ServiceAddress[] {
  const out: ServiceAddress[] = [];
  const add = (label: string | undefined, value: string) => {
    if (label && value && !out.some((x) => x.value === value)) out.push({ label, value });
  };
  add(labels.name, a.name);
  add(labels.local, a.local);
  add(labels.ip, a.ip);
  return out;
}

/** The addresses of the web interface at home: the .local name, then every
 *  IP address of the NAS (one per network port). */
export function homeAddresses(info: ConnectInfo): { name: string; ips: string[] } {
  return { name: addressesFor("web", info).local, ips: info.ips.map((ip) => addressesFor("web", { ...info, ips: [ip] }).ip) };
}
