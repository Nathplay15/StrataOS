import { useState } from "react";
import { Check, SlidersHorizontal } from "lucide-react";
import type { Me } from "../lib/types";
import { cx } from "../lib/format";
import { tr } from "../lib/i18n";
import { api, errorDetail } from "../lib/api";
import { useQueryClient } from "@tanstack/react-query";
import { useStartList, type StartList } from "./GettingStarted";
import { useSetUILevel, useUILevel } from "../lib/uilevel";
import { Button, Card, Switch, useUI } from "./ui";

// The switch between simple mode and every feature (administrators), and
// the banner of an advanced page opened from a link in simple mode.

function useToggle() {
  const set = useSetUILevel();
  const { toast } = useUI();
  const [busy, setBusy] = useState(false);
  const toggle = async (advanced: boolean) => {
    setBusy(true);
    try {
      await set(advanced);
      toast(advanced ? tr("Advanced features shown") : tr("Simple mode: advanced features hidden"));
    } catch (e) {
      toast((e as Error).message, "error", errorDetail(e));
    } finally {
      setBusy(false);
    }
  };
  return { toggle, busy };
}

/** Above an advanced page opened in simple mode (a link, a bookmark). */
export function AdvancedBanner({ me }: { me: Me }) {
  const { toggle, busy } = useToggle();
  if (me.role !== "admin") return null;
  return (
    <div className="mb-4 flex flex-wrap items-center gap-3 rounded-xl border border-line bg-panel-2 px-4 py-3 text-[13px]">
      <SlidersHorizontal size={16} className="shrink-0 text-accent" />
      <span className="min-w-0 flex-1">{tr("This page is an advanced feature: simple mode keeps it out of the menus.")}</span>
      <Button size="sm" loading={busy} onClick={() => toggle(true)}>{tr("Show advanced features")}</Button>
    </div>
  );
}

/** Account menu entry (administrators). */
export function AdvancedSwitchItem({ me, className, onDone }: { me: Me; className: string; onDone?: () => void }) {
  const ui = useUILevel(me);
  const { toggle, busy } = useToggle();
  if (me.role !== "admin") return null;
  const on = ui.level === "advanced";
  return (
    <button role="menuitemcheckbox" aria-checked={on} disabled={busy} className={className} onClick={async () => { await toggle(!on); onDone?.(); }}>
      <span className={cx("flex h-[15px] w-[15px] shrink-0 items-center justify-center rounded border", on ? "border-accent bg-accent text-white" : "border-line")} aria-hidden>{on && <Check size={11} strokeWidth={3} />}</span>
      {" "}{tr("Show advanced features")}
    </button>
  );
}

/** Settings → General (administrators). */
export function AdvancedFeaturesCard({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const { toggle, busy } = useToggle();
  const start = useStartList(true);
  const qc = useQueryClient();
  const { toast } = useUI();
  const showStart = () => api.put<StartList>("/api/ui/start", { hidden: false }).then((l) => { qc.setQueryData(["ui-start"], l); toast(tr("The getting-started list is back on the Overview")); }, (e: Error) => toast(e.message, "error", errorDetail(e)));
  return (
    <Card id="settings-advanced-features" title={<span className="flex items-center gap-2"><SlidersHorizontal size={16} /> {" "}{tr("Interface")}</span>}>
      <Switch checked={ui.level === "advanced"} disabled={busy} onChange={(v) => toggle(v)} label={tr("Show advanced features")}
        hint={tr("Off, the menus keep to the essentials: files, photos, films, backups, shared folders and users. Docker, virtual machines, RAID, ZFS and the other expert tools stay hidden until you use them. Applies to everyone on this NAS.")} />
      {start.data && !start.data.show && !start.data.done && (
        <div className="mt-4 flex flex-wrap items-center gap-3 border-t border-line pt-4 text-[13px]">
          <span className="min-w-0 flex-1 text-muted">{tr("The getting-started list (storage, shared folder, users, backup, alerts, phone app, USB disk, access from outside) is hidden.")}</span>
          <Button size="sm" onClick={showStart}>{tr("Show it again")}</Button>
        </div>
      )}
    </Card>
  );
}
