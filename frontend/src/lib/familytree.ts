// The Family tree app ("Arbre généalogique", api/h_familytree.go): types and
// the pure helpers of the page (names, dates, the relatives of a person,
// the search).

export type Qualifier = "" | "about" | "before" | "after";
/** A date of genealogy: often a year only; text: a date in words, kept as written. */
export interface FTDate { q?: Qualifier; y?: number; m?: number; d?: number; text?: string }
export interface FTEvent { date?: FTDate; place?: string }
export interface FTMemory { id: string; title: string; day: string }

export interface FTPerson {
  id: string;
  given: string;
  surname: string;
  sex?: "M" | "F" | "";
  birth?: FTEvent;
  death?: FTEvent;
  dead?: boolean;
  notes?: string;
  /** Paths of the photos that can be shown (the first is the portrait). */
  photos: string[];
  /** Photos that can no longer be shown (editors only). */
  missing?: number;
  /** Linked Journal memories the caller may read. */
  memories: FTMemory[];
}

export interface FTFamily { id: string; partners: string[]; children: string[]; married?: FTEvent; divorced?: boolean }
export interface FTShare { users: string[]; groups: string[]; edit?: boolean }

export interface FTTree {
  id: string;
  name: string;
  owner: string;
  mine: boolean;
  canEdit: boolean;
  shared: boolean;
  share?: FTShare;
  root: string;
  people: FTPerson[];
  families: FTFamily[];
  updated: string;
}

export interface FTSummary { id: string; name: string; owner: string; people: number; shared: boolean; mine: boolean; canEdit: boolean; updated: string; rootName?: string }

export interface ImportReport { people: number; families: number; skipped: number; media: number }

/** What the editor sends about a person. */
export interface PersonInput {
  given: string;
  surname: string;
  sex: "M" | "F" | "";
  birth: FTEvent;
  death: FTEvent;
  dead: boolean;
  notes: string;
  photos: string[];
  journal: string[];
}

export type Relation = "parent" | "child" | "partner";

export const photoURL = (tree: string, person: string, path: string, size: "s" | "l" = "s") =>
  `/api/familytree/trees/${encodeURIComponent(tree)}/people/${encodeURIComponent(person)}/photo?${new URLSearchParams({ path, size })}`;

export function fullName(p: Pick<FTPerson, "given" | "surname">): string {
  return [p.given, p.surname].filter(Boolean).join(" ") || "?";
}

export function initials(p: Pick<FTPerson, "given" | "surname">): string {
  const a = [...(p.given || "")][0] ?? "", b = [...(p.surname || "")][0] ?? "";
  return (a + b).toUpperCase() || "?";
}

/** Words of the qualifiers, in the interface's language. */
export interface DateWords { about: string; before: string; after: string }

/** "12 March 1850", "March 1850", "about 1850", or the date in words. */
export function formatDate(d: FTDate | undefined, locale: string, words: DateWords): string {
  if (!d) return "";
  if (!d.y) return d.text ?? "";
  let s: string;
  if (d.m && d.d) s = new Intl.DateTimeFormat(locale, { timeZone: "UTC", day: "numeric", month: "long", year: "numeric" }).format(new Date(Date.UTC(d.y, d.m - 1, d.d, 12)));
  else if (d.m) s = new Intl.DateTimeFormat(locale, { timeZone: "UTC", month: "long", year: "numeric" }).format(new Date(Date.UTC(d.y, d.m - 1, 1, 12)));
  else s = String(d.y);
  return d.q ? `${words[d.q]} ${s}` : s;
}

/** The year of a date, short: "1850", "~1850", "<1850", ">1850". */
export function shortYear(d: FTDate | undefined): string {
  if (!d?.y) return "";
  return ({ "": "", about: "~", before: "<", after: ">" } as const)[d.q ?? ""] + d.y;
}

/** What a life span is written from (a person, or a box of the chart). */
export type Life = Pick<FTPerson, "birth" | "death" | "dead">;

export const isDeceased = (p: Life) => !!(p.dead || p.death?.date?.y || p.death?.date?.text || p.death?.place);

/** "1850 – 1912", "1990", "† 1912", "" */
export function lifeSpan(p: Life): string {
  const b = shortYear(p.birth?.date), d = shortYear(p.death?.date);
  if (b && d) return `${b} – ${d}`;
  if (b) return isDeceased(p) ? `${b} – †` : b;
  if (d) return `† ${d}`;
  return "";
}

/** Indexes of a tree: people by id, the families each one is a child or a partner in. */
export interface TreeIndex {
  people: Map<string, FTPerson>;
  childIn: Map<string, FTFamily[]>;
  partnerIn: Map<string, FTFamily[]>;
}

export function indexTree(t: Pick<FTTree, "people" | "families">): TreeIndex {
  const people = new Map(t.people.map((p) => [p.id, p]));
  const childIn = new Map<string, FTFamily[]>(), partnerIn = new Map<string, FTFamily[]>();
  const add = (m: Map<string, FTFamily[]>, k: string, f: FTFamily) => {
    const l = m.get(k);
    if (l) l.push(f);
    else m.set(k, [f]);
  };
  for (const f of t.families) {
    for (const c of f.children) add(childIn, c, f);
    for (const p of f.partners) add(partnerIn, p, f);
  }
  return { people, childIn, partnerIn };
}

