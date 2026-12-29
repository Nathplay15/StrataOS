import { describe, expect, it, vi } from "vitest";

vi.mock("../../lib/i18n", () => ({ tr: (s: string) => s }));
const { strataState, RECOMMENDED } = await import("./storeState");
const { STRATA_APPS } = await import("../../lib/strataApps");
const { appOff, appInstalled } = await import("../../lib/uilevel");
const { installedWidgets } = await import("../../desktop/widgetList");

const app = (id: string) => STRATA_APPS.find((a) => a.id === id)!;
const b = (id: string, installed: boolean, enabled = true) => ({ id, installed, enabled, starter: false, size: 0, data: [] });

describe("App Center states of StrataOS's apps", () => {
  it("knows the system apps, the store's own apps, components and set-up apps", () => {
    const builtin = new Map([["notes", b("notes", true)], ["budget", b("budget", false)], ["agenda", b("agenda", true, false)]]);
    const none = () => false;
    expect(strataState(app("files"), builtin, {}, none)).toBe("system");
    expect(strataState(app("notes"), builtin, {}, none)).toBe("installed");
    expect(strataState(app("budget"), builtin, {}, none)).toBe("available");
    expect(strataState(app("agenda"), builtin, {}, none)).toBe("disabled");
    expect(strataState(app("ocr"), builtin, { ocr: false }, none)).toBe("available");
    expect(strataState(app("ocr"), builtin, { ocr: true }, none)).toBe("installed");
    expect(strataState(app("passwords"), builtin, {}, none)).toBe("available");
    expect(strataState(app("passwords"), builtin, {}, (id) => id === "vaultwarden")).toBe("installed");
  });
  it("gives every app a shelf and never lets the core be uninstalled", () => {
    for (const a of STRATA_APPS) expect(a.category, a.id).not.toBe("other");
    for (const id of ["files", "storage", "control", "backup", "appcenter"]) expect(app(id).system, id).toBe(true);
    for (const id of RECOMMENDED) expect(app(id), id).toBeTruthy();
  });
});

describe("apps not installed in the menus", () => {
  const ui = { level: "advanced" as const, inUse: [], assistant: true, appsOff: ["notes", "kitty"], notInstalled: ["kitty"] };
  it("hides an app not installed from everyone, a disabled one from users only", () => {
    expect(appOff(ui, "kitty", true)).toBe(true);
    expect(appOff(ui, "notes", true)).toBe(false);
    expect(appOff(ui, "notes", false)).toBe(true);
    expect(appOff(ui, "lists", false)).toBe(false);
    expect(appInstalled(ui, "kitty")).toBe(false);
    expect(appInstalled({ ...ui, notInstalled: undefined }, "kitty")).toBe(true);
  });
  it("drops the widgets of an app not installed", () => {
    expect(installedWidgets(["status", "photos"], ["photos"])).toEqual(["status"]);
    expect(installedWidgets(["status", "photos"], undefined)).toEqual(["status", "photos"]);
  });
});
