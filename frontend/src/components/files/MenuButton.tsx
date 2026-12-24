import { useRef, useState, type ReactNode } from "react";
import { ChevronDown } from "lucide-react";
import { Button, Popover } from "../ui";
import { cx } from "../../lib/format";

/** A toolbar button opening a menu of MenuItems (Create ▾, Manage ▾, View ▾…).
 *  children gets close() so an item can close the menu after acting. */
export function MenuButton({ label, icon, variant = "secondary", align = "left", compact, disabled, children }: {
  label: string; icon?: ReactNode; variant?: "primary" | "secondary" | "ghost"; align?: "left" | "right"; compact?: boolean; disabled?: boolean;
  children: (close: () => void) => ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const close = () => setOpen(false);
  return (
    <div ref={ref} className="inline-flex">
      <Button size="sm" variant={variant} icon={icon} disabled={disabled} aria-haspopup="menu" aria-expanded={open} title={compact ? label : undefined} aria-label={compact ? label : undefined} onClick={() => setOpen((v) => !v)}>
        <span className={cx(compact && "hidden xl:inline")}>{label}</span>
        <ChevronDown size={13} className="-mr-1 opacity-70" />
      </Button>
      {open && <Popover anchor={ref} onClose={close} align={align} label={label} className="min-w-52 p-1">{children(close)}</Popover>}
    </div>
  );
}

/** A thin line between groups of menu items. */
export const MenuSep = () => <div role="separator" className="my-1 h-px bg-line" />;