/** A couple (or one parent) of a person, with their children. */
export interface Union { family: FTFamily; partner?: FTPerson; children: FTPerson[] }

export interface Relatives {
  /** Father and mother (or the parents in the order of the family). */
  parents: FTPerson[];
  /** The parents of each parent, in the same order. */
  grandparents: FTPerson[][];
  siblings: { person: FTPerson; half: boolean }[];
  unions: Union[];
}

const byBirth = (a: FTPerson, b: FTPerson) => (a.birth?.date?.y ?? 9999) - (b.birth?.date?.y ?? 9999) || ((a.birth?.date?.m ?? 0) - (b.birth?.date?.m ?? 0)) || ((a.birth?.date?.d ?? 0) - (b.birth?.date?.d ?? 0));

/** Men first (the usual place of the father), then the others. */
function parentOrder(ps: FTPerson[]): FTPerson[] {
  return [...ps].sort((a, b) => (a.sex === "M" ? 0 : a.sex === "F" ? 1 : 2) - (b.sex === "M" ? 0 : b.sex === "F" ? 1 : 2));
}

function parentsOf(ix: TreeIndex, id: string): FTPerson[] {
  const out: FTPerson[] = [];
  for (const f of ix.childIn.get(id) ?? []) for (const p of f.partners) {
    const x = ix.people.get(p);
    if (x && !out.includes(x)) out.push(x);
  }
  return parentOrder(out);
}

export function relativesOf(ix: TreeIndex, id: string): Relatives {
  const parents = parentsOf(ix, id);
  const grandparents = parents.map((p) => parentsOf(ix, p.id));
  const siblings: Relatives["siblings"] = [];
  const parentIds = new Set(parents.map((p) => p.id));
  const seen = new Set([id]);
  // Full brothers and sisters: the same family; half: a family of one parent only.
  for (const f of ix.childIn.get(id) ?? []) for (const c of f.children) {
    const x = ix.people.get(c);
    if (x && !seen.has(c)) { seen.add(c); siblings.push({ person: x, half: false }); }
  }
  for (const pid of parentIds) for (const f of ix.partnerIn.get(pid) ?? []) for (const c of f.children) {
    const x = ix.people.get(c);
    if (x && !seen.has(c)) {
      seen.add(c);
      const same = parentsOf(ix, c).map((p) => p.id);
      siblings.push({ person: x, half: !(same.length === parentIds.size && same.every((s) => parentIds.has(s))) });
    }
  }
  siblings.sort((a, b) => byBirth(a.person, b.person));
  const unions: Union[] = (ix.partnerIn.get(id) ?? []).map((family) => {
    const other = family.partners.find((p) => p !== id);
    return {
      family,
      partner: other ? ix.people.get(other) : undefined,
      children: family.children.map((c) => ix.people.get(c)).filter((x): x is FTPerson => !!x),
    };
  });
  return { parents, grandparents, siblings, unions };
}

/** Lowers and strips accents ("eloise" finds "Éloïse"). */
export const fold = (s: string) => s.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();

/** The people whose names (or birth place, or a year) hold every word of q, by surname then first name. */
export function searchPeople(people: FTPerson[], q: string): FTPerson[] {
  const words = fold(q).split(/\s+/).filter(Boolean);
  const out = people.filter((p) => {
    if (!words.length) return true;
    const hay = fold(`${p.given} ${p.surname} ${p.birth?.place ?? ""} ${p.birth?.date?.y ?? ""} ${p.death?.date?.y ?? ""}`);
    return words.every((w) => hay.includes(w));
  });
  return out.sort((a, b) => fold(a.surname).localeCompare(fold(b.surname)) || fold(a.given).localeCompare(fold(b.given)) || byBirth(a, b));
}

/** The number of generations above a person (bounded: a file may hold loops). */
export function generationsAbove(ix: TreeIndex, id: string, max = 50): number {
  let level: string[] = [id], n = 0;
  const seen = new Set<string>([id]);
  while (level.length && n < max) {
    const next: string[] = [];
    for (const x of level) for (const p of parentsOf(ix, x)) if (!seen.has(p.id)) { seen.add(p.id); next.push(p.id); }
    if (!next.length) break;
    level = next;
    n++;
  }
  return n;
}

export function emptyInput(): PersonInput {
  return { given: "", surname: "", sex: "", birth: {}, death: {}, dead: false, notes: "", photos: [], journal: [] };
}

export function inputOf(p: FTPerson): PersonInput {
  return {
    given: p.given, surname: p.surname, sex: p.sex ?? "", birth: { date: { ...p.birth?.date }, place: p.birth?.place ?? "" },
    death: { date: { ...p.death?.date }, place: p.death?.place ?? "" }, dead: !!p.dead, notes: p.notes ?? "",
    photos: [...p.photos], journal: p.memories.map((m) => m.id),
  };
}

/** A file name without its extension, as the name of an imported tree. */
export function nameOfFile(name: string): string {
  return name.replace(/\.(ged|gedcom|txt)$/i, "").replace(/[_]+/g, " ").trim().slice(0, 200);
}
