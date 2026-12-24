// Helpers of the chat extras (api/h_chat_extras.go): voice messages and
// the search of messages. No React here: tested by chatExtras.test.ts.

/** Folds one piece of text for search: lower case, without accents
 *  (the server folds the same way, chat/search.go). */
export function fold(s: string): string {
  return s.normalize("NFD").replace(/\p{Mn}/gu, "").toLowerCase();
}

/** The words of a search, folded (empty: nothing to search). */
export function searchTerms(q: string): string[] {
  const t = fold(q.trim().slice(0, 200)).split(/\s+/).filter(Boolean);
  return t.join("").length < 2 ? [] : t;
}

export type Marked = { v: string; hit: boolean };

/** Splits a text into parts, the words of the search marked (case and
 *  accents ignored, like the server). */
export function markTerms(text: string, terms: string[]): Marked[] {
  if (!terms.length || !text) return text ? [{ v: text, hit: false }] : [];
  // The folded text, and for each of its characters the original one it came from.
  let folded = "";
  const from: number[] = [];
  let i = 0;
  for (const ch of text) {
    const f = fold(ch);
    for (let k = 0; k < f.length; k++) from.push(i);
    folded += f;
    i += ch.length;
  }
  from.push(text.length);
  const hit = new Array<boolean>(text.length).fill(false);
  for (const t of terms) {
    let at = folded.indexOf(t);
    while (at >= 0) {
      const a = from[at], b = from[at + t.length] ?? text.length;
      for (let k = a; k < b; k++) hit[k] = true;
      at = folded.indexOf(t, at + t.length);
    }
  }
  const out: Marked[] = [];
  for (let k = 0; k < text.length; k++) {
    const last = out[out.length - 1];
    if (last && last.hit === hit[k]) last.v += text[k];
    else out.push({ v: text[k], hit: hit[k] });
  }
  return out;
}

/** A short piece of a long text around the first word found. */
export function snippet(text: string, terms: string[], room = 70): string {
  const flat = text.replace(/\s+/g, " ").trim();
  if (flat.length <= room * 2) return flat;
  const f = fold(flat);
  let at = -1;
  for (const t of terms) {
    const i = f.indexOf(t);
    if (i >= 0 && (at < 0 || i < at)) at = i;
  }
  if (at < room) return flat.slice(0, room * 2) + "…";
  const start = at - Math.floor(room / 2);
  return "…" + flat.slice(start, start + room * 2) + (start + room * 2 < flat.length ? "…" : "");
}

/** A duration in seconds as m:ss. */
export function voiceLength(sec: number): string {
  const n = Math.max(0, Math.round(Number.isFinite(sec) ? sec : 0));
  return `${Math.floor(n / 60)}:${String(n % 60).padStart(2, "0")}`;
}

/** The recording format to ask the browser for: Opus in WebM or Ogg, else
 *  AAC in MP4 (Safari); "" lets the browser choose. */
export function voiceMime(supported: (t: string) => boolean): string {
  for (const t of ["audio/webm;codecs=opus", "audio/ogg;codecs=opus", "audio/webm", "audio/mp4;codecs=mp4a.40.2", "audio/mp4"]) {
    if (supported(t)) return t;
  }
  return "";
}

/** Why the browser cannot record ("" when it can). */
export function recordBlocker(env: { secure: boolean; mediaDevices: boolean; recorder: boolean }): "" | "insecure" | "unsupported" {
  if (!env.secure) return "insecure";
  if (!env.mediaDevices || !env.recorder) return "unsupported";
  return "";
}
