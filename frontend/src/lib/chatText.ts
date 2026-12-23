// Message text of the family chat (api/h_chat.go): plain text, never HTML.
// The page shows it as text nodes; only web addresses become links, and only
// http(s) ones (never javascript:, data: or file:).

export type ChatPart = { t: "text"; v: string } | { t: "link"; v: string; href: string };

const urlRe = /\bhttps?:\/\/[^\s<>"']+/gi;
// Punctuation that ends a sentence rather than the address.
const trailing = /[.,;:!?)\]}'"»]+$/;

/** Splits a message into text and links. */
export function chatParts(text: string): ChatPart[] {
  const out: ChatPart[] = [];
  let last = 0;
  for (const m of text.matchAll(urlRe)) {
    let url = m[0];
    const cut = url.match(trailing);
    // A closing parenthesis belongs to the address when it opened one.
    if (cut && !(cut[0] === ")" && url.includes("("))) url = url.slice(0, url.length - cut[0].length);
    const start = m.index ?? 0;
    let href: string;
    try {
      const u = new URL(url);
      if (u.protocol !== "http:" && u.protocol !== "https:") continue;
      href = u.href;
    } catch {
      continue;
    }
    if (start > last) out.push({ t: "text", v: text.slice(last, start) });
    out.push({ t: "link", v: url, href });
    last = start + url.length;
  }
  if (last < text.length) out.push({ t: "text", v: text.slice(last) });
  return out;
}

/** The day of a message, for the separators of the conversation (YYYY-MM-DD, local time). */
export function chatDay(iso: string): string {
  const d = new Date(iso);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

/** Only emoji (up to 3): shown bigger. */
export function onlyEmoji(text: string): boolean {
  const t = text.trim();
  if (!t || t.length > 24) return false;
  return /^(?:\p{Extended_Pictographic}|\p{Emoji_Component}|‍|️|\s)+$/u.test(t) && !/^[\d#*\s]+$/.test(t) && [...t.matchAll(/\p{Extended_Pictographic}/gu)].length <= 3;
}

/** Initials of an account name, for its round avatar. */
export function initials(name: string): string {
  const parts = name.split(/[\s._-]+/).filter(Boolean);
  const s = parts.length > 1 ? parts[0][0] + parts[1][0] : name.slice(0, 2);
  return s.toUpperCase();
}

/** A stable color for an account (hue 0–359). */
export function hue(name: string): number {
  let h = 0;
  for (const c of name) h = (h * 31 + c.codePointAt(0)!) % 360;
  return h;
}
