import { describe, expect, it } from "vitest";
import type { VG } from "../../lib/types";
import { volumeLV } from "./volumeLV";

const lv = (name: string, snapshot = false) => ({ name, vg: "strata-main", path: `/dev/strata-main/${name}`, size: 1, attr: "", type: "linear", snapshot });
const groups: VG[] = [{ name: "strata-main", size: 1, free: 0, pvCount: 1, lvCount: 2, pvs: [], lvs: [lv("data-1"), lv("snap", true)] }];

describe("the logical volume under a volume", () => {
  it("is found by its path or its mapper name", () => {
    for (const d of ["/dev/strata-main/data-1", "/dev/mapper/strata--main-data--1"]) expect(volumeLV({ devices: [d] }, groups)?.lv.name).toBe("data-1");
  });
  it("is none for a disk, an array, a snapshot or several disks", () => {
    for (const devices of [["/dev/sda"], ["/dev/md/r0"], ["/dev/strata-main/snap"], ["/dev/strata-main/data-1", "/dev/sdb"], []]) expect(volumeLV({ devices }, groups)).toBeNull();
  });
});
