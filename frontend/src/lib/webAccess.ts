// How the interface itself is reached: plain HTTP on port 7070, HTTPS on
// port 7443. HTTPS is the recommendation, never a requirement imposed
// here: the administrator's choice (Settings.WebHTTP on the server,
// "webHttp" in the settings answer) decides, and its default keeps plain
// HTTP reachable from the local network. These helpers only build the
// addresses the interface shows and normalize that choice for display;
// the server stays the one enforcing it (plainHTTPAllowed).

/** The administrator's plain-HTTP choice, as the settings select shows it. */
export type WebHttpMode = "local" | "https" | "any";

/** Every mode the choice offers, safest first. "local" (the default) is
 *  what keeps http://<nas>:7070 working at home; picking "https" is the
 *  administrator's own decision, never a side effect of a recommendation. */
export const webHttpModes: WebHttpMode[] = ["local", "https", "any"];

/** The stored choice as a mode: unset, empty or unknown values mean the
 *  server default, local-network HTTP. */
export function normalizeWebHttp(value: string | null | undefined): WebHttpMode {
  return value === "https" || value === "any" ? value : "local";
}

const hostForUrl = (hostname: string): string | null => {
  const host = hostname.trim();
  if (!host) return null;
  if (host.startsWith("[")) return host; // already bracketed IPv6
  return host.includes(":") ? `[${host}]` : host; // bare IPv6
};

/** The HTTPS address of the interface on this host (port 7443). */
export function httpsInterfaceUrl(hostname: string): string | null {
  const host = hostForUrl(hostname);
  return host ? `https://${host}:7443` : null;
}

/** The plain-HTTP address of the interface on this host (port 7070). */
export function httpInterfaceUrl(hostname: string): string | null {
  const host = hostForUrl(hostname);
  return host ? `http://${host}:7070` : null;
}

const loopback = (hostname: string) => {
  const host = hostname.trim().toLowerCase().replace(/^\[|\]$/g, "");
  return host === "localhost" || host === "::1" || host.startsWith("127.");
};

/** The HTTPS address to recommend to someone who opened the interface
 *  over plain HTTP, or null when there is nothing to recommend: already
 *  on HTTPS (or another scheme), no host name to build the address
 *  from, or the NAS's own console on loopback, where plain HTTP never
 *  leaves the machine. Recommending is all this does: following the
 *  link is the person's choice, and plain HTTP stays as configured. */
export function recommendedHttpsUrl(protocol: string, hostname: string): string | null {
  if (protocol !== "http:" || loopback(hostname)) return null;
  return httpsInterfaceUrl(hostname);
}
