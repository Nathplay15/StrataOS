import { describe, expect, it, vi } from "vitest";

// i18n.ts reads the browser at import time: English here.
vi.mock("./i18n", () => ({ tr: (s: string) => s }));

const { SIMPLE_MENU, crumb, placeOf, visibleMenu } = await import("./simpleMenu");
const { nav } = await import("../components/navItems");

const all = SIMPLE_MENU.flatMap((s) => s.groups.flatMap((g) => g.paths));

describe("simple-mode menu", () => {
  it("has the six places, in order", () => {
    expect(SIMPLE_MENU.map((s) => s.id)).toEqual(["home", "files", "sharing", "backup", "apps", "settings"]);
  });
  it("puts every page of the classic menu in exactly one place", () => {
    for (const i of nav.flatMap((g) => g.items)) expect(all.filter((p) => p === i.to), i.to).toHaveLength(1);
  });
  it("keeps storage, network, security, updates and hardware inside the settings", () => {
    const settings = SIMPLE_MENU.find((s) => s.id === "settings")!;
    expect(settings.groups.map((g) => g.id)).toEqual(["general", "storage", "network", "security", "updates", "hardware"]);
  });
  it("makes the space analyzer, duplicates, migration and monitor tabs of their pages", () => {
    expect(placeOf(SIMPLE_MENU, "/storage/analyzer")?.group.paths[0]).toBe("/storage/volumes");
    expect(placeOf(SIMPLE_MENU, "/storage/duplicates")?.group.id).toBe("storage");
    expect(placeOf(SIMPLE_MENU, "/migration")?.group.paths[0]).toBe("/backup");
    expect(placeOf(SIMPLE_MENU, "/backup/sync")?.group.id).toBe("backup");
    expect(placeOf(SIMPLE_MENU, "/backup/sync/")?.group.id).toBe("backup");
    expect(placeOf(SIMPLE_MENU, "/system/monitor")?.group.id).toBe("hardware");
  });
  it("drops the pages, entries and places a user does not see", () => {
    const user = visibleMenu((p) => ["/", "/files", "/photos", "/links"].includes(p));
    expect(user.map((s) => s.id)).toEqual(["home", "files", "sharing"]);
    expect(user[0].groups).toHaveLength(1);
    expect(user[0].groups[0].paths).toEqual(["/"]);
  });
  it("says where a page is", () => {
    expect(crumb("/storage/analyzer")).toBe("NAS settings › Storage");
    expect(crumb("/migration")).toBe("Backup");
    expect(crumb("/files#x")).toBe("Files and photos › Files");
    expect(crumb("/nowhere")).toBeUndefined();
  });
  it("never names Docker", () => {
    for (const s of SIMPLE_MENU) for (const l of [s.label, ...s.groups.map((g) => g.label)]) expect(l).not.toMatch(/docker/i);
  });
});
