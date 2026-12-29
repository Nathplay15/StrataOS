// Pieces of the Files right-click menu: the row of quick icon buttons at
// the top, items with their keyboard shortcut on the right, items that
// unfold more choices (▸), and the coloured label dots.
import { useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { cx } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { labelHex, type FileLabel } from "../../lib/filelock";
import { MenuItem } from "../../components/ui";

export type QuickAction = { id: string; label: string; icon: ReactNode; shortcut?: string; disabled?: boolean; danger?: boolean; onClick: () => void };

/** The icon buttons at the top of the menu; the name and shortcut are the tooltip. */
export function MenuIconRow({ actions }: { actions: QuickAction[] }) {
  return (
    <div role="group" aria-label={tr("Quick actions")} data-menu-quick className="mb-1 flex items-center justify-between gap-0.5 border-b border-line px-1 pb-1">
      {actions.map((a) => (
        <button key={a.id} type="button" role="menuitem" aria-label={a.label} aria-keyshortcuts={a.shortcut} title={a.shortcut ? `${a.label} (${a.shortcut})` : a.label}
          disabled={a.disabled} onClick={a.onClick} data-quick={a.id}
          className={cx("flex h-9 w-9 items-center justify-center rounded-md transition hover:bg-field disabled:opacity-40 disabled:hover:bg-transparent max-md:h-10 max-md:w-10", a.danger ? "text-danger" : "text-fg")}>
          {a.icon}
        </button>
      ))}
    </div>
  );
}

/** A menu item with its keyboard shortcut written on the right (left out of its accessible name). */
export function KeyItem({ icon, shortcut, children, ...rest }: Parameters<typeof MenuItem>[0] & { shortcut?: string }) {
  return (
    <MenuItem icon={icon} aria-keyshortcuts={shortcut} {...rest}>
      <span className="flex items-center justify-between gap-4">
        <span className="min-w-0 truncate">{children}</span>
        {shortcut && <kbd aria-hidden className="shrink-0 font-sans text-[11.5px] text-muted max-md:hidden">{shortcut}</kbd>}
      </span>
    </MenuItem>
  );
}

/** An item that unfolds its choices just below it (works the same with a mouse, a keyboard or a finger). */
export function SubMenu({ icon, label, children, disabled }: { icon: ReactNode; label: string; children: ReactNode; disabled?: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <div>
      <button type="button" role="menuitem" aria-haspopup="menu" aria-expanded={open} disabled={disabled} className="menu-item"
        onClick={() => setOpen((v) => !v)} onKeyDown={(e) => { if (e.key === "ArrowRight") setOpen(true); if (e.key === "ArrowLeft") setOpen(false); }}>
        {icon}
        <span className="min-w-0 flex-1 truncate">{label}</span>
        <ChevronRight size={14} className={cx("shrink-0 text-muted transition-transform", open && "rotate-90")} />
      </button>
      {open && <div role="menu" aria-label={label} className="ml-4 border-l border-line pl-1">{children}</div>}
    </div>
  );
}

/** Coloured dots of the shared folder's labels: a click puts the label on the items (or takes it off when they all have it). */
export function LabelDots({ labels, state, onToggle, disabled }: { labels: FileLabel[]; state: (id: string) => "all" | "some" | "none"; onToggle: (id: string, on: boolean) => void; disabled?: boolean }) {
  if (!labels.length) return null;
  return (
    <div role="group" aria-label={tr("Labels")} className="flex flex-wrap items-center gap-1.5 px-3 py-1.5">
      {labels.slice(0, 9).map((l) => {
        const st = state(l.id);
        return (
          <button key={l.id} type="button" role="menuitemcheckbox" aria-checked={st === "all" ? true : st === "some" ? "mixed" : false} aria-label={l.name} title={l.name} disabled={disabled}
            onClick={() => onToggle(l.id, st !== "all")}
            className={cx("flex h-6 w-6 items-center justify-center rounded-full transition hover:scale-110 disabled:opacity-40", st !== "none" && "ring-2 ring-offset-1 ring-offset-[var(--panel)]")}
            style={{ ["--tw-ring-color" as string]: labelHex[l.color] }}>
            <span className="block h-3.5 w-3.5 rounded-full" style={{ background: labelHex[l.color], opacity: st === "some" ? 0.6 : 1 }} />
          </button>
        );
      })}
    </div>
  );
}
