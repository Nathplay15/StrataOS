import type { Perm } from "../lib/types";
import { cx } from "../lib/format";
import { tr } from "../lib/i18n";

/** The right of one person or group on a shared folder: read and write,
 *  read only, no access, or not set ("—": the rights of their groups apply). */
export function PermPicker({ value, onChange, label }: { value?: Perm; onChange: (p?: Perm) => void; label?: string }) {
  const opts: { v?: Perm; label: string; cls: string }[] = [
    { v: "rw", label: tr("Read and write"), cls: "bg-ok text-white" },
    { v: "ro", label: tr("Read only"), cls: "bg-accent-fill text-white" },
    { v: "none", label: tr("No access"), cls: "bg-danger-fill text-white" },
    { v: undefined, label: "—", cls: "bg-panel text-fg shadow-sm" },
  ];
  return (
    <div role="group" aria-label={label} className="inline-flex flex-wrap rounded-[var(--radius-ctl)] bg-field p-0.5">
      {opts.map((o) => (
        <button key={o.label} type="button" title={o.v ? undefined : tr("Not set: the rights of the person's groups apply, or none")} aria-pressed={value === o.v} onClick={() => onChange(o.v)} className={cx("rounded-md px-2 py-1 text-[11.5px] font-medium transition", value === o.v ? o.cls : "text-muted hover:text-fg")}>{o.label}</button>
      ))}
    </div>
  );
}
