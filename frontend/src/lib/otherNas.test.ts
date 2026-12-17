import { describe, expect, it } from "vitest";
import { BRANDS, namesOf, otherNames } from "./otherNas";
import { rank } from "./searchRank";

// The table as the search uses it: each name and its other spellings find it.
const items = otherNames().map((n) => ({ ...n, labels: [n.name, ...(n.aka ?? [])], keywords: n.brand ? [n.brand] : [] }));
const first = (q: string) => rank(q, items)[0];

describe("names of other NAS systems", () => {
  it("covers the four brands", () => {
    for (const b of BRANDS) expect(namesOf(b).length).toBeGreaterThan(4);
  });
  it("finds the page here for the names people type", () => {
    const cases: [string, string][] = [
      ["Hyper Backup", "/backup"], ["Hybrid Backup Sync", "/backup"], ["HBS", "/backup"], ["Active Backup", "/backup"],
      ["Package Center", "/apps"], ["QuickConnect", "/system/remote"], ["myQNAPcloud", "/system/remote"], ["UGREENlink", "/system/remote"],
      ["TNAS.online", "/system/remote"], ["Storage Pool", "/storage/volumes"], ["Snapshot Replication", "/storage/volumes"],
      ["Synology Photos", "/photos"], ["QuMagie", "/photos"], ["Download Station", "/downloads"], ["Container Manager", "/docker/containers"],
      ["Container Station", "/docker/containers"], ["Virtualization Station", "/vms"], ["Surveillance Station", "/surveillance"],
      ["Synology Drive", "/files"], ["Qfinder", "/help"], ["Duple Backup", "/backup"], ["TerraSync", "/files"], ["Sync & Backup", "/backup"],
      ["free space", "/storage/analyzer"], ["replace disk", "/storage/disks"], ["recycle bin", "/files"], ["forgotten password", "/help#section-21"],
      ["Synology", "/migration"], ["QNAP", "/migration"], ["UGREEN", "/migration"], ["TerraMaster", "/migration"],
    ];
    for (const [q, target] of cases) expect([q, first(q)?.target]).toEqual([q, target]);
  });
  it("names the brand of each entry", () => {
    expect(first("Hyper Backup")?.brand).toBe("Synology");
    expect(first("UGOS")?.brand).toBe("UGREEN");
    expect(first("TOS")?.brand).toBe("TerraMaster");
  });
  it("translates through the tr it is given", () => {
    const fr: Record<string, string> = { Backup: "Sauvegarde", "Package Center": "Centre de paquets" };
    const t = otherNames((s) => fr[s] ?? s);
    const pc = t.find((n) => n.name === "Package Center")!;
    expect(pc.aka).toContain("Centre de paquets");
    expect(t.find((n) => n.name === "Hyper Backup")!.label).toBe("Sauvegarde");
  });
  it("lists every name once per brand", () => {
    for (const b of BRANDS) {
      const names = namesOf(b).map((n) => n.name);
      expect(new Set(names).size).toBe(names.length);
    }
  });
});
