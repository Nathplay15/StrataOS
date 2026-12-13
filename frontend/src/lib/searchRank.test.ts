import { describe, expect, it } from "vitest";
import { norm, rank, score } from "./searchRank";

const items = [
  { id: "net", labels: ["Réseau", "Network"], keywords: ["ip", "dhcp", "bridge"] },
  { id: "netsvc", labels: ["Services réseau", "Network services"] },
  { id: "storage", labels: ["Gestionnaire de stockage", "Storage Manager"], keywords: ["disk", "raid"] },
  { id: "disks", labels: ["Disques", "Disks"], keywords: ["smart"] },
  { id: "files", labels: ["Fichiers", "Files"] },
  { id: "profile", labels: ["Profil"] },
];
const ids = (q: string, n?: number) => rank(q, items, n).map((x) => x.id);

describe("search ranking", () => {
  it("norm strips accents and case", () => {
    expect(norm("  RÉSEAU ")).toBe("reseau");
  });
  it("accents ignored, exact name first", () => {
    expect(ids("reseau")).toEqual(["net", "netsvc"]);
  });
  it("English name matches", () => {
    expect(ids("network")[0]).toBe("net");
  });
  it("name prefix beats keyword", () => {
    expect(ids("disk")).toEqual(["disks", "storage"]);
  });
  it("keyword only", () => {
    expect(ids("bridge")).toEqual(["net"]);
  });
  it("every word must match", () => {
    expect(ids("net serv")).toEqual(["netsvc"]);
  });
  it("no match and empty query", () => {
    expect(ids("zzz")).toEqual([]);
    expect(ids("")).toEqual([]);
  });
  it("limit", () => {
    expect(ids("e", 2)).toHaveLength(2);
  });
  it("keyword weighs less than a name", () => {
    expect(score("raid", items[2])).toBeGreaterThan(0);
    expect(score("raid", items[2])).toBeLessThan(score("disks", items[3]));
  });
});
