// The phone home's choices, kept in this browser: which apps sit on the
// home screen (the others are under "All apps") and which cards follow,
// in which order. Pure functions, tested in homePrefs.test.ts.

export const APPS_KEY = "strata-mobile-apps";
export const CARDS_KEY = "strata-mobile-cards";

/** Apps on the home screen of a new phone, when the person can open them. */
export const DEFAULT_HOME_APPS = ["files", "photos", "music", "media", "backup", "appcenter", "storage", "control", "notes", "agenda", "lists", "chat"];
/** Tiles on the home screen before "All apps" (two rows of four). */
export const HOME_APP_SLOTS = 7;
/** Apps never put on the home screen: the home itself. */
const NOT_ON_HOME = new Set(["overview"]);

export const CARD_IDS = ["storage", "protection", "updates", "access", "resources"] as const;
export type CardId = (typeof CARD_IDS)[number];
export const ADMIN_CARDS: ReadonlySet<CardId> = new Set<CardId>(["protection", "updates", "access"]);
export const DEFAULT_CARDS: CardId[] = ["storage", "protection", "updates", "resources"];

/** The apps that may go on the home screen, in the given order. */
export const homeCandidates = (available: string[]) => available.filter((id) => !NOT_ON_HOME.has(id));

/** The apps on the home screen: the saved list (apps still there), or the
 *  defaults the person can open, filled up with the first other apps. */
export function homeApps(saved: string[] | null | undefined, available: string[]): string[] {
  const can = homeCandidates(available);
  const ok = new Set(can);
  if (saved) return saved.filter((id, i) => ok.has(id) && saved.indexOf(id) === i);
  const list = DEFAULT_HOME_APPS.filter((id) => ok.has(id)).slice(0, HOME_APP_SLOTS);
  for (const id of can) {
    if (list.length >= HOME_APP_SLOTS) break;
    if (!list.includes(id)) list.push(id);
  }
  return list;
}

/** Puts an app on the home screen (at the end) or takes it off. */
export function togglePinned(list: string[], id: string, on: boolean): string[] {
  const without = list.filter((x) => x !== id);
  return on ? [...without, id] : without;
}

/** The cards shown: the saved ones this person may see, or the defaults. */
export function shownCards(saved: string[] | null | undefined, admin: boolean): CardId[] {
  const allowed = (id: string): id is CardId => (CARD_IDS as readonly string[]).includes(id) && (admin || !ADMIN_CARDS.has(id as CardId));
  const list: string[] = saved ?? DEFAULT_CARDS;
  return list.filter((id, i): id is CardId => allowed(id) && list.indexOf(id) === i);
}

/** Moves a card up (-1) or down (+1); unchanged at the ends. */
export function moveCard(list: CardId[], id: CardId, delta: number): CardId[] {
  const i = list.indexOf(id);
  const j = i + delta;
  if (i < 0 || j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

/** Shows a card (at the end) or hides it. */
export function toggleCard(list: CardId[], id: CardId, on: boolean): CardId[] {
  const without = list.filter((x) => x !== id);
  return on ? [...without, id] : without;
}

/** Reads a saved list; null when none or unreadable. */
export function readList(key: string): string[] | null {
  try {
    const v = JSON.parse(localStorage.getItem(key) ?? "null");
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : null;
  } catch {
    return null;
  }
}

export function writeList(key: string, list: string[]) {
  try {
    localStorage.setItem(key, JSON.stringify(list));
  } catch {
    /* storage unavailable */
  }
}
