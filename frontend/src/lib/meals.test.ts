import { describe, expect, it } from "vitest";
import { addDays, factorOf, mergeShopping, productOf, weekDays, weekStart } from "./meals";

describe("meals weeks", () => {
  it("starts weeks on Monday", () => {
    expect(weekStart("2026-12-23")).toBe("2026-12-21");
    expect(weekStart("2026-12-21")).toBe("2026-12-21");
    expect(weekStart("2026-12-27")).toBe("2026-12-21");
    expect(weekStart("2027-01-01")).toBe("2026-12-28");
    expect(addDays("2026-12-28", 7)).toBe("2027-01-04");
    expect(weekDays("2026-12-28")).toEqual(["2026-12-28", "2026-12-29", "2026-12-30", "2026-12-31", "2027-01-01", "2027-01-02", "2027-01-03"]);
  });
});

describe("meals shopping list", () => {
  it("scales and adds up the same products", () => {
    const out = mergeShopping([
      { title: "Crêpes", servings: 8, recipeServings: 4, ingredients: ["250 g de farine", "50 cl de lait", "3 oeufs", "# Garniture", "sucre"] },
      { title: "Gâteau", servings: 6, recipeServings: 6, ingredients: ["1 kg farine", "2 oeufs", "1 sachet de levure", "Sucre"] },
      { title: "Soupe", servings: 4, recipeServings: 0, ingredients: ["1 l lait", "sel, poivre"] },
    ], "fr");
    const by = Object.fromEntries(out.map((l) => [l.text.toLowerCase(), l]));
    expect(by["farine"].qty).toBe("1½ kg");
    expect(by["farine"].recipes).toEqual(["Crêpes", "Gâteau"]);
    expect(by["lait"].qty).toBe("2 l");
    expect(by["oeufs"].qty).toBe("8");
    expect(by["levure"].qty).toBe("1 sachet");
    expect(by["sucre"].qty).toBe("");
    expect(by["sel, poivre"].qty).toBe("");
    expect(out.some((l) => l.text === "Garniture")).toBe(false);
  });

  it("keeps different units side by side and ranges", () => {
    const out = mergeShopping([
      { title: "A", servings: 2, recipeServings: 2, ingredients: ["2 tbsp sugar", "2-3 eggs"] },
      { title: "B", servings: 4, recipeServings: 2, ingredients: ["100 g sugar"] },
    ]);
    expect(out[0].qty).toBe("2 tbsp + 200 g");
    expect(out[1].qty).toBe("2–3");
  });

  it("reads products and factors", () => {
    expect(productOf("de  farine")).toBe("farine");
    expect(productOf("of milk")).toBe("milk");
    expect(factorOf({ servings: 6, recipeServings: 4 })).toBe(1.5);
    expect(factorOf({ servings: 6, recipeServings: 0 })).toBe(1);
  });
});
