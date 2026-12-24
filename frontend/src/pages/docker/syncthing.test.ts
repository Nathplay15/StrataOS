import { describe, expect, it, vi } from "vitest";

vi.mock("../../lib/i18n", () => ({ tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])), lang: "en", locale: "en-GB" }));

const { folderTypeLabel, normalizeDeviceID, shortID, syncFolderChanges } = await import("./syncthing");
const { STRATA_APPS } = await import("../../lib/strataApps");

describe("syncthing", () => {
  it("is a StrataOS app set up on its page, from the catalog's Syncthing", () => {
    const st = STRATA_APPS.find((a) => a.id === "syncthing")!;
    expect(st.kind).toBe("package");
    expect(st.setup).toBe(true);
    expect(st.catalog).toBe("syncthing");
    expect(st.component).toBe("syncthing");
    expect(st.open).toBe("/apps/syncthing");
    expect(st.license).toBe("MPL-2.0");
  });
  it("says how a folder syncs", () => {
    expect(folderTypeLabel("sendreceive")).toBe("Both ways");
    expect(folderTypeLabel("sendonly")).toBe("From the NAS only");
    expect(folderTypeLabel("other")).toBe("other");
  });
  it("reads a device ID typed or pasted", () => {
    const id = "MFZWI3D-BONSGYC-YLTMRWG-C43ENR5-QXGZCMT-2LMQK3S-SWA5QFS-TXMKTAE";
    expect(normalizeDeviceID(" mfzwi3d-bonsgyc-yltmrwg-c43enr5-qxgzcmt-2lmqk3s-swa5qfs-txmktae\n")).toBe(id);
    expect(normalizeDeviceID(id.replace(/-/g, ""))).toBe(id);
    expect(normalizeDeviceID("1234")).toBe("");
    expect(normalizeDeviceID(id.replace("M", "1"))).toBe("");
    expect(shortID(id)).toBe("MFZWI3D");
  });
  it("sees when the folders change", () => {
    const binds = [{ src: "/srv/strata/v/Docs", dst: "/srv/strata/v/Docs", rw: true }];
    expect(syncFolderChanges(binds, new Map([["/srv/strata/v/Docs", true]]))).toBe(false);
    expect(syncFolderChanges(binds, new Map([["/srv/strata/v/Docs", false]]))).toBe(true);
    expect(syncFolderChanges(binds, new Map())).toBe(true);
    expect(syncFolderChanges([], new Map())).toBe(false);
  });
});
