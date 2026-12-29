import type { ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { tr } from "../lib/i18n";
import { Switch } from "./ui";

// A settings row of the Control Panel (Hardware & power › General): an icon,
// a title, the current value under it, and on the right a "Settings" link
// (which opens a dialog or another tab) or a switch for an on/off setting.
// Rows stack in a RowList; on a phone the action wraps under the text.

export function RowList({ children, label }: { children: ReactNode; label?: string }) {
  return <div role="list" aria-label={label} className="space-y-2.5">{children}</div>;
}

export function RowCard({ id, icon, title, value, onSettings, settingsLabel, toggle, extra }: {
  id: string;
  icon: ReactNode;
  title: string;
  /** The current value, in a few words. */
  value: ReactNode;
  /** Opens the settings of the row (a dialog, a tab). */
  onSettings?: () => void;
  settingsLabel?: string;
  /** An on/off setting: a switch instead of the link. */
  toggle?: { checked: boolean; onChange: (v: boolean) => void; disabled?: boolean };
  /** A badge or a short note before the action. */
  extra?: ReactNode;
}) {
  return (
    <div role="listitem" data-row-card={id} className="card flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
      <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent">{icon}</div>
      <div className="min-w-0 flex-1">
        <div className="text-[13.5px] font-medium">{title}</div>
        <div className="truncate text-[12.5px] text-muted">{value}</div>
      </div>
      {extra}
      {toggle ? (
        <Switch checked={toggle.checked} disabled={toggle.disabled} onChange={toggle.onChange} aria-label={title} />
      ) : onSettings && (
        <button type="button" onClick={onSettings} aria-label={`${settingsLabel ?? tr("Settings")}: ${title}`}
          className="flex items-center gap-0.5 rounded-lg px-2 py-1 text-[13px] font-medium text-accent hover:bg-accent-soft">
          {settingsLabel ?? tr("Settings")}<ChevronRight size={15} />
        </button>
      )}
    </div>
  );
}
