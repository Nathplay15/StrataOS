import { describe, expect, it, vi } from "vitest";
import type { UIInfo } from "../lib/types";

vi.mock("../lib/i18n", () => ({ tr: (s: string) => s }));
const { pageOff, appsFor } = await import("./apps");
const { otherNames, namesOf } = await import("../lib/otherNas");

const base: UIInfo = { level: "advanced", inUse: [], assistant: true };
// What the search and Help keep of the "names from other NAS" table.
const kept = (ui: UIInfo, admin: boolean) => otherNames().filter((n) => !pageOff(ui, n.target, admin)).map((n) => n.target.split("#")[0]);

describe("pages of apps not installed or turned off", () => {
  it("keeps every page while everything is installed", () => {
    expect(kept(base, true)).toEqual(otherNames().map((n) => n.target.split("#")[0]));
    expect(kept(base, false)).toEqual(otherNames().map((n) => n.target.split("#")[0]));
  });

  it("leaves out the pages of an app not installed, for everyone", () => {
    // The API also lists a not-installed app in appsOff (older clients).
    const ui: UIInfo = { ...base, notInstalled: ["photos", "downloads"], appsOff: ["photos", "downloads"] };
    for (const admin of [true, false]) {
      const t = kept(ui, admin);
      expect(t).not.toContain("/photos");
      expect(t).not.toContain("/downloads");
      expect(t).toContain("/backup");
      expect(t).toContain("/files");
    }
    // Help's table: no row of a brand leads to the uninstalled page.
    expect(namesOf("Synology").filter((n) => !pageOff(ui, n.target, false)).some((n) => n.target === "/photos")).toBe(false);
  });

  it("leaves out an app turned off for users, keeps it for administrators (like the menus)", () => {
    const ui: UIInfo = { ...base, appsOff: ["music", "media"] };
    expect(kept(ui, false)).not.toContain("/music");
    expect(kept(ui, false)).not.toContain("/media");
    expect(kept(ui, true)).toContain("/music");
    expect(kept(ui, true)).toContain("/media");
  });

  it("agrees with the apps menu", () => {
    const ui: UIInfo = { ...base, notInstalled: ["photos"], appsOff: ["photos", "music"] };
    for (const admin of [true, false]) {
      const listed = new Set(appsFor(ui, admin).map((a) => a.path));
      for (const p of ["/photos", "/music", "/media", "/downloads"]) expect([p, admin, pageOff(ui, p, admin)]).toEqual([p, admin, !listed.has(p)]);
    }
  });

  it("never hides a page that belongs to no app (Control Panel, Storage, Help)", () => {
    const ui: UIInfo = { ...base, notInstalled: ["photos"], appsOff: ["photos"] };
    for (const p of ["/", "/storage/volumes", "/system/remote", "/help", "/migration"]) expect(pageOff(ui, p, false)).toBe(false);
  });
});
