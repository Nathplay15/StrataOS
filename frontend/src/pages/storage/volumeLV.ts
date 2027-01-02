import type { VG, Volume } from "../../lib/types";

export type VolumeLV = { vg: string; lv: VG["lvs"][number] };

const mapper = (s: string) => s.replaceAll("-", "--");

/** The LVM logical volume a volume sits on, the only kind that can take or
 *  drop an SSD cache in place; null for the others (a disk, a RAID array, a
 *  Btrfs volume on several disks). */
export function volumeLV(v: Pick<Volume, "devices">, groups: VG[]): VolumeLV | null {
  if (v.devices.length !== 1) return null;
  for (const g of groups) {
    for (const lv of g.lvs) {
      if (lv.snapshot) continue;
      if ([lv.path, `/dev/${g.name}/${lv.name}`, `/dev/mapper/${mapper(g.name)}-${mapper(lv.name)}`].includes(v.devices[0])) return { vg: g.name, lv };
    }
  }
  return null;
}
