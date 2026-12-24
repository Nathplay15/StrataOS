import { describe, expect, it } from "vitest";
import { highlight, queryWords } from "./highlight";

const marks = (text: string, q: string) =>
  highlight(text, q)
    .filter((p) => p.hit)
    .map((p) => p.text);

describe("highlight", () => {
  it("marks the words, whatever their accents and case", () => {
    expect(marks("Réserver le train pour Biarritz cet été", "biarritz ETE")).toEqual(["Biarritz", "été"]);
    expect(marks("Facture EDF de mars", "facture")).toEqual(["Facture"]);
  });
  it("keeps the whole text in order", () => {
    const text = "Le quota btrfs est activé, quota compris";
    expect(highlight(text, "quota").map((p) => p.text).join("")).toBe(text);
    expect(marks(text, "quota")).toEqual(["quota", "quota"]);
  });
  it("marks a word inside a longer one, and letters made of two characters", () => {
    expect(marks("invoices", "invoice")).toEqual(["invoice"]);
    expect(marks("Straße", "STRASSE")).toEqual([]);
    expect(marks("été", "ete")).toEqual(["été"]);
  });
  it("ignores words too short and empty texts", () => {
    expect(highlight("a b c", "a")).toEqual([{ text: "a b c", hit: false }]);
    expect(highlight("", "abc")).toEqual([]);
  });
  it("splits a query into words, longest first", () => {
    expect(queryWords("  l'Été, ÉTÉ — plage ")).toEqual(["plage", "ete"]);
  });
});
