import { describe, expect, it } from "vitest";
import { formatDate, fullName, generationsAbove, indexTree, initials, lifeSpan, nameOfFile, photoURL, relativesOf, searchPeople, shortYear, type FTFamily, type FTPerson } from "./familytree";

const P = (id: string, given: string, surname = "Martin", extra: Partial<FTPerson> = {}): FTPerson => ({ id, given, surname, photos: [], memories: [], ...extra });
const F = (id: string, partners: string[], children: string[]): FTFamily => ({ id, partners, children });
const words = { about: "vers", before: "avant", after: "après" };

describe("family tree helpers", () => {
  const people = [
    P("p1", "Léa", "Martin", { sex: "F", birth: { date: { y: 1990 } } }),
    P("p2", "Paul", "Martin", { sex: "M", birth: { date: { y: 1960 } } }),
    P("p3", "Anne", "Durand", { sex: "F" }),
    P("p4", "Tom", "Martin", { birth: { date: { y: 1988 } } }),
    P("p5", "Julie", "Petit", { sex: "F" }),
    P("p6", "Zoé", "Martin", { birth: { date: { y: 2001 } } }),
    P("p7", "Jean", "Martin", { sex: "M", dead: true }),
    P("p8", "Éloïse", "Bernard", { birth: { date: { y: 2015 }, place: "Saint-Étienne" } }),
  ];
  const families = [F("f1", ["p3", "p2"], ["p1", "p4"]), F("f2", ["p2", "p5"], ["p6"]), F("f3", ["p7"], ["p2"]), F("f4", ["p1"], ["p8"])];
  const ix = indexTree({ people, families });

  it("finds the relatives of a person", () => {
    const r = relativesOf(ix, "p1");
    expect(r.parents.map((p) => p.given)).toEqual(["Paul", "Anne"]); // the father first
    expect(r.grandparents.map((g) => g.map((p) => p.given))).toEqual([["Jean"], []]);
    expect(r.siblings.map((s) => [s.person.given, s.half])).toEqual([["Tom", false], ["Zoé", true]]);
    expect(r.unions).toHaveLength(1);
    expect(r.unions[0].partner).toBeUndefined();
    expect(r.unions[0].children.map((c) => c.given)).toEqual(["Éloïse"]);
    const paul = relativesOf(ix, "p2");
    expect(paul.unions.map((u) => u.partner?.given)).toEqual(["Anne", "Julie"]);
  });

  it("counts generations, even with a loop in an imported file", () => {
    expect(generationsAbove(ix, "p8")).toBe(3);
    const loop = indexTree({ people: [P("a", "A"), P("b", "B")], families: [F("x", ["a"], ["b"]), F("y", ["b"], ["a"])] });
    expect(generationsAbove(loop, "a")).toBe(1);
    expect(relativesOf(loop, "a").parents.map((p) => p.id)).toEqual(["b"]);
  });

  it("searches names without accents, places and years", () => {
    expect(searchPeople(people, "eloise").map((p) => p.id)).toEqual(["p8"]);
    expect(searchPeople(people, "saint etienne").map((p) => p.id)).toEqual(["p8"]);
    expect(searchPeople(people, "martin 1988").map((p) => p.id)).toEqual(["p4"]);
    // By surname, then first name.
    expect(searchPeople(people, "").slice(0, 2).map((p) => p.surname)).toEqual(["Bernard", "Durand"]);
  });

  it("writes dates and life spans", () => {
    expect(formatDate({ y: 1850 }, "fr-FR", words)).toBe("1850");
    expect(formatDate({ q: "about", y: 1850, m: 3 }, "fr-FR", words)).toBe("vers mars 1850");
    expect(formatDate({ y: 1850, m: 3, d: 12 }, "fr-FR", words)).toBe("12 mars 1850");
    expect(formatDate({ text: "Pâques 1850" }, "fr-FR", words)).toBe("Pâques 1850");
    expect(formatDate(undefined, "fr-FR", words)).toBe("");
    expect(shortYear({ q: "before", y: 1900 })).toBe("<1900");
    expect(lifeSpan(P("x", "X", "", { birth: { date: { y: 1850 } }, death: { date: { q: "about", y: 1910 } } }))).toBe("1850 – ~1910");
    expect(lifeSpan(P("x", "X", "", { birth: { date: { y: 1850 } }, dead: true }))).toBe("1850 – †");
    expect(lifeSpan(P("x", "X", "", { death: { date: { y: 1910 } } }))).toBe("† 1910");
    expect(lifeSpan(P("x", "X"))).toBe("");
  });

  it("names, initials, file names and photo addresses", () => {
    expect(fullName({ given: "", surname: "" })).toBe("?");
    expect(fullName({ given: "Jean", surname: "Martin" })).toBe("Jean Martin");
    expect(initials({ given: "éloïse", surname: "Bernard" })).toBe("ÉB");
    expect(nameOfFile("famille_martin.GED")).toBe("famille martin");
    expect(photoURL("t1", "p1", "/srv/a b&c.jpg")).toBe("/api/familytree/trees/t1/people/p1/photo?path=%2Fsrv%2Fa+b%26c.jpg&size=s");
  });
});
