import { describe, expect, it } from "vitest";
import { formatQty, minutes, parseIngredient, parseNumber, safeLink, scaleLine, shoppingItem, splitTags } from "./recipes";

describe("parseNumber", () => {
  it("reads whole numbers, decimals and fractions", () => {
    expect(parseNumber("3")).toBe(3);
    expect(parseNumber("1,5")).toBe(1.5);
    expect(parseNumber("1.25")).toBe(1.25);
    expect(parseNumber("1/2")).toBe(0.5);
    expect(parseNumber("1 1/2")).toBe(1.5);
    expect(parseNumber("½")).toBe(0.5);
    expect(parseNumber("1½")).toBe(1.5);
    expect(parseNumber("1/0")).toBeUndefined();
    expect(parseNumber("abc")).toBeUndefined();
  });
});

describe("parseIngredient", () => {
  it("splits quantity, unit and product", () => {
    expect(parseIngredient("200 g de farine")).toMatchObject({ qty: 200, unit: "g", name: "de farine" });
    expect(parseIngredient("200g sugar")).toMatchObject({ qty: 200, unit: "g", name: "sugar" });
    expect(parseIngredient("1 1/2 cups milk")).toMatchObject({ qty: 1.5, unit: "cups", name: "milk" });
    expect(parseIngredient("2-3 oeufs")).toMatchObject({ qty: 2, qtyMax: 3, unit: "", name: "oeufs" });
    expect(parseIngredient("2 à 3 c. à soupe d'huile")).toMatchObject({ qty: 2, qtyMax: 3, unit: "c. à soupe", name: "d'huile" });
    expect(parseIngredient("½ citron")).toMatchObject({ qty: 0.5, name: "citron" });
    expect(parseIngredient("2 gousses d'ail")).toMatchObject({ qty: 2, unit: "gousses", name: "d'ail" });
    expect(parseIngredient("1 grosse pomme")).toMatchObject({ qty: 1, unit: "", name: "grosse pomme" });
  });
  it("keeps lines without quantity and headings", () => {
    expect(parseIngredient("Sel, poivre")).toMatchObject({ unit: "", name: "Sel, poivre" });
    expect(parseIngredient("Sel, poivre").qty).toBeUndefined();
    expect(parseIngredient("# Pour la sauce")).toMatchObject({ heading: true, name: "Pour la sauce" });
    expect(parseIngredient("3D printed spoon").qty).toBeUndefined();
  });
});

describe("scaling", () => {
  it("formats quantities for people", () => {
    expect(formatQty(0.5)).toBe("½");
    expect(formatQty(1.5)).toBe("1½");
    expect(formatQty(0.333)).toBe("⅓");
    expect(formatQty(2)).toBe("2");
    expect(formatQty(1.99)).toBe("2");
    expect(formatQty(312.5)).toBe("313");
    expect(formatQty(1.15, "fr")).toBe("1,15");
  });
  it("scales a line", () => {
    expect(scaleLine("200 g de farine", 1.5)).toBe("300 g de farine");
    expect(scaleLine("3 oeufs", 0.5)).toBe("1½ oeufs");
    expect(scaleLine("2-3 carottes", 2)).toBe("4–6 carottes");
    expect(scaleLine("Sel", 3)).toBe("Sel");
    expect(scaleLine("200 g de farine", 1)).toBe("200 g de farine");
  });
});

describe("shoppingItem", () => {
  it("splits the product from the quantity", () => {
    expect(shoppingItem("200 g de farine", 2)).toEqual({ text: "farine", qty: "400 g" });
    expect(shoppingItem("2 cups of milk", 1)).toEqual({ text: "milk", qty: "2 cups" });
    expect(shoppingItem("Sel, poivre", 2)).toEqual({ text: "Sel, poivre", qty: "" });
    expect(shoppingItem("# Sauce", 1)).toBeNull();
  });
});

describe("helpers", () => {
  it("writes minutes", () => {
    expect(minutes(45)).toBe("45 min");
    expect(minutes(90)).toBe("1 h 30");
    expect(minutes(120)).toBe("2 h");
  });
  it("splits tags", () => {
    expect(splitTags(" dessert, #Facile ,, dessert")).toEqual(["dessert", "Facile"]);
  });
  it("only links web addresses", () => {
    expect(safeLink("https://example.com/a")).toBe("https://example.com/a");
    expect(safeLink("javascript:alert(1)")).toBeNull();
    expect(safeLink("data:text/html,x")).toBeNull();
    expect(safeLink("nope")).toBeNull();
  });
});
