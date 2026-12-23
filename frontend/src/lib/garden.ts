// Plants and garden app: the built-in vegetable garden calendar and the
// date helpers of the care of the plants (api/h_garden.go).
import { tr, trn } from "./i18n";

/** What can be done with a vegetable in a month. */
export type Task = "sowIndoors" | "sow" | "plant" | "harvest";

export const TASKS: Task[] = ["sowIndoors", "sow", "plant", "harvest"];

export interface Veggie {
  id: string;
  name: string;
  /** Months (1–12) of each task. */
  sowIndoors: number[];
  sow: number[];
  plant: number[];
  harvest: number[];
  /** A short tip for beginners. */
  tip: string;
}

/** Months from a to b included (wrapping over the new year: 10..2). */
export function span(a: number, b: number): number[] {
  const out: number[] = [];
  for (let m = a; ; m = (m % 12) + 1) {
    out.push(m);
    if (m === b) return out;
  }
}

const r = (...ranges: [number, number][]): number[] => [...new Set(ranges.flatMap(([a, b]) => span(a, b)))].sort((x, y) => x - y);
const none: number[] = [];

/** Common vegetables, herbs and fruit of a French kitchen garden, with the
 *  usual months in a temperate climate (northern half of France). */
export const VEGGIES: Veggie[] = [
  { id: "tomato", name: tr("Tomato"), sowIndoors: r([2, 4]), sow: none, plant: r([5, 6]), harvest: r([7, 10]), tip: tr("Plant out after mid-May, when frost is over. Stake the plants and water at the foot, not on the leaves.") },
  { id: "courgette", name: tr("Courgette"), sowIndoors: r([4, 4]), sow: r([5, 6]), plant: r([5, 6]), harvest: r([7, 10]), tip: tr("One or two plants are enough for a family. Pick them small and often.") },
  { id: "cucumber", name: tr("Cucumber"), sowIndoors: r([3, 4]), sow: r([5, 6]), plant: r([5, 6]), harvest: r([7, 9]), tip: tr("Likes heat and regular watering.") },
  { id: "pepper", name: tr("Sweet pepper"), sowIndoors: r([2, 3]), sow: none, plant: r([5, 6]), harvest: r([7, 10]), tip: tr("Needs a warm, sunny spot; sow early indoors.") },
  { id: "aubergine", name: tr("Aubergine"), sowIndoors: r([2, 3]), sow: none, plant: r([5, 6]), harvest: r([7, 10]), tip: tr("Needs a warm, sunny spot; sow early indoors.") },
  { id: "squash", name: tr("Pumpkin and squash"), sowIndoors: r([4, 4]), sow: r([5, 6]), plant: r([5, 6]), harvest: r([9, 10]), tip: tr("Takes a lot of room. Harvest before the first frosts; they keep for months.") },
  { id: "melon", name: tr("Melon"), sowIndoors: r([3, 4]), sow: none, plant: r([5, 6]), harvest: r([7, 9]), tip: tr("Likes heat and regular watering.") },
  { id: "bean", name: tr("Green bean"), sowIndoors: none, sow: r([5, 7]), plant: none, harvest: r([7, 10]), tip: tr("Sow in warm soil, every three weeks for a longer harvest.") },
  { id: "pea", name: tr("Pea"), sowIndoors: none, sow: r([2, 4]), plant: none, harvest: r([5, 7]), tip: tr("Hardy: one of the first sowings of the year.") },
  { id: "broadbean", name: tr("Broad bean"), sowIndoors: none, sow: r([2, 4], [11, 11]), plant: none, harvest: r([5, 7]), tip: tr("Hardy: one of the first sowings of the year.") },
  { id: "carrot", name: tr("Carrot"), sowIndoors: none, sow: r([3, 7]), plant: none, harvest: r([6, 11]), tip: tr("Sow in light soil without stones, then thin out.") },
  { id: "radish", name: tr("Radish"), sowIndoors: none, sow: r([3, 9]), plant: none, harvest: r([4, 10]), tip: tr("Ready in about a month: ideal with children.") },
  { id: "beetroot", name: tr("Beetroot"), sowIndoors: none, sow: r([4, 7]), plant: none, harvest: r([7, 11]), tip: tr("Sow in light soil without stones, then thin out.") },
  { id: "turnip", name: tr("Turnip"), sowIndoors: none, sow: r([3, 4], [7, 9]), plant: none, harvest: r([5, 6], [9, 12]), tip: tr("Quick to grow; the autumn sowing is the easiest.") },
  { id: "potato", name: tr("Potato"), sowIndoors: none, sow: none, plant: r([3, 5]), harvest: r([6, 9]), tip: tr("Plant the tubers when the soil warms up, and earth them up as they grow.") },
  { id: "onion", name: tr("Onion"), sowIndoors: none, sow: r([2, 3], [8, 9]), plant: r([2, 4]), harvest: r([7, 9]), tip: tr("Small bulbs (sets) are the easiest way to start.") },
  { id: "garlic", name: tr("Garlic"), sowIndoors: none, sow: none, plant: r([10, 12], [2, 3]), harvest: r([6, 7]), tip: tr("Plant the cloves tip up; harvest when the leaves turn yellow.") },
  { id: "shallot", name: tr("Shallot"), sowIndoors: none, sow: none, plant: r([2, 3], [10, 11]), harvest: r([6, 7]), tip: tr("Plant the cloves tip up; harvest when the leaves turn yellow.") },
  { id: "leek", name: tr("Leek"), sowIndoors: r([2, 3]), sow: r([3, 5]), plant: r([5, 7]), harvest: r([9, 3]), tip: tr("Stays in the ground all winter: harvest as you need it.") },
  { id: "lettuce", name: tr("Lettuce"), sowIndoors: r([2, 3]), sow: r([3, 8]), plant: r([4, 9]), harvest: r([5, 10]), tip: tr("Sow a few at a time, every two or three weeks.") },
  { id: "lambslettuce", name: tr("Lamb's lettuce"), sowIndoors: none, sow: r([7, 10]), plant: none, harvest: r([10, 3]), tip: tr("A winter salad: sow at the end of summer.") },
  { id: "rocket", name: tr("Rocket"), sowIndoors: none, sow: r([3, 9]), plant: none, harvest: r([4, 11]), tip: tr("Grows fast; sow in half-shade in summer.") },
  { id: "spinach", name: tr("Spinach"), sowIndoors: none, sow: r([3, 4], [8, 10]), plant: none, harvest: r([4, 6], [10, 12]), tip: tr("Goes to seed in the heat: sow in spring or at the end of summer.") },
  { id: "chard", name: tr("Swiss chard"), sowIndoors: none, sow: r([4, 7]), plant: none, harvest: r([6, 11]), tip: tr("Easy and generous: pick the outer leaves.") },
  { id: "cabbage", name: tr("Cabbage"), sowIndoors: r([2, 3]), sow: r([4, 6]), plant: r([5, 7]), harvest: r([8, 2]), tip: tr("Protect young plants from caterpillars with a net.") },
  { id: "broccoli", name: tr("Broccoli"), sowIndoors: none, sow: r([4, 6]), plant: r([6, 7]), harvest: r([8, 11]), tip: tr("Protect young plants from caterpillars with a net.") },
  { id: "celery", name: tr("Celery"), sowIndoors: r([3, 4]), sow: none, plant: r([5, 6]), harvest: r([9, 11]), tip: tr("Needs a lot of water.") },
  { id: "corn", name: tr("Sweet corn"), sowIndoors: r([4, 4]), sow: r([5, 6]), plant: r([5, 6]), harvest: r([8, 9]), tip: tr("Sow in a block rather than one row: the plants pollinate each other.") },
  { id: "strawberry", name: tr("Strawberry"), sowIndoors: none, sow: none, plant: r([3, 4], [8, 9]), harvest: r([5, 7]), tip: tr("Renew the plants every three or four years with their runners.") },
  { id: "basil", name: tr("Basil"), sowIndoors: r([3, 4]), sow: r([5, 6]), plant: r([5, 6]), harvest: r([6, 10]), tip: tr("Afraid of the cold: outside only from mid-May. Pinch out the flowers.") },
  { id: "parsley", name: tr("Parsley"), sowIndoors: none, sow: r([3, 8]), plant: none, harvest: r([5, 12]), tip: tr("Slow to come up (three to four weeks): be patient.") },
  { id: "chives", name: tr("Chives"), sowIndoors: none, sow: r([3, 5]), plant: r([3, 5]), harvest: r([4, 10]), tip: tr("Comes back every year.") },
];

