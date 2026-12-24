// Highlighting of the words of a search in a result (the extracts of the
// global search): accents and case do not matter, as on the NAS.

/** One piece of a text: hit is true for the words searched. */
export interface Piece {
  text: string;
  hit: boolean;
}

/** A character without its accents, in lower case (may be empty or longer). */
const foldChar = (c: string) => c.normalize("NFD").replace(/\p{Mn}/gu, "").toLowerCase();

/** The words of a query, folded (letters and digits; at least 2 characters). */
export function queryWords(q: string): string[] {
  const words = foldChar(q).split(/[^\p{L}\p{N}]+/u).filter((w) => w.length >= 2);
  return [...new Set(words)].sort((a, b) => b.length - a.length);
}

/** Splits text into pieces, the occurrences of the words of q marked. */
export function highlight(text: string, q: string): Piece[] {
  const words = queryWords(q);
  if (!text || words.length === 0) return text ? [{ text, hit: false }] : [];
  // The folded text, and for each of its characters the original one it comes from.
  let folded = "";
  const from: number[] = [];
  const chars = Array.from(text);
  chars.forEach((c, i) => {
    const f = foldChar(c);
    for (let k = 0; k < f.length; k++) from.push(i);
    folded += f;
  });
  // Marked characters of the original text.
  const marked = new Array<boolean>(chars.length).fill(false);
  for (const w of words) {
    for (let i = folded.indexOf(w); i >= 0; i = folded.indexOf(w, i + w.length)) {
      for (let k = from[i]; k <= from[i + w.length - 1]; k++) marked[k] = true;
    }
  }
  // A combining accent (folded to nothing) goes with the letter before it.
  for (let i = 1; i < chars.length; i++) if (foldChar(chars[i]) === "" && marked[i - 1]) marked[i] = true;
  const out: Piece[] = [];
  for (let i = 0; i < chars.length; i++) {
    const last = out[out.length - 1];
    if (last && last.hit === marked[i]) last.text += chars[i];
    else out.push({ text: chars[i], hit: marked[i] });
  }
  return out;
}
