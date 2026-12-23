// Ingredient lines of the Recipes app: the quantity at the start of a line
// ("200 g flour", "1 1/2 cups milk", "½ citron", "2-3 eggs") is read so the
// recipe can be scaled to another number of servings, and split from the
// product for the shopping list (Lists app).

export interface Ingredient {
  /** A heading line ("# For the sauce"): no quantity. */
  heading: boolean;
  /** The quantity (undefined: none, "salt, pepper"). */
  qty?: number;
  /** Upper bound of a range ("2-3 eggs"). */
  qtyMax?: number;
  /** The unit right after the quantity (g, ml, tbsp…), or "". */
  unit: string;
  /** The rest of the line: the product and its details. */
  name: string;
  /** The line as written. */
  raw: string;
}

const FRACTIONS: Record<string, number> = { "½": 1 / 2, "⅓": 1 / 3, "⅔": 2 / 3, "¼": 1 / 4, "¾": 3 / 4, "⅕": 1 / 5, "⅖": 2 / 5, "⅗": 3 / 5, "⅘": 4 / 5, "⅙": 1 / 6, "⅚": 5 / 6, "⅛": 1 / 8, "⅜": 3 / 8, "⅝": 5 / 8, "⅞": 7 / 8 };
const FRAC_CHARS = Object.keys(FRACTIONS).join("");

// A number: "1", "1.5", "1,5", "1/2", "1 1/2", "1½", "½".
const NUM = `(?:\\d+\\s+\\d+\\s*/\\s*\\d+|\\d+\\s*/\\s*\\d+|\\d+(?:[.,]\\d+)?(?:\\s*[${FRAC_CHARS}])?|[${FRAC_CHARS}])`;
const QTY_RE = new RegExp(`^(${NUM})(?:\\s*(?:-|–|—|à|a|to|bis|tot|~)\\s*(${NUM}))?(?=$|[\\s\\p{L}(])`, "u");

// Units (lower case), the longest first when matching.
const UNITS = [
  "kg", "g", "mg", "lb", "lbs", "oz", "l", "dl", "cl", "ml", "tsp", "tbsp", "tbs", "cup", "cups", "pint", "pints", "quart", "quarts",
  "pinch", "pinches", "clove", "cloves", "slice", "slices", "can", "cans", "pack", "packs", "bunch", "sprig", "sprigs",
  "c. à soupe", "c. à café", "c.à.s", "c.à.c", "cs", "cc", "càs", "càc", "cuillère à soupe", "cuillères à soupe", "cuillère à café", "cuillères à café",
  "pincée", "pincées", "gousse", "gousses", "tranche", "tranches", "sachet", "sachets", "boîte", "boîtes", "brin", "brins", "botte", "bottes", "verre", "verres", "tasse", "tasses",
  "el", "tl", "esslöffel", "teelöffel", "prise", "becher", "stück", "zehe", "zehen", "dose",
  "cucharada", "cucharadas", "cucharadita", "cucharaditas", "taza", "tazas", "pizca", "diente", "dientes",
  "cucchiaio", "cucchiai", "cucchiaino", "cucchiaini", "pizzico", "spicchio", "spicchi",
  "colher de sopa", "colheres de sopa", "colher de chá", "colheres de chá", "pitada", "dente", "dentes", "xícara", "xícaras",
  "eetlepel", "eetlepels", "theelepel", "theelepels", "snufje", "teen", "teentjes", "kopje", "kopjes",
  "克", "千克", "毫升", "升", "勺", "汤匙", "茶匙",
].sort((a, b) => b.length - a.length);

/** Reads a number ("1 1/2", "1,5", "½", "1½"). */
export function parseNumber(s: string): number | undefined {
  s = s.trim();
  let m = s.match(/^(\d+)\s+(\d+)\s*\/\s*(\d+)$/);
  if (m) return +m[3] ? +m[1] + +m[2] / +m[3] : undefined;
  m = s.match(/^(\d+)\s*\/\s*(\d+)$/);
  if (m) return +m[2] ? +m[1] / +m[2] : undefined;
  m = s.match(new RegExp(`^(\\d+(?:[.,]\\d+)?)?\\s*([${FRAC_CHARS}])?$`));
  if (m && (m[1] || m[2])) return (m[1] ? parseFloat(m[1].replace(",", ".")) : 0) + (m[2] ? FRACTIONS[m[2]] : 0);
  return undefined;
}

