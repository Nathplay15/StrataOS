import { useRef, useState, type ReactNode } from "react";
import { MoreHorizontal } from "lucide-react";
import { IconButton, Popover } from "./ui";
import { tr } from "../lib/i18n";

/** The "…" button at the end of a list row, opening its actions (MenuItem
 *  children). The menu closes after a click on one of them. */
export function RowMenu({ name, children }: { name: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLSpanElement>(null);
  return (
    <>
      <span ref={btn} className="inline-flex align-middle"><IconButton title={tr("Actions for {0}", name)} aria-haspopup="menu" aria-expanded={open} onClick={(e) => { e.stopPropagation(); setOpen(!open); }}>
        <MoreHorizontal size={16} />
      </IconButton></span>
      {open && (
        <Popover anchor={btn} onClose={() => setOpen(false)} className="min-w-48 p-1" label={tr("Actions for {0}", name)}>
          <div onClick={() => setOpen(false)}>{children}</div>
        </Popover>
      )}
    </>
  );
}
