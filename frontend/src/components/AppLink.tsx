import { useContext, type ReactNode } from "react";
import { Link, useNavigate } from "react-router-dom";
import { OpenPath } from "../desktop/context";

/** A link to another page: a route in classic mode, a window on the desktop. */
export function AppLink({ to, className, title, children }: { to: string; className?: string; title?: string; children: ReactNode }) {
  const openPath = useContext(OpenPath);
  if (openPath) {
    return (
      <a href={to} className={className} title={title} onClick={(e) => { if (openPath(to)) e.preventDefault(); }}>
        {children}
      </a>
    );
  }
  return <Link to={to} className={className} title={title}>{children}</Link>;
}

/** Opens another page from code: a window on the desktop, a route in classic mode. */
export function useOpenPage() {
  const openPath = useContext(OpenPath);
  const nav = useNavigate();
  return (to: string) => { if (!openPath?.(to)) nav(to); };
}
