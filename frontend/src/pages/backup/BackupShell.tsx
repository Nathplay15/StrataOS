import { Suspense } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import type { Me } from "../../lib/types";
import { cx } from "../../lib/format";
import { PageBoundary, SideNav, Spinner } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { shown, useUILevel } from "../../lib/uilevel";
import { backupSections } from "../../desktop/suites/backup";

// The Backup suite in the classic interface (/backup/…): the same pages as
// the desktop window, with its side menu on a wide screen and a row of
// buttons that scrolls sideways on a phone.

export default function BackupShell({ me }: { me: Me }) {
  const loc = useLocation();
  const nav = useNavigate();
  const ui = useUILevel(me);
  const path = loc.pathname.replace(/\/+$/, "") || "/backup";
  const current = backupSections.find((s) => s.path === path) ?? backupSections[0];
  const listed = backupSections.filter((s) => s.id === current.id || shown(ui, s));
  const go = (id: string) => { const s = backupSections.find((x) => x.id === id); if (s) nav(s.path); };
  const C = current.component;
  return (
    <div className="md:flex md:items-start md:gap-6" data-backup-suite>
      <SideNav label={tr("Backup")} items={listed.map((s) => ({ id: s.id, label: s.label, icon: s.icon }))} value={current.id} onChange={go}
        className="card sticky top-4 hidden w-52 shrink-0 p-2 md:flex" />
      <nav aria-label={tr("Backup")} className="-mx-1 mb-4 flex gap-1.5 overflow-x-auto px-1 pb-1 md:hidden">
        {listed.map((s) => (
          <button key={s.id} type="button" onClick={() => go(s.id)} aria-current={s.id === current.id ? "page" : undefined}
            className={cx("flex shrink-0 items-center gap-1.5 rounded-full px-3 py-1.5 text-[12.5px] whitespace-nowrap transition", s.id === current.id ? "bg-accent-soft font-medium text-accent" : "bg-field text-muted hover:text-fg")}>
            {s.icon}{s.label}
          </button>
        ))}
      </nav>
      <div className="min-w-0 flex-1">
        <Suspense fallback={<Spinner />}>
          <PageBoundary key={current.id}><C me={me} /></PageBoundary>
        </Suspense>
      </div>
    </div>
  );
}