/** Splits an ingredient line into quantity, unit and product. */
export function parseIngredient(line: string): Ingredient {
  const raw = line.trim();
  if (raw.startsWith("#")) return { heading: true, unit: "", name: raw.replace(/^#+\s*/, ""), raw };
  const m = raw.match(QTY_RE);
  if (!m) return { heading: false, unit: "", name: raw, raw };
  const qty = parseNumber(m[1]);
  const qtyMax = m[2] ? parseNumber(m[2]) : undefined;
  if (qty === undefined) return { heading: false, unit: "", name: raw, raw };
  const glued = /^\p{L}/u.test(raw.slice(m[0].length));
  let rest = raw.slice(m[0].length).trim();
  let unit = "";
  const low = rest.toLowerCase();
  // "200g" is a quantity, "3D glasses" is not.
  if (glued && !UNITS.some((u) => low.startsWith(u) && !/^\p{L}/u.test(rest.slice(u.length)))) return { heading: false, unit: "", name: raw, raw };
  for (const u of UNITS) {
    if (low.startsWith(u)) {
      const after = rest.slice(u.length);
      // A whole word only ("g" of "gousse" is not grams), or a CJK unit.
      if (after === "" || /^[\s.,)]/.test(after) || /^[一-鿿]/.test(u)) {
        unit = rest.slice(0, u.length);
        rest = after.replace(/^\.(?=\s)/, "").trim();
        break;
      }
    }
  }
  return { heading: false, qty, qtyMax, unit, name: rest, raw };
}

/** Writes a quantity for people: common fractions for small amounts,
 *  whole numbers for large ones. */
export function formatQty(n: number, locale = "en"): string {
  if (!isFinite(n) || n <= 0) return "0";
  if (n >= 20) return String(Math.round(n));
  const whole = Math.floor(n);
  const frac = n - whole;
  const nice: [number, string][] = [[1 / 4, "¼"], [1 / 3, "⅓"], [1 / 2, "½"], [2 / 3, "⅔"], [3 / 4, "¾"]];
  if (frac < 0.04) return String(whole);
  if (frac > 0.96) return String(whole + 1);
  for (const [v, c] of nice) {
    if (Math.abs(frac - v) < 0.04) return whole ? `${whole}${c}` : c;
  }
  return n.toLocaleString(locale, { maximumFractionDigits: n < 10 ? 2 : 1 });
}

/** The quantity of a line multiplied by factor ("" without quantity). */
export function scaledQty(ing: Ingredient, factor: number, locale = "en"): string {
  if (ing.qty === undefined) return "";
  let q = formatQty(ing.qty * factor, locale);
  if (ing.qtyMax !== undefined) q += "–" + formatQty(ing.qtyMax * factor, locale);
  return ing.unit ? `${q} ${ing.unit}` : q;
}

/** The line with its quantity multiplied by factor. */
export function scaleLine(line: string, factor: number, locale = "en"): string {
  const ing = parseIngredient(line);
  if (ing.heading || ing.qty === undefined || factor === 1) return ing.heading ? ing.name : line.trim();
  return `${scaledQty(ing, factor, locale)} ${ing.name}`.trim();
}

/** An item of the shopping list: the product and its quantity. */
export function shoppingItem(line: string, factor: number, locale = "en"): { text: string; qty: string } | null {
  const ing = parseIngredient(line);
  if (ing.heading || !ing.name.trim()) return null;
  // "200 g de farine" → "farine"; "2 cups of milk" → "milk".
  const text = ing.qty === undefined ? ing.name : ing.name.replace(/^(?:de |d'|d’|of |di |do |da |van )/i, "");
  return { text: text.slice(0, 200), qty: scaledQty(ing, factor, locale).slice(0, 30) };
}

/** Minutes for people: "45 min", "1 h 30". */
export function minutes(m: number): string {
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60), r = m % 60;
  return r ? `${h} h ${String(r).padStart(2, "0")}` : `${h} h`;
}

/** Splits the tags typed in a field ("dessert, facile"). */
export function splitTags(s: string): string[] {
  const out: string[] = [];
  for (const t of s.split(",")) {
    const x = t.trim().replace(/^#+/, "").trim();
    if (x && !out.some((o) => o.toLowerCase() === x.toLowerCase())) out.push(x);
  }
  return out;
}

/** A web address that can be shown as a link (http or https only). */
export function safeLink(s: string): string | null {
  try {
    const u = new URL(s);
    return u.protocol === "https:" || u.protocol === "http:" ? u.href : null;
  } catch {
    return null;
  }
}
