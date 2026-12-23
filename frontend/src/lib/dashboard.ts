import { q } from "./api";
import { tr } from "./i18n";

// The family dashboard (GET /api/tv/dashboard): the home screen of the TV
// and of a wall tablet. The server picks what the screen's account may see;
// these helpers only word it. Shown by pages/tv/TvDashboard.tsx in the TV
// menu, the Family dashboard page and the wall page (/wall#<token>).

export type DashSection = "agenda" | "weather" | "lists" | "photos" | "status";
export const DASH_SECTIONS: DashSection[] = ["agenda", "weather", "lists", "photos", "status"];

export interface DashEvent {
  title: string;
  location?: string;
  start: string;
  end: string;
  allDay?: boolean;
  birthday?: boolean;
  age?: number;
  day: string;
  today?: boolean;
}
export interface DashShopList { id: string; name: string; items: { text: string; qty?: string }[]; more?: number }
export interface DashTask { list: string; text: string; time?: string; assignee?: string; late?: boolean }
export interface DashPhoto { album: string; albumName: string; path: string; date: number }

export interface DashboardData {
  sections: DashSection[];
  kids: boolean;
  wall: boolean;
  user: string;
  now: string;
  events?: DashEvent[];
  weather?: { temperature: number; unit: string; code: number };
  place?: string;
  clock12?: boolean;
  shopping?: DashShopList[];
  tasks?: DashTask[];
  photos?: DashPhoto[];
  status?: "ok" | "warning" | "error";
  agendaOff?: boolean;
  listsOff?: boolean;
  albumsOff?: boolean;
}

export interface DashSettings { off: boolean; hidden: DashSection[]; kidsHidden: DashSection[]; sections: DashSection[] }
export interface WallScreen { id: string; name: string; prefix: string; created: string; lastUsed?: string; lastIp?: string }

/** The name of a part of the dashboard. */
export function sectionLabel(s: DashSection): string {
  switch (s) {
    case "agenda": return tr("Today's agenda");
    case "weather": return tr("Weather");
    case "lists": return tr("Shopping list and tasks");
    case "photos": return tr("Family album slideshow");
    case "status": return tr("State of the NAS");
  }
}

/** The address of a photo of the slideshow. */
export const dashPhotoURL = (p: DashPhoto) => `/api/tv/dashboard/photo${q({ album: p.album, path: p.path })}`;

/** "Good morning" / "Good afternoon" / "Good evening". */
export function greeting(d: Date): string {
  const h = d.getHours();
  if (h >= 5 && h < 12) return tr("Good morning");
  if (h >= 12 && h < 18) return tr("Good afternoon");
  return tr("Good evening");
}

/** The local day of a date, as the server writes it (2006-01-02). */
export function isoDay(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** "Today", "Tomorrow" or the weekday and date of a day (2006-01-02). */
export function dayLabel(day: string, now: Date, locale: string): string {
  const today = isoDay(now);
  const t = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
  if (day === today) return tr("Today");
  if (day === isoDay(t)) return tr("Tomorrow");
  const [y, m, d] = day.split("-").map(Number);
  if (!y || !m || !d) return day;
  return new Date(y, m - 1, d).toLocaleDateString(locale, { weekday: "long", day: "numeric", month: "long" });
}

/** The days of the agenda, in order, with their events. */
export function byDay(events: DashEvent[]): { day: string; events: DashEvent[] }[] {
  const out: { day: string; events: DashEvent[] }[] = [];
  for (const e of events) {
    const last = out[out.length - 1];
    if (last && last.day === e.day) last.events.push(e);
    else out.push({ day: e.day, events: [e] });
  }
  return out;
}

/** The time of an event ("14:00", "All day"), or the age of a birthday. */
export function eventTime(e: DashEvent, locale: string, clock12 = false): string {
  if (e.birthday) return e.age ? tr("{0} years old", e.age) : tr("Birthday");
  if (e.allDay) return tr("All day");
  const d = new Date(e.start);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit", hour12: clock12 });
}

/** The title of an event (a birthday says whose). */
export function eventTitle(e: DashEvent): string {
  return e.birthday ? tr("Birthday: {0}", e.title) : e.title;
}

/** The state of the NAS in plain words, and its tone. */
export function statusLook(level: DashboardData["status"]): { text: string; tone: "ok" | "warn" | "danger" } {
  if (level === "error") return { text: tr("The NAS needs attention: tell the person who looks after it."), tone: "danger" };
  if (level === "warning") return { text: tr("The NAS works, something is worth a look."), tone: "warn" };
  return { text: tr("Everything is fine with the NAS."), tone: "ok" };
}

/** "2 × Milk": a thing to buy with its quantity. */
export function itemText(it: { text: string; qty?: string }): string {
  return it.qty ? `${it.qty} × ${it.text}` : it.text;
}

const WALL_TOKEN = /^stwall_[0-9a-f]{64}$/;

/** The token of a wall tablet in the address fragment (#stwall_…), or "". */
export function wallTokenFrom(hash: string): string {
  const t = hash.replace(/^#/, "").trim();
  return WALL_TOKEN.test(t) ? t : "";
}

/** The address a wall tablet opens. */
export function wallURL(origin: string, token: string): string {
  return `${origin.replace(/\/+$/, "")}/wall#${token}`;
}

/** The next photo of the slideshow (wraps around). */
export function nextIndex(i: number, n: number, step: 1 | -1 = 1): number {
  if (n <= 0) return 0;
  return (((i + step) % n) + n) % n;
}
