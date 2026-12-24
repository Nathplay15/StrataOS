import { useEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { focusFirstItem, menuKeys, useDismiss } from "../lib/a11y";

/** Where a context menu opens: the pointer, or the focused element when opened from the keyboard (Shift+F10, menu key). */
export function menuPoint(e: React.MouseEvent): { x: number; y: number } {
  if (e.clientX || e.clientY) return { x: e.clientX, y: e.clientY };
  const r = (document.activeElement as HTMLElement | null)?.getBoundingClientRect();
  return r ? { x: r.left + 8, y: r.bottom } : { x: 100, y: 100 };
}

/**
 * A right-click menu of the desktop (icons, groups, widgets, launcher), kept
 * on screen, closed by Escape or a click outside. Its items are MenuItem
 * (components/ui) or buttons with a menuitem role.
 */
export function ContextMenu({ x, y, label, onClose, children }: { x: number; y: number; label: string; onClose: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDivElement | null>(null);
  useDismiss(ref, true, onClose);
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener("keydown", h, true);
    return () => window.removeEventListener("keydown", h, true);
  }, [onClose]);
  return createPortal(
    <div
      role="menu"
      aria-label={label}
      className="card card-raised fixed z-[9800] w-60 p-1.5 text-[13px] text-fg"
      style={{ left: x, top: y }}
      ref={(el) => {
        ref.current = el;
        if (!el) return;
        el.style.left = Math.max(8, Math.min(x, window.innerWidth - el.offsetWidth - 8)) + "px";
        el.style.top = Math.max(8, Math.min(y, window.innerHeight - el.offsetHeight - 8)) + "px";
        if (!el.contains(document.activeElement)) focusFirstItem(el);
      }}
      onKeyDown={menuKeys}
      onContextMenu={(e) => e.preventDefault()}
      // Clicks inside stay inside (the desktop behind closes its own menus on mouse down).
      onMouseDown={(e) => e.stopPropagation()}
    >
      {children}
    </div>,
    document.body,
  );
}

export const MenuSeparator = () => <div role="separator" className="my-1 border-t border-line" />;
