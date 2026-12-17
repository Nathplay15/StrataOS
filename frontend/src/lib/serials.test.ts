import { describe, expect, it } from "vitest";
import { splitSerials } from "./serials";

describe("serial numbers behind details", () => {
  it("takes the serial number out of a missing disk alert", () => {
    expect(splitSerials("A disk of the volume data is missing (S/N STRATA-HDD-2 (StrataVirtual HDD)): the volume is not mounted.")).toEqual({
      text: "A disk of the volume data is missing: the volume is not mounted.",
      detail: "S/N STRATA-HDD-2 (StrataVirtual HDD)",
    });
  });
  it("works in another language and with several disks", () => {
    expect(splitSerials("Il manque un disque du volume data (S/N A (M1), S/N B) : montez-le.")).toEqual({ text: "Il manque un disque du volume data : montez-le.", detail: "S/N A (M1), S/N B" });
  });
  it("leaves other parentheses alone", () => {
    expect(splitSerials("Backup (Photos) failed")).toEqual({ text: "Backup (Photos) failed", detail: "" });
  });
  it("names the disk by its model", () => {
    expect(splitSerials("Disk QEMU HARDDISK (S/N STRATA-HDD-1) fails its SMART health check: replace it")).toEqual({ text: "Disk QEMU HARDDISK fails its SMART health check: replace it", detail: "S/N STRATA-HDD-1" });
  });
});
