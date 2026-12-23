// Meal planning (api/h_meals.go): the days of a week, and the shopping
// list of a week's recipes — each recipe scaled to the servings planned,
// the same product of several recipes added up ("200 g" + "300 g" of
// flour = "500 g").
import { formatQty, parseIngredient } from "./recipes";

export type Slot = "breakfast" | "lunch" | "snack" | "dinner";
export const ALL_SLOTS: Slot[] = ["breakfast", "lunch", "snack", "dinner"];

/** A local date as a day of the API (2006-01-02). */
export function isoDay(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** A day (2006-01-02) as a local date. */
export function parseDay(s: string): Date {
  const [y, m, d] = s.split("-").map(Number);
  return new Date(y, m - 1, d);
}

/** The day n days after day. */
export function addDays(day: string, n: number): string {
  const d = parseDay(day);
  return isoDay(new Date(d.getFullYear(), d.getMonth(), d.getDate() + n));
}

/** The Monday of the week of day. */
export function weekStart(day: string): string {
  const wd = parseDay(day).getDay(); // 0 = Sunday
  return addDays(day, -((wd + 6) % 7));
}

/** The 7 days of the week starting at from. */
export function weekDays(from: string): string[] {
  return Array.from({ length: 7 }, (_, i) => addDays(from, i));
}

/** What the shopping list needs to know of a planned recipe. */
export interface PlannedRecipe {
  title: string;
  servings: number;
  /** Servings the recipe is written for (0: not said, then not scaled). */
  recipeServings: number;
  ingredients: string[];
}

export interface ShoppingLine {
  /** The product ("farine"). */
  text: string;
  /** The total ("500 g", "2 + 1 sachet"), "" without quantity. */
  qty: string;
  /** The recipes it is for. */
  recipes: string[];
}

const LEADING = /^(?:de |d'|d’|du |des |of |di |do |da |van |von )/i;

/** The product of an ingredient line, without "de"/"of" ("200 g de farine" → "farine"). */
export function productOf(name: string): string {
  return name.replace(LEADING, "").replace(/\s+/g, " ").trim();
}

/** The scaling factor of a planned recipe. */
export function factorOf(r: Pick<PlannedRecipe, "servings" | "recipeServings">): number {
  return r.recipeServings > 0 && r.servings > 0 ? r.servings / r.recipeServings : 1;
}

/** Metric units added up together: the base unit and its factor. */
const METRIC: Record<string, [string, number]> = { mg: ["g", 0.001], g: ["g", 1], kg: ["g", 1000], ml: ["ml", 1], cl: ["ml", 10], dl: ["ml", 100], l: ["ml", 1000] };

/** The shopping list of some planned recipes: every ingredient scaled,
 *  the same product added up per unit, in the order first met. */
export function mergeShopping(planned: PlannedRecipe[], locale = "en"): ShoppingLine[] {
  interface Acc { text: string; units: Map<string, { qty: number; max: number; ranged: boolean }>; recipes: string[] }
  const byKey = new Map<string, Acc>();
  for (const r of planned) {
    const f = factorOf(r);
    for (const line of r.ingredients) {
      const ing = parseIngredient(line);
      if (ing.heading) continue;
      const text = productOf(ing.name);
      if (!text) continue;
      const key = text.toLocaleLowerCase(locale);
      let acc = byKey.get(key);
      if (!acc) {
        acc = { text, units: new Map(), recipes: [] };
        byKey.set(key, acc);
      }
      if (!acc.recipes.includes(r.title)) acc.recipes.push(r.title);
      if (ing.qty === undefined) continue;
      let unit = ing.unit.toLocaleLowerCase(locale);
      const base = METRIC[unit];
      const k = base ? base[1] : 1;
      if (base) unit = base[0];
      const u = acc.units.get(unit) ?? { qty: 0, max: 0, ranged: false };
      u.qty += ing.qty * f * k;
      u.max += (ing.qtyMax ?? ing.qty) * f * k;
      u.ranged ||= ing.qtyMax !== undefined;
      acc.units.set(unit, u);
    }
  }
  return [...byKey.values()].map((a) => {
    const parts = [...a.units.entries()].map(([unit, u]) => {
      // 1500 g → 1.5 kg, 1500 ml → 1.5 l.
      if ((unit === "g" || unit === "ml") && u.qty >= 1000) {
        u = { ...u, qty: u.qty / 1000, max: u.max / 1000 };
        unit = unit === "g" ? "kg" : "l";
      }
      let q = formatQty(u.qty, locale);
      if (u.ranged && u.max > u.qty) q += "–" + formatQty(u.max, locale);
      return unit ? `${q} ${unit}` : q;
    });
    return { text: a.text.slice(0, 200), qty: parts.join(" + ").slice(0, 30), recipes: a.recipes };
  });
}
