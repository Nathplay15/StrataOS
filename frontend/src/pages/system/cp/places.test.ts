import { describe, expect, it, vi } from "vitest";

vi.mock("../../../lib/i18n", () => ({ tr: (s: string) => s }));
const { CARD_PLACE, ALIAS_PLACE } = await import("./places");
const { appById, appForPath, pathOfApp } = await import("../../../desktop/apps");

const control = appById("control")!;
const ids = new Set(control.sections!.map((s) => s.id));

describe("Control Panel places", () => {
  it("puts every Settings card in a module of the Control Panel", () => {
    // The card ids of the classic Settings page (TAB_OF in Settings.tsx).
    const cards = ["settings-advanced-features", "settings-time", "settings-console", "settings-configbackup", "settings-stt", "settings-hdmi", "settings-tv-cec",
      "settings-tv-accessories", "settings-tv-saver", "settings-tv-apps", "settings-tv-profiles", "settings-email", "settings-notifications", "settings-security",
      "settings-2fa", "settings-smb", "settings-performance", "settings-https", "settings-sso", "settings-monitoring", "settings-assistant", "settings-subtitles",
      "settings-office", "settings-components", "settings-tv-flathub", "settings-login-page", "settings-experimental"];
    for (const c of cards) {
      const p = CARD_PLACE[c];
      expect(p, c).toBeDefined();
      expect(p.module === "home" || ids.has(p.module), c).toBe(true);
      const s = control.sections!.find((x) => x.id === p.module);
      expect(s?.hidden ?? false, c).toBe(false);
    }
  });

  it("keeps the former routes, hidden, opening their new module", () => {
    for (const [id, p] of Object.entries(ALIAS_PLACE)) {
      const s = control.sections!.find((x) => x.id === id)!;
      expect(s.hidden, id).toBe(true);
      expect(appForPath(s.path)).toEqual({ app: control, section: id });
      expect(ids.has(p.module)).toBe(true);
    }
    for (const p of ["/system/settings", "/system/energy", "/system/ups", "/system/guard", "/system/sso", "/system/remote", "/shares", "/users"]) expect(appForPath(p)?.app.id, p).toBe("control");
  });

  it("gives the home the address /system/settings", () => {
    expect(pathOfApp("control", "home")).toBe("/system/settings");
  });

  it("groups the listed modules in the study's three groups, in order", () => {
    const groups = control.sections!.filter((s) => !s.hidden).map((s) => s.group);
    expect([...new Set(groups)]).toEqual(["Access & accounts", "System", "Maintenance"]);
  });
});
