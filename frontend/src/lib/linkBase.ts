// The address put in the links and QR codes given to other people (shared
// files, guest passes, invitations, pet-sitter sheets), and how far it goes.
// Not simply the address of the browser bar: that one may be localhost (a
// tunnel) or a ".local" name many phones cannot find. Pure: linkBase.test.ts.
import type { ConnectInfo } from "./serviceAddresses";

/** home: only from the home network (or the VPN); internet: from anywhere. */
export type Reach = "home" | "internet";
export type LinkBase = { base: string; reach: Reach };
export type LinkInfo = ConnectInfo & {
  /** The NAS's own domain for the interface, open to everyone ("" if none). */
  publicUrl?: string;
  /** Plain HTTP is accepted on the home network. */
  httpHome?: boolean;
};

const LOOP = /^(localhost|127(\.\d+){3}|\[::1\]|.+\.localhost)$/;
const PRIVATE = /^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|169\.254\.|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.|\[f[cd]|\[fe[89ab])/i;
const HOME_NAME = /\.(local|lan|home|internal|home\.arpa|localdomain|ts\.net)$/i;

/** How far an address goes, from its host name (as in URL.hostname). */
export function reachOf(host: string): Reach {
  const name = !/^[\d.]+$/.test(host) && !host.startsWith("[");
  return LOOP.test(host) || PRIVATE.test(host) || (name && (!host.includes(".") || HOME_NAME.test(host))) ? "home" : "internet";
}

/** The base of a link. page: a page to read without a password (pass,
 *  sheet); at home over HTTP when the NAS accepts it, since the NAS's own
 *  certificate makes phones show a security warning instead of the page. */
export function linkBase(origin: string, info?: LinkInfo, page = false): LinkBase {
  if (info?.publicUrl) return { base: info.publicUrl.replace(/\/$/, ""), reach: "internet" };
  const u = new URL(origin);
  if (reachOf(u.hostname) === "internet") return { base: u.origin, reach: "internet" };
  const ip = info?.ips[0];
  const named = LOOP.test(u.hostname) || (!PRIVATE.test(u.hostname) && !u.hostname.endsWith(".ts.net"));
  const host = named && ip ? ip : u.hostname;
  const plain = u.protocol === "http:" || (page && !!info?.httpHome && !u.hostname.endsWith(".ts.net"));
  if (host === u.hostname && plain === (u.protocol === "http:")) return { base: u.origin, reach: "home" };
  const port = plain ? info?.httpPort || "7070" : info?.httpsPort || "7443";
  return { base: `${plain ? "http" : "https"}://${host}:${port}`, reach: "home" };
}
