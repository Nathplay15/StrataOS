import { queryWords } from "./highlight";

// Help articles in the global search: the user guide (docs/GUIDE.md or
// GUIDE.fr.md, loaded only when a search is made) cut at its "##" and "###"
// headings. A section is found when every word searched is in its title or
// text (accents and case do not matter); the title counts more.

/** Anchor of a heading in Help (pages/Help.tsx uses the same). */
export const helpSlug = (s: string) => "help-" + s.toLowerCase().normalize("NFD").replace(/[\u0300-\u036f]/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");

export interface HelpSection {
  /** The heading, without markdown. */
  title: string;
  /** Where Help scrolls to. */
  anchor: string;
  /** The chapter it belongs to ("6. Access your files"), for a "###" section. */
  chapter?: string;
  /** The plain text of the section. */
  text: string;
}

/** Markdown of one line as plain text (links, images, emphasis and code marks removed). */
export function plain(line: string, heading = false): string {
  return (heading ? line : line.replace(/^\s*(-|\d+\.)\s+/, ""))
    .replace(/!\[[^\]]*\]\([^)]*\)/g, "")
    .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/[*_`]+/g, "")
    .trim();
}

/** The sections of the guide, in order. Text before the first "##" is left out. */
export function parseGuide(md: string): HelpSection[] {
  const out: HelpSection[] = [];
  let chapter: string | undefined;
  let cur: HelpSection | null = null;
  for (const raw of md.split("\n")) {
    const line = raw.trimEnd();
    const h = /^(##|###) (.*)$/.exec(line);
    if (h) {
      const title = plain(h[2], true);
      if (h[1] === "##") chapter = title;
      cur = { title, anchor: helpSlug(h[2]), chapter: h[1] === "###" ? chapter : undefined, text: "" };
      out.push(cur);
      continue;
    }
    if (!cur || line.startsWith("#") || line.startsWith("![")) continue;
    const t = plain(line);
    if (t) cur.text += (cur.text ? " " : "") + t;
  }
  return out;
}

const fold = (s: string) => s.normalize("NFD").replace(/\p{Mn}/gu, "").toLowerCase();

/** An extract of about len characters around the first word found. */
export function extract(text: string, words: string[], len = 160): string {
  const f = fold(text);
  // Folding can change lengths (rare letters); then the start is the best guess.
  const at = Math.min(...words.map((w) => f.indexOf(w)).filter((i) => i >= 0), Infinity);
  if (!isFinite(at) || text.length <= len) return text.length <= len ? text : text.slice(0, len).trimEnd() + "…";
  let start = Math.max(0, at - Math.floor(len / 3));
  if (start > 0) {
    const sp = text.indexOf(" ", start);
    start = sp >= 0 && sp < at ? sp + 1 : start;
  }
  const end = Math.min(text.length, start + len);
  return (start > 0 ? "…" : "") + text.slice(start, end).trim() + (end < text.length ? "…" : "");
}

/** The sections matching q, the best first: every word must be found. */
export function searchHelp(sections: HelpSection[], q: string, limit = 5): { section: HelpSection; snippet: string }[] {
  const words = queryWords(q);
  if (words.length === 0) return [];
  const scored: { section: HelpSection; score: number; i: number }[] = [];
  sections.forEach((s, i) => {
    const title = fold(s.title);
    const text = fold(s.text);
    let score = 0;
    for (const w of words) {
      const inTitle = title.includes(w);
      const inText = text.includes(w);
      if (!inTitle && !inText) return;
      score += (inTitle ? 10 : 0) + (inText ? 1 : 0);
    }
    scored.push({ section: s, score, i });
  });
  scored.sort((a, b) => b.score - a.score || a.i - b.i);
  return scored.slice(0, limit).map(({ section }) => ({ section, snippet: extract(section.text, words) }));
}
