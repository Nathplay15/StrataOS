// The Markdown of the Notes app, parsed into a small tree that the page
// renders with React elements (and the PDF export with escaped HTML): no
// HTML from a note ever reaches the page. Supported: headings, paragraphs,
// bold, italic, strikethrough, code, links, images (attachments of the
// note only), bulleted, numbered and checkbox lists, quotes and rules.

export type Inline =
  | { t: "text"; v: string }
  | { t: "b" | "i" | "s"; c: Inline[] }
  | { t: "code"; v: string }
  | { t: "a"; href: string; c: Inline[] }
  | { t: "img"; src: string; alt: string }
  | { t: "br" };

export interface ListItem {
  c: Inline[];
  /** A checkbox item: checked or not. */
  task?: boolean;
  done?: boolean;
  /** Line of the item in the source (0-based), to tick it. */
  line: number;
  sub: Block[];
}

export type Block =
  | { t: "h"; level: number; c: Inline[] }
  | { t: "p"; c: Inline[] }
  | { t: "code"; v: string }
  | { t: "quote"; c: Block[] }
  | { t: "hr" }
  | { t: "list"; ordered: boolean; items: ListItem[] };

/** A link the page may open: web, mail, or a file of the NAS notes. */
export function safeHref(u: string): string | null {
  const s = u.trim();
  if (/^(https?:|mailto:)/i.test(s)) return s;
  if (/^\/api\/notes\/[a-z0-9]+\/files\/[a-z0-9]+(\?[a-z=0-9&]*)?$/.test(s)) return s;
  return null;
}

/** An image shown in a note: only an attachment of a note (nothing is loaded from outside). */
export function safeImage(u: string): string | null {
  const s = u.trim();
  return /^\/api\/notes\/[a-z0-9]+\/files\/[a-z0-9]+$/.test(s) ? s : null;
}

const listRe = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/;
const taskRe = /^\[([ xX])\]\s+(.*)$|^\[([ xX])\]$/;

function indent(s: string): number {
  let n = 0;
  for (const ch of s) {
    if (ch === " ") n++;
    else if (ch === "\t") n += 4;
    else break;
  }
  return n;
}

export function parse(src: string): Block[] {
  return parseLines(src.replace(/\r\n?/g, "\n").split("\n"), 0);
}

function parseLines(lines: string[], offset: number): Block[] {
  const out: Block[] = [];
  let i = 0;
  let para: string[] = [];
  const flush = () => {
    if (para.length) out.push({ t: "p", c: inlineLines(para) });
    para = [];
  };
  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();
    if (trimmed === "") {
      flush();
      i++;
      continue;
    }
    // Fenced code.
    if (/^\s*```/.test(line)) {
      flush();
      const code: string[] = [];
      i++;
      while (i < lines.length && !/^\s*```/.test(lines[i])) code.push(lines[i++]);
      i++;
      out.push({ t: "code", v: code.join("\n") });
      continue;
    }
    const h = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/.exec(line);
    if (h) {
      flush();
      out.push({ t: "h", level: h[1].length, c: inline(h[2]) });
      i++;
      continue;
    }
    if (/^\s{0,3}([-*_])(\s*\1){2,}\s*$/.test(line)) {
      flush();
      out.push({ t: "hr" });
      i++;
      continue;
    }
    if (/^\s{0,3}>/.test(line)) {
      flush();
      const q: string[] = [];
      const start = i;
      while (i < lines.length && /^\s{0,3}>/.test(lines[i])) q.push(lines[i++].replace(/^\s{0,3}>\s?/, ""));
      out.push({ t: "quote", c: parseLines(q, offset + start) });
      continue;
    }
    const m = listRe.exec(line);
    if (m) {
      flush();
      const base = indent(m[1]);
      const ordered = /\d/.test(m[2]);
      const items: ListItem[] = [];
      while (i < lines.length) {
        const lm = listRe.exec(lines[i]);
        if (!lm || indent(lm[1]) !== base || /\d/.test(lm[2]) !== ordered) break;
        const it: ListItem = { c: [], line: offset + i, sub: [] };
        const tm = taskRe.exec(lm[3]);
        if (tm) {
          it.task = true;
          it.done = (tm[1] ?? tm[3]).toLowerCase() === "x";
          it.c = inline(tm[2] ?? "");
        } else {
          it.c = inline(lm[3]);
        }
        i++;
        // Deeper lines belong to the item (a sub-list).
        const subStart = i;
        const sub: string[] = [];
        while (i < lines.length && lines[i].trim() !== "" && indent(lines[i]) > base) sub.push(lines[i++]);
        if (sub.length) {
          const cut = Math.min(...sub.map(indent));
          it.sub = parseLines(sub.map((l) => l.slice(Math.min(cut, indent(l)))), offset + subStart);
        }
        items.push(it);
        // A blank line between items of the same list keeps the list.
        if (i < lines.length && lines[i].trim() === "" && i + 1 < lines.length) {
          const nx = listRe.exec(lines[i + 1]);
          if (nx && indent(nx[1]) === base && /\d/.test(nx[2]) === ordered) i++;
        }
      }
      out.push({ t: "list", ordered, items });
      continue;
    }
    para.push(trimmed);
    i++;
  }
  flush();
  return out;
}

