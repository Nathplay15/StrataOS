// Invitation links of Users and groups (internal/invites): the address an
// invited person opens, and the shapes the API answers.

export interface Invite {
  id: string;
  note?: string;
  created: string;
  createdBy: string;
  expires: string;
  maxUses: number;
  uses: number;
  groups: string[];
  quotaGb?: number;
  approval?: boolean;
  revoked?: string;
  revokedBy?: string;
  state: "active" | "expired" | "revoked" | "used";
}

export interface Application {
  id: string;
  inviteId: string;
  username: string;
  fullName?: string;
  email?: string;
  at: string;
  ip?: string;
  groups: string[];
  quotaGb?: number;
  note?: string;
}

/** The address an invited person opens (the token stays in the path, never in a query). */
export function inviteURL(origin: string, token: string): string {
  return `${origin.replace(/\/$/, "")}/invite/${token}`;
}

/** The token of an invitation page address (/invite/<token>), or "". */
export function inviteToken(pathname: string): string {
  return /^\/invite\/([A-Za-z0-9_-]{43})\/?$/.exec(pathname)?.[1] ?? "";
}

/** The login name proposed from a full name on the invitation page (same rule as Users). */
export function loginFrom(fullName: string): string {
  const w = fullName.normalize("NFD").replace(/[̀-ͯ]/g, "").toLowerCase().replace(/[^a-z0-9 _-]+/g, " ").split(/\s+/).filter(Boolean);
  return (w[0] ?? "").replace(/^[^a-z_]+/, "").slice(0, 32);
}
