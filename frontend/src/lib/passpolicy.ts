// The password rules of the NAS (Users and groups › Advanced), as the
// browser sees them (GET /api/password-policy, or the invitation page):
// enough to show plain-language hints while a password is typed. The server
// (internal/passpolicy) decides; it also refuses the common passwords,
// which the browser does not know.

export interface PolicyView {
  minLength: number;
  mixed: boolean;
  noName: boolean;
  noCommon: boolean;
  expiryDays: number;
}

/** The rule StrataOS always had (8 characters). */
export const BASE_POLICY: PolicyView = { minLength: 8, mixed: false, noName: false, noCommon: false, expiryDays: 0 };

/** Kinds of characters: lowercase letters, capital letters, digits, others. */
export function kinds(pw: string): number {
  let lo = false, up = false, di = false, ot = false;
  for (const ch of pw) {
    if (/\p{Ll}/u.test(ch)) lo = true;
    else if (/\p{Lu}/u.test(ch)) up = true;
    else if (/\p{Nd}/u.test(ch)) di = true;
    else ot = true;
  }
  return [lo, up, di, ot].filter(Boolean).length;
}

export type RuleId = "length" | "mixed" | "name" | "chars";

/** Each rule that applies and whether the password meets it. */
export function rules(p: PolicyView, name: string, pw: string): { id: RuleId; ok: boolean }[] {
  const out: { id: RuleId; ok: boolean }[] = [{ id: "length", ok: [...pw].length >= p.minLength }];
  if (p.mixed) out.push({ id: "mixed", ok: kinds(pw) >= 3 });
  if (p.noName && name) {
    const low = pw.toLowerCase(), n = name.toLowerCase();
    out.push({ id: "name", ok: !low.includes(n) && !low.includes([...n].reverse().join("")) });
  }
  if (/[\n\r:]/.test(pw)) out.push({ id: "chars", ok: false });
  return out;
}

/** Whether the password meets every rule the browser can check. */
export const meets = (p: PolicyView, name: string, pw: string) => rules(p, name, pw).every((r) => r.ok);

/** A rough strength, 0 (weak) to 3 (strong), for the hint under the field:
 *  length counts most, then the kinds of characters. */
export function strength(pw: string): 0 | 1 | 2 | 3 {
  const n = [...pw].length;
  if (n < 8) return 0;
  const k = kinds(pw);
  const score = (n >= 16 ? 2 : n >= 12 ? 1 : 0) + (k >= 3 ? 1 : 0) + (k >= 4 || n >= 20 ? 1 : 0);
  return Math.min(3, Math.max(1, score)) as 1 | 2 | 3;
}
