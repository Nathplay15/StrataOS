import type { Share } from "./types";
import { tr } from "./i18n";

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
