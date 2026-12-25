import type { Perm, Share } from "./types";
import { srv, tr } from "./i18n";

// The Linux group every StrataOS user belongs to (accounts.BaseGroup).
export const ALL_USERS = "@strata";

export const emptyShare: Share = { name: "", path: "", description: "", smb: true, nfs: false, guest: false, browseable: true, recycleBin: true, timeMachine: false, permissions: {}, nfsClients: "", nfsOptions: "" };

/** A new share as the Shares page proposes it: in base/name, only the
 * people picked can open it, its creator first (read and write). The other
 * accounts get nothing until they are ticked. Shares made before keep the
 * rights they have. */
export function newShareDefaults(name: string, base: string, me?: string): Share {
  return { ...emptyShare, name, path: base ? `${base}/${name || "share"}` : "", permissions: me ? { [me]: "rw" } : {} };
}

/** The name rule of the server (api/h_shares.go shareNameRe). */
export const shareNameOK = (n: string) => /^[\p{L}\p{N}][\p{L}\p{N} _\-.]{0,62}$/u.test(n) && !["global", "homes", "printers", "print$", "ipc$"].includes(n.toLowerCase());

/** The rule, said to the person typing the name. */
export const shareNameRule = () => tr("Up to 63 letters, digits, spaces, dots, - or _, starting with a letter or a digit.");

/** A right in words. */
export const permWords = (p?: string) => (p === "rw" ? tr("read and write") : p === "ro" ? tr("read only") : p === "none" ? tr("no access") : "");

/** A folder offered by GET /api/backups/sources, in the interface language
 * (the server's own label, "Share Photos", is kept for the apps). */
export type SourceFolder = { path: string; label: string; kind?: string; name?: string };
export const sourceLabel = (f: SourceFolder) =>
  f.kind === "share" && f.name ? f.name : f.kind === "volume" && f.name ? tr("Volume {0}", f.name) : f.kind === "zfs" && f.name ? tr("ZFS dataset {0}", f.name) : srv(f.label);

/** A Unix mode ("drwxr-xr-x") in words: what the owner may do, and what
 * anyone may (the raw mode goes in a tooltip; rights given to people on a
 * shared folder are in Shared folders). */
export function modeWords(mode?: string): string {
  if (!mode || mode.length < 10) return mode ?? "";
  const u = mode.slice(1, 4), o = mode.slice(7, 10);
  const own = u[1] === "w" ? tr("Read and write") : u[0] === "r" ? tr("Read only") : tr("No access");
  const all = o[1] === "w" ? tr("anyone can change it") : o[0] === "r" ? tr("anyone can read it") : "";
  return all ? `${own} · ${all}` : own;
}

/** What a person can do in a share: their own right, else the best of their
 *  groups (and of all users). via: the group it comes from, if any. */
export function effectivePerm(perms: Record<string, "rw" | "ro" | "none">, user: string, groups: string[]): { perm: "rw" | "ro" | "none"; via?: string } {
  if (perms[user]) return { perm: perms[user] };
  let best: { perm: "rw" | "ro" | "none"; via?: string } = { perm: "none" };
  for (const g of [...groups.map((x) => "@" + x), ALL_USERS]) {
    const p = perms[g];
    if (p === "rw" || (p === "ro" && best.perm === "none")) best = { perm: p, via: g };
  }
  return best;
}

/** Who a right is for, in words: "All StrataOS users", "Group family", a user name. */
export const whoLabel = (k: string) => (k === ALL_USERS ? tr("All StrataOS users") : k === GUEST ? tr("Guest access") : k.startsWith("@") ? tr("Group {0}", k.slice(1)) : k);

/** The "via" of a right that comes from the guest access of a share. */
export const GUEST = "guest";

/** What a person can really do in a share, as the server applies it
 *  (shares.Prepare): their own right, else the best of their groups; when no
 *  right names them, a guest share lets everyone read and write, and a share
 *  without any right lets all users read. A share made read-only (quota
 *  reached, trap file touched) never lets anyone write: capped tells it. */
export function accessOf(sh: { permissions: Share["permissions"]; guest?: boolean; quotaFull?: boolean; frozen?: boolean }, user: string, groups: string[]): { perm: Perm; via?: string; capped?: boolean } {
  const perms = sh.permissions ?? {};
  let a: { perm: Perm; via?: string; capped?: boolean } = effectivePerm(perms, user, groups);
  const named = perms[user] !== undefined || perms[ALL_USERS] !== undefined || groups.some((g) => perms["@" + g] !== undefined);
  if (!named) {
    if (sh.guest) a = { perm: "rw", via: GUEST };
    else if (Object.keys(perms).length === 0) a = { perm: "ro", via: ALL_USERS };
  }
  if (a.perm === "rw" && (sh.quotaFull || sh.frozen)) a = { ...a, perm: "ro", capped: true };
  return a;
}
