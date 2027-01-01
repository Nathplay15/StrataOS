import { describe, expect, it, vi } from "vitest";
import type { Disk, RaidArray, Volume } from "../../lib/types";

vi.mock("../../lib/i18n", () => ({ tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d)\}/g, (_, i) => String(a[+i])) }));
const { fillTone, storageStatus, isExternal } = await import("./status");

const vol = (o: Partial<Volume> = {}): Volume => ({ id: "v1", name: "volume1", devices: ["/dev/sdb"], fsType: "btrfs", uuid: "u", mountPoint: "/srv/strata/volume1", createdAt: "", mounted: true, usage: { total: 100, used: 10, free: 90 }, shares: [], health: "healthy", ...o });
const disk = (o: Partial<Disk> = {}): Disk => ({ name: "sdb", path: "/dev/sdb", type: "disk", size: 1, model: "WD Red", serial: "S1", vendor: "", rotational: true, transport: "sata", fsType: "", label: "", uuid: "", mountpoints: [], removable: false, temperature: 30, healthy: true, powerOnHours: 1, ...o });
const raid = (o: Partial<RaidArray> = {}): RaidArray => ({ name: "md0", device: "/dev/md0", label: "r0", level: "raid1", size: 1, state: "", health: "healthy", uuid: "", raidDevices: 2, activeDevices: 2, failedDevices: 0, spareDevices: 0, members: [], ...o });

describe("storage status", () => {
  it("is normal when all is well", () => {
    expect(storageStatus([vol()], [disk()], [raid()])).toEqual({ level: "normal", issues: [] });
  });

  it("takes the worst issue, listed first", () => {
    const s = storageStatus(
      [vol({ usage: { total: 100, used: 95, free: 5 } }), vol({ id: "v2", name: "volume2", health: "failed" })],
      [disk({ health: { level: "soon", reason: "" } })],
      [],
    );
    expect(s.level).toBe("serious");
    expect(s.issues.map((i) => i.level)).toEqual(["serious", "warning", "warning"]);
    expect(s.issues[0].text).toBe("Volume volume2 has failed");
  });

  it("tells a readable missing disk from a lost one", () => {
    const m = { missing: 1, total: 2, disks: [], tolerates: 1, canMount: true, mounted: false, group: "g" };
    expect(storageStatus([vol({ missing: m })], [], []).level).toBe("critical");
    expect(storageStatus([vol({ missing: { ...m, canMount: false } })], [], []).level).toBe("serious");
  });

  it("counts an array under a volume once, through the volume", () => {
    const a = raid({ health: "degraded", device: "/dev/md127", label: "volume1" });
    expect(storageStatus([vol({ devices: ["/dev/md/volume1"], health: "degraded" })], [], [a]).issues).toHaveLength(1);
    expect(storageStatus([], [], [a]).issues[0].to).toBe("/storage/raid");
  });

  it("leaves external disks and unmounted USB volumes out", () => {
    const usb = disk({ transport: "usb", healthy: false });
    expect(isExternal(usb)).toBe(true);
    expect(isExternal(disk({ removable: true, system: true }))).toBe(false);
    expect(storageStatus([vol({ usb: true, mounted: false })], [usb], []).level).toBe("normal");
    expect(storageStatus([vol({ mounted: false })], [], []).level).toBe("warning");
  });

  it("flags a failing disk", () => {
    expect(storageStatus([], [disk({ healthy: false })], []).issues[0]).toMatchObject({ level: "critical", to: "/storage/disks" });
  });
});

describe("plain words", () => {
  it("maps the four levels to three", async () => {
    const { plainLevel } = await import("./status");
    expect(["normal", "warning", "critical", "serious"].map((l) => plainLevel(l as never))).toEqual(["normal", "warning", "danger", "danger"]);
  });
  it("gives each disk a state", async () => {
    const { diskLevel } = await import("./status");
    expect(diskLevel(disk())).toBe("normal");
    expect(diskLevel(disk({ healthy: null }))).toBe("normal");
    expect(diskLevel(disk({ healthy: false }))).toBe("danger");
    expect(diskLevel(disk({ health: { level: "now", reason: "" } }))).toBe("danger");
    expect(diskLevel(disk({ health: { level: "soon", reason: "" } }))).toBe("warning");
    expect(diskLevel(disk({ warnings: ["reallocated sectors"] }))).toBe("warning");
    expect(diskLevel(disk({ temperature: 58 }))).toBe("warning");
    expect(diskLevel(disk({ temperature: 58, standby: true }))).toBe("normal");
  });

  it("follows the low-space warning of the volume", () => {
    const at = (used: number, fullPct?: number) => storageStatus([vol({ usage: { total: 100, used, free: 100 - used }, fullPct })], [], []).issues.length;
    expect([at(91), at(89), at(91, 95), at(72, 70)]).toEqual([1, 0, 0, 1]);
    expect([fillTone(79), fillTone(80), fillTone(90), fillTone(91, 95), fillTone(95, 95), fillTone(72, 70)]).toEqual([undefined, "warn", "danger", "warn", "danger", "danger"]);
  });
});