export const veggieById = (id: string) => VEGGIES.find((v) => v.id === id);

/** The vegetables with task in month (1–12). */
export function inMonth(month: number, task: Task, list: Veggie[] = VEGGIES): Veggie[] {
  return list.filter((v) => v[task].includes(month));
}

/** Labels of the tasks. */
export function taskLabel(t: Task): string {
  switch (t) {
    case "sowIndoors": return tr("Sow under cover");
    case "sow": return tr("Sow outside");
    case "plant": return tr("Plant out");
    case "harvest": return tr("Harvest");
  }
}

/* ---------- Care of the plants ---------- */

export type Care = "water" | "feed" | "repot";

export const CARES: Care[] = ["water", "feed", "repot"];

/** Days between two days (YYYY-MM-DD): b − a. */
export function daysBetween(a: string, b: string): number {
  const t = (s: string) => Date.UTC(+s.slice(0, 4), +s.slice(5, 7) - 1, +s.slice(8, 10));
  return Math.round((t(b) - t(a)) / 86400000);
}

/** Today in the browser's time zone (YYYY-MM-DD). */
export function todayISO(d = new Date()): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** When a care is due, said for people: "Today", "In 3 days", "2 days late". */
export function dueText(next: string, today: string): string {
  if (!next) return "";
  const d = daysBetween(today, next);
  if (d === 0) return tr("Today");
  if (d === 1) return tr("Tomorrow");
  if (d < -60) return trn(Math.round(-d / 30), "{0} month late", "{0} months late");
  if (d < 0) return trn(-d, "{0} day late", "{0} days late");
  if (d < 14) return trn(d, "In {0} day", "In {0} days");
  if (d < 60) return trn(Math.round(d / 7), "In {0} week", "In {0} weeks");
  return trn(Math.round(d / 30), "In {0} month", "In {0} months");
}

