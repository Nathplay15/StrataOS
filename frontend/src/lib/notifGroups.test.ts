import { describe, expect, it } from "vitest";
import { groupNotes, kindsOf, kindsOff, toggleKind } from "./notifGroups";

const n = (id: number, kind: string | undefined, level = "info") => ({ id, time: new Date(id * 1000).toISOString(), level, kind });
const known = (k: string) => ["update", "backup", "storage", "system"].includes(k);

describe("notification groups", () => {
  it("groups by kind, the newest group first, counting unread ones", () => {
    const g = groupNotes([n(9, "backup"), n(8, "update"), n(7, "backup", "error"), n(3, "storage", "warning")], known, 7);
    expect(kindsOf(g)).toEqual(["backup", "update", "storage"]);
    expect(g[0].items.map((x) => x.id)).toEqual([9, 7]);
    expect(g[0].unread).toBe(1);
    expect(g[0].level).toBe("error");
    expect(g[1].unread).toBe(1);
    expect(g[2].unread).toBe(0);
    expect(g[2].level).toBe("warning");
  });

  it("puts unknown or missing kinds under system", () => {
    const g = groupNotes([n(2, "weird"), n(1, undefined), n(0, "system")], known, 0);
    expect(g).toHaveLength(1);
    expect(g[0].kind).toBe("system");
    expect(g[0].items).toHaveLength(3);
    expect(g[0].unread).toBe(2);
  });

  it("returns nothing for no notifications", () => {
    expect(groupNotes([], known, 0)).toEqual([]);
  });
});

describe("kinds turned off", () => {
  it("are none by default, and toggle one by one", () => {
    expect(kindsOff({})).toEqual([]);
    expect(kindsOff({ notifyKindsOff: null })).toEqual([]);
    expect(toggleKind(["vm"], "storage", false)).toEqual(["vm", "storage"]);
    expect(toggleKind(["vm"], "vm", false)).toEqual(["vm"]);
    expect(toggleKind(["vm", "storage"], "vm", true)).toEqual(["storage"]);
  });
});
