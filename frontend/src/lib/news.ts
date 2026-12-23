// The News app (api/h_news.go): types and the pure helpers of pages/News.tsx.

export interface NewsShare { users: string[]; groups: string[] }

export interface NewsFeed {
  id: string;
  source: string;
  url: string;
  site: string;
  title: string;
  folder: string;
  owner: string;
  mine: boolean;
  shared: boolean;
  share: NewsShare;
  unread: number;
  total: number;
  ok: string;
  checked: string;
  error: string;
  created: string;
}

export interface NewsPrefs { noImages?: boolean; large?: boolean }

export interface NewsHome {
  feeds: NewsFeed[];
  folders: string[];
  prefs: NewsPrefs;
  images: boolean;
  maxFeeds: number;
  intervalMin: number;
}

export interface NewsItem {
  id: string;
  guid: string;
  title: string;
  link: string;
  author?: string;
  summary: string;
  image?: string;
  published: string;
  seen: string;
  source: string;
  feed: string;
  feedTitle: string;
  read: boolean;
  starred: boolean;
  content?: string;
}

export interface NewsSettings {
  off: boolean;
  intervalMin: number;
  retentionDays: number;
  maxFeeds: number;
  noImages: boolean;
  count: number;
  sources: number;
  items: number;
  failing: number;
}

/** What the article list shows. */
export type NewsView =
  | { kind: "all" }
  | { kind: "starred" }
  | { kind: "folder"; folder: string }
  | { kind: "feed"; feed: string };

export interface FeedGroup { folder: string; feeds: NewsFeed[]; unread: number }

/** The feeds of the side bar: own feeds without folder, then each folder
 *  (sorted), then the feeds shared with the caller (folder "" + shared). */
export function groupFeeds(feeds: NewsFeed[]): { loose: NewsFeed[]; folders: FeedGroup[]; shared: NewsFeed[] } {
  const loose: NewsFeed[] = [];
  const shared: NewsFeed[] = [];
  const byFolder = new Map<string, NewsFeed[]>();
  for (const f of feeds) {
    if (!f.mine) shared.push(f);
    else if (!f.folder) loose.push(f);
    else byFolder.set(f.folder, [...(byFolder.get(f.folder) ?? []), f]);
  }
  const folders = [...byFolder.entries()]
    .sort(([a], [b]) => a.localeCompare(b, undefined, { sensitivity: "base" }))
    .map(([folder, list]) => ({ folder, feeds: list, unread: list.reduce((n, f) => n + f.unread, 0) }));
  return { loose, folders, shared };
}

/** Unread articles in all the feeds (a feed followed twice counts once). */
export function totalUnread(feeds: NewsFeed[]): number {
  const seen = new Set<string>();
  let n = 0;
  for (const f of feeds) {
    if (seen.has(f.source)) continue;
    seen.add(f.source);
    n += f.unread;
  }
  return n;
}

/** The query string of GET /api/news/items for a view. */
export function itemsQuery(v: NewsView, unreadOnly: boolean, q: string, offset = 0): string {
  const p = new URLSearchParams();
  if (v.kind === "starred") p.set("starred", "1");
  if (v.kind === "folder") p.set("folder", v.folder);
  if (v.kind === "feed") p.set("feed", v.feed);
  if (unreadOnly && v.kind !== "starred") p.set("unread", "1");
  if (q.trim()) p.set("q", q.trim());
  if (offset) p.set("offset", String(offset));
  return p.toString();
}

/** The article before or after the current one in the list (keyboard j/k). */
export function neighbour(items: Pick<NewsItem, "id" | "source">[], cur: { id: string; source: string } | null, step: 1 | -1): number {
  if (!items.length) return -1;
  const i = cur ? items.findIndex((x) => x.id === cur.id && x.source === cur.source) : -1;
  if (i < 0) return step === 1 ? 0 : -1;
  const j = i + step;
  return j >= 0 && j < items.length ? j : -1;
}

/** An address typed by someone, completed with https:// when it has none. */
export function feedAddress(s: string): string {
  const t = s.trim();
  if (!t) return "";
  return /^[a-z][a-z0-9+.-]*:\/\//i.test(t) ? t : "https://" + t;
}

/** Only web addresses are opened from an article. */
export function safeLink(u: string): string {
  return /^https?:\/\//i.test(u) ? u : "";
}

// The text of an article is sanitized by the NAS; the page checks it again
// before showing it (an inert document, then only these tags and
// attributes), so a mistake on one side is not enough.
const TAGS = new Set(["P", "BR", "HR", "A", "B", "STRONG", "I", "EM", "U", "S", "STRIKE", "DEL", "INS", "SUB", "SUP", "SMALL", "MARK",
  "BLOCKQUOTE", "Q", "CITE", "CODE", "PRE", "KBD", "SAMP", "UL", "OL", "LI", "DL", "DT", "DD", "H3", "H4", "H5", "H6", "TABLE", "THEAD",
  "TBODY", "TFOOT", "TR", "TH", "TD", "CAPTION", "FIGURE", "FIGCAPTION", "IMG", "ABBR", "DIV", "SPAN", "TIME"]);
const ATTRS = new Set(["href", "src", "alt", "title", "width", "height", "loading", "referrerpolicy", "target", "rel", "colspan", "rowspan", "start", "datetime"]);

/** Whether an attribute may stay on an element of an article. */
export function attrAllowed(tag: string, name: string, value: string): boolean {
  name = name.toLowerCase();
  if (!ATTRS.has(name)) return false;
  if (name === "href") return tag === "A" && /^(https?:\/\/|mailto:)/i.test(value);
  if (name === "src") return tag === "IMG" && value.startsWith("/api/news/img?");
  return true;
}

export const tagAllowed = (tag: string) => TAGS.has(tag.toUpperCase());

/** Checks the HTML of an article in the browser (see above). */
export function cleanArticle(html: string): string {
  const doc = new DOMParser().parseFromString(`<!doctype html><body>${html}`, "text/html");
  const walk = (el: Element) => {
    for (const child of [...el.children]) {
      if (!tagAllowed(child.tagName)) {
        child.remove();
        continue;
      }
      for (const a of [...child.attributes]) {
        if (!attrAllowed(child.tagName, a.name, a.value)) child.removeAttribute(a.name);
      }
      if (child.tagName === "A") {
        child.setAttribute("target", "_blank");
        child.setAttribute("rel", "noopener noreferrer nofollow");
      }
      if (child.tagName === "IMG" && !child.getAttribute("src")) {
        child.remove();
        continue;
      }
      walk(child);
    }
  };
  walk(doc.body);
  return doc.body.innerHTML;
}