/** How urgent a care is: late, today, soon (within 2 days) or later. */
export function dueState(next: string, today: string): "late" | "today" | "soon" | "later" | "none" {
  if (!next) return "none";
  const d = daysBetween(today, next);
  return d < 0 ? "late" : d === 0 ? "today" : d <= 2 ? "soon" : "later";
}

/** The intervals offered for watering (days). */
export const WATER_EVERY = [1, 2, 3, 4, 5, 7, 10, 14, 21, 30];
/** … for feeding (days). */
export const FEED_EVERY = [7, 14, 30, 60, 90];
/** … for repotting (months). */
export const REPOT_EVERY = [12, 24, 36];

export function everyText(c: Care, n: number): string {
  if (!n) return tr("Not planned");
  if (c === "repot") return n % 12 === 0 ? trn(n / 12, "Every year", "Every {0} years") : trn(n, "Every month", "Every {0} months");
  if (n % 7 === 0) return trn(n / 7, "Every week", "Every {0} weeks");
  return trn(n, "Every day", "Every {0} days");
}

/** Ready-made plants for beginners: name and usual care. */
export interface Preset { name: string; water: number; feed: number; repot: number }

export const PRESETS: Preset[] = [
  { name: tr("Cactus or succulent"), water: 21, feed: 60, repot: 36 },
  { name: tr("Green house plant"), water: 7, feed: 30, repot: 24 },
  { name: tr("Orchid"), water: 10, feed: 30, repot: 24 },
  { name: tr("Herbs in a pot"), water: 2, feed: 30, repot: 12 },
  { name: tr("Balcony flowers"), water: 2, feed: 14, repot: 0 },
  { name: tr("Vegetable garden bed"), water: 3, feed: 0, repot: 0 },
];
