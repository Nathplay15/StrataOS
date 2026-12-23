import { describe, expect, it, vi } from "vitest";

// i18n.ts reads the browser at import time: English here.
vi.mock("../../lib/i18n", () => ({ tr: (s: string) => s, trn: (_n: number, a: string) => a, srv: (s: string) => s, lang: "en", locale: "en-GB" }));

const { appActions, permLabel } = await import("./TvApps");
type App = Parameters<typeof appActions>[0];

const app = (p: Partial<App>): App => ({
  id: "x", name: "X", kind: "web", color: "#000000", text: "#FFFFFF", drm: false, countries: [], inRow: false, hidden: [], server: "", local: false,
  missing: "", package: "", group: "video", notes: [], gamepad: false, other: false, removed: false, component: "", ...p,
});

describe("TV store actions", () => {
  it("keeps the usual actions of the other apps", () => {
    expect(appActions(app({}))).toEqual([]);
    expect(appActions(app({ inRow: true }))).toEqual(["left", "right", "remove"]);
  });
  it("installs an app from Flathub first, when the TV may", () => {
    const f = { id: "flatpak:tv.kodi.Kodi", kind: "flatpak", flatpak: "tv.kodi.Kodi", missing: "flatpak" };
    expect(appActions(app({ ...f, tvInstall: true }))).toEqual(["install"]);
    expect(appActions(app({ ...f, tvInstall: false }))).toEqual([]);
    expect(appActions(app({ ...f, tvInstall: true, busy: "install" }))).toEqual([]);
  });
  it("offers update and uninstall on an installed app", () => {
    const f = { id: "flatpak:tv.kodi.Kodi", kind: "flatpak", flatpak: "tv.kodi.Kodi", tvInstall: true };
    expect(appActions(app(f))).toEqual(["add", "uninstall"]);
    expect(appActions(app({ ...f, inRow: true, update: true }))).toEqual(["left", "right", "remove", "update", "uninstall"]);
    expect(appActions(app({ ...f, tvInstall: false }))).toEqual(["add"]);
  });
  it("cannot install while Flatpak itself is missing", () => {
    expect(appActions(app({ kind: "flatpak", missing: "install", tvInstall: true }))).toEqual([]);
  });
  it("says every permission plainly", () => {
    for (const p of ["internet", "sound", "gamepads", "devices", "bluetooth", "files-own", "files-home", "files-all", "services", "programs"]) expect(permLabel(p)).not.toBe(p);
  });
});