function inlineLines(lines: string[]): Inline[] {
  const out: Inline[] = [];
  lines.forEach((l, k) => {
    if (k) out.push({ t: "br" });
    out.push(...inline(l));
  });
  return out;
}

/** Inline Markdown of one line. */
export function inline(s: string): Inline[] {
  const out: Inline[] = [];
  let text = "";
  const push = (n: Inline) => {
    if (text) out.push({ t: "text", v: text });
    text = "";
    out.push(n);
  };
  let i = 0;
  while (i < s.length) {
    const rest = s.slice(i);
    if (rest[0] === "\\" && rest.length > 1 && /[\\`*_~[\]()#!>-]/.test(rest[1])) {
      text += rest[1];
      i += 2;
      continue;
    }
    if (rest[0] === "`") {
      const end = s.indexOf("`", i + 1);
      if (end > i) {
        push({ t: "code", v: s.slice(i + 1, end) });
        i = end + 1;
        continue;
      }
    }
    const img = /^!\[([^\]]*)\]\(([^)\s]+)\)/.exec(rest);
    if (img) {
      const src = safeImage(img[2]);
      if (src) push({ t: "img", src, alt: img[1] });
      else text += img[1] || "";
      i += img[0].length;
      continue;
    }
    const link = /^\[([^\]]+)\]\(([^)\s]+)\)/.exec(rest);
    if (link) {
      const href = safeHref(link[2]);
      if (href) push({ t: "a", href, c: inline(link[1]) });
      else text += link[1];
      i += link[0].length;
      continue;
    }
    const auto = /^https?:\/\/[^\s<>()]+[^\s<>().,;:!?'"]/.exec(rest);
    if (auto && (i === 0 || /[\s(]/.test(s[i - 1]))) {
      push({ t: "a", href: auto[0], c: [{ t: "text", v: auto[0] }] });
      i += auto[0].length;
      continue;
    }
    let matched = false;
    for (const [mark, t] of [["**", "b"], ["__", "b"], ["~~", "s"], ["*", "i"], ["_", "i"]] as const) {
      if (!rest.startsWith(mark)) continue;
      // _ inside a word (snake_case) is not emphasis.
      if (mark[0] === "_" && i > 0 && /\w/.test(s[i - 1])) continue;
      const end = s.indexOf(mark, i + mark.length);
      if (end > i + mark.length && !/\s/.test(s[i + mark.length]) && !/\s/.test(s[end - 1])) {
        push({ t, c: inline(s.slice(i + mark.length, end)) });
        i = end + mark.length;
        matched = true;
        break;
      }
    }
    if (matched) continue;
    text += rest[0];
    i++;
  }
  if (text) out.push({ t: "text", v: text });
  return out;
}

/** Ticks or unticks the checkbox of a line of the source. */
export function toggleTask(src: string, line: number): string {
  const lines = src.split("\n");
  const l = lines[line];
  if (l === undefined) return src;
  lines[line] = l.replace(/^(\s*(?:[-*+]|\d{1,9}[.)])\s+)\[([ xX])\]/, (_, p: string, c: string) => `${p}[${c === " " ? "x" : " "}]`);
  return lines.join("\n");
}

const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;").replace(/'/g, "&#39;");

function inlineHTML(c: Inline[]): string {
  return c.map((n) => {
    switch (n.t) {
      case "text": return esc(n.v);
      case "br": return "<br>";
      case "code": return `<code>${esc(n.v)}</code>`;
      case "b": return `<strong>${inlineHTML(n.c)}</strong>`;
      case "i": return `<em>${inlineHTML(n.c)}</em>`;
      case "s": return `<del>${inlineHTML(n.c)}</del>`;
      case "a": return `<a href="${esc(n.href)}">${inlineHTML(n.c)}</a>`;
      case "img": return `<img src="${esc(n.src)}" alt="${esc(n.alt)}">`;
    }
  }).join("");
}

/** The tree as HTML, every text escaped (PDF export). */
export function toHTML(blocks: Block[]): string {
  return blocks.map((b) => {
    switch (b.t) {
      case "h": return `<h${b.level}>${inlineHTML(b.c)}</h${b.level}>`;
      case "p": return `<p>${inlineHTML(b.c)}</p>`;
      case "code": return `<pre><code>${esc(b.v)}</code></pre>`;
      case "hr": return "<hr>";
      case "quote": return `<blockquote>${toHTML(b.c)}</blockquote>`;
      case "list": {
        const tag = b.ordered ? "ol" : "ul";
        return `<${tag}>${b.items.map((it) => `<li${it.task ? ' class="task"' : ""}>${it.task ? (it.done ? "☑ " : "☐ ") : ""}${inlineHTML(it.c)}${toHTML(it.sub)}</li>`).join("")}</${tag}>`;
      }
    }
  }).join("\n");
}

/** Counts the checkboxes (all, ticked). */
export function taskCount(blocks: Block[]): [number, number] {
  let all = 0, done = 0;
  const walk = (bs: Block[]) => bs.forEach((b) => {
    if (b.t === "quote") walk(b.c);
    if (b.t === "list") b.items.forEach((it) => { if (it.task) { all++; if (it.done) done++; } walk(it.sub); });
  });
  walk(blocks);
  return [all, done];
}
