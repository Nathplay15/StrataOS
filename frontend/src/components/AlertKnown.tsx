import { BellOff, BellRing } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { tr } from "../lib/i18n";
import { cx } from "../lib/format";
import type { Overview } from "../lib/types";

// "I know, stop reminding me" on a current problem (0.17.1): no more
// notification for it until it gets worse; it stays listed, marked known.

type Alert = Overview["alerts"][number];

export function KnownBadge({ alert }: { alert: Alert }) {
  if (!alert.known) return null;
  return <span className="shrink-0 rounded-md bg-panel-2 px-1.5 py-0.5 text-[11px] font-medium text-muted" title={tr("You asked not to be reminded: you will be notified again only if it gets worse.")}>{tr("Known")}</span>;
}

export function AlertKnownButton({ alert, className }: { alert: Alert; className?: string }) {
  const set = useAction((known: boolean) => api.post("/api/alerts/known", { id: alert.id, known }), {
    success: (r) => (r ? (alert.known ? tr("Reminders back on for this problem") : tr("No more reminders for this problem, unless it gets worse")) : ""),
  });
  if (!alert.id) return null;
  return alert.known ? (
    <button type="button" className={cx("flex shrink-0 items-center gap-1 rounded-lg px-2 py-1 text-[12px] text-muted hover:bg-panel-2 hover:text-fg", className)} disabled={set.isPending} onClick={() => set.mutate(false)}>
      <BellRing size={13} /> {" "}{tr("Remind me again")}
    </button>
  ) : (
    <button type="button" className={cx("flex shrink-0 items-center gap-1 rounded-lg border border-current px-2 py-1 text-[12px] font-medium", className)} disabled={set.isPending}
      title={tr("No more notifications for this problem until it gets worse. It stays listed here.")} onClick={() => set.mutate(true)}>
      <BellOff size={13} /> {" "}{tr("I know, stop reminding me")}
    </button>
  );
}
