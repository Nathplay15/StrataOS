import { useRef, useState, type ReactNode } from "react";
import { MoreHorizontal } from "lucide-react";
import { IconButton, MenuItem, Popover } from "../../components/ui";
import { tr } from "../../lib/i18n";

export interface ItemAction {
  label: string;
  icon?: ReactNode;
  onClick: () => void;
  danger?: boolean;
  disabled?: boolean;
  /** Why it is disabled (tooltip). */
  title?: string;
  hidden?: boolean;
}

/** The "…" button of a volume or drive block, with its actions in a menu. */
export function ItemMenu({ label, actions }: { label: string; actions: ItemAction[] }) {
  const btn = useRef<HTMLSpanElement>(null);
  const [open, setOpen] = useState(false);
  const shown = actions.filter((a) => !a.hidden);
  if (!shown.length) return null;
  return (
    <>
      <span ref={btn} className="inline-flex">
        <IconButton title={tr("Actions for {0}", label)} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)} data-item-menu>
          <MoreHorizontal size={17} />
        </IconButton>
      </span>
      {open && (
        <Popover anchor={btn} onClose={() => setOpen(false)} className="min-w-52 p-1" label={tr("Actions for {0}", label)}>
          {shown.map((a) => (
            <MenuItem key={a.label} icon={a.icon} danger={a.danger} disabled={a.disabled} title={a.title} onClick={() => { setOpen(false); a.onClick(); }}>
              {a.label}
            </MenuItem>
          ))}
        </Popover>
      )}
    </>
  );
}
