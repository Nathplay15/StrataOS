import { useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { tr } from "../lib/i18n";
import { cx } from "../lib/format";

// The expert fields of a form, folded: "Advanced options" opens them. It
// starts open when one of them already holds a value (an existing task, a
// share with a custom path…), so nothing set before is hidden.
export function AdvancedOptions({ children, open: initial, label, summary }: { children: ReactNode; open?: boolean; label?: string; summary?: ReactNode }) {
  const [open, setOpen] = useState(!!initial);
  return (
    <div className="rounded-xl border border-line">
      <button type="button" className="flex w-full items-center gap-2 px-4 py-2.5 text-left text-[13px] font-medium" aria-expanded={open} onClick={() => setOpen(!open)}>
        <ChevronRight size={15} className={cx("shrink-0 text-muted transition-transform", open && "rotate-90")} />
        <span className="flex-1">{label ?? tr("Advanced options")}</span>
        {summary && !open && <span className="min-w-0 truncate text-[12px] font-normal text-muted">{summary}</span>}
      </button>
      {open && <div className="space-y-4 border-t border-line p-4">{children}</div>}
    </div>
  );
}
