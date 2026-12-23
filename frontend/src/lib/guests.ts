// Helpers of the guest passes app (pages/Guests.tsx, pages/GuestPass.tsx).

/** Ends a pass can be given for, from the "Until when?" choice. */
export type Duration = "3h" | "tonight" | "1d" | "3d" | "1w" | "custom";

/** The end of a pass for a choice at now; custom: the date typed (a datetime-local value). */
export function passEnd(choice: Duration, now: Date, custom = ""): Date | null {
  const d = new Date(now.getTime());
  switch (choice) {
    case "3h":
      return new Date(now.getTime() + 3 * 3600_000);
    case "tonight":
      // Tomorrow morning at 9: a babysitter's evening, the night included.
      d.setDate(d.getDate() + 1);
      d.setHours(9, 0, 0, 0);
      return d;
    case "1d":
      return new Date(now.getTime() + 24 * 3600_000);
    case "3d":
      return new Date(now.getTime() + 3 * 24 * 3600_000);
    case "1w":
      return new Date(now.getTime() + 7 * 24 * 3600_000);
    case "custom": {
      if (!custom) return null;
      const t = new Date(custom);
      return isNaN(t.getTime()) ? null : t;
    }
  }
}

/** A datetime-local value for a date (local time, minutes). */
export function localInput(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

/** The address a guest opens (the token stays in the path, never in a query). */
export function passURL(origin: string, token: string): string {
  return `${origin.replace(/\/$/, "")}/g/${token}`;
}

/** The token of a guest page address (/g/<token>), or "". */
export function passToken(pathname: string): string {
  return /^\/g\/([A-Za-z0-9_-]{32})\/?$/.exec(pathname)?.[1] ?? "";
}

/** A tel: link for a phone number, or "" when it is not one. */
export function telLink(phone: string): string {
  const p = phone.trim();
  if (!/^\+?[0-9][0-9 ().\-/]*$/.test(p)) return "";
  return "tel:" + p.replace(/[^0-9+]/g, "");
}

/** Time left before end, in plain units (for "still N hours"). */
export function timeLeft(end: Date, now: Date): { unit: "minutes" | "hours" | "days"; n: number } | null {
  const ms = end.getTime() - now.getTime();
  if (ms <= 0) return null;
  const min = Math.ceil(ms / 60_000);
  if (min < 120) return { unit: "minutes", n: min };
  const h = Math.round(min / 60);
  if (h < 48) return { unit: "hours", n: h };
  return { unit: "days", n: Math.round(h / 24) };
}
