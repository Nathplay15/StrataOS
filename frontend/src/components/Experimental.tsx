import { useState } from "react";
import { FlaskConical } from "lucide-react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { Me, UIInfo } from "../lib/types";
import { tr } from "../lib/i18n";
import { api, errorDetail } from "../lib/api";
import { useUILevel } from "../lib/uilevel";
import { Badge, Card, Switch, useUI } from "./ui";

// Experimental features (0.27): what is not finished yet — Android apps on
// the TV, macOS virtual machines, the ChatGPT account sign-in, Btrfs RAID
// 5/6 — is hidden until an administrator turns them on here (GET/PUT
// /api/ui/experimental, api/h_experimental.go). Shown, each carries the
// "Experimental" badge.

/** The badge next to an experimental feature. */
export function ExperimentalBadge() {
  return <Badge tone="warn" title={tr("Not finished yet: it may change or stop working.")}>{tr("Experimental")}</Badge>;
}

/** Their names, for the card ("android"… as GET /api/ui/experimental says). */
const NAMES: Record<string, string> = {
  android: tr("Android apps on the TV"),
  macos: tr("macOS virtual machines"),
  chatgpt: tr("Sign-in with a ChatGPT account for the assistant"),
  raid56: tr("Btrfs RAID 5 and RAID 6 volumes"),
};

/** Settings → Experimental features (administrators). */
export function ExperimentalFeaturesCard({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const qc = useQueryClient();
  const { toast } = useUI();
  const [busy, setBusy] = useState(false);
  const state = useQuery({ queryKey: ["ui-experimental"], queryFn: () => api.get<{ enabled: boolean; inUse: string[] }>("/api/ui/experimental"), enabled: me.role === "admin" });
  if (me.role !== "admin") return null;
  const toggle = async (on: boolean) => {
    setBusy(true);
    try {
      const next = await api.put<UIInfo>("/api/ui/experimental", { enabled: on });
      qc.setQueryData(["ui"], next);
      void qc.invalidateQueries({ queryKey: ["ui-experimental"] });
      toast(on ? tr("Experimental features shown") : tr("Experimental features hidden"));
    } catch (e) {
      toast((e as Error).message, "error", errorDetail(e));
    } finally {
      setBusy(false);
    }
  };
  const inUse = state.data?.inUse ?? [];
  return (
    <Card id="settings-experimental" title={<span className="flex items-center gap-2"><FlaskConical size={16} /> {" "}{tr("Experimental features")}</span>}>
      <Switch checked={!!ui.experimental} disabled={busy} onChange={toggle} label={tr("Show experimental features")}
        hint={tr("Adds features that are not finished yet, marked “Experimental”: Android apps on the TV, macOS virtual machines, sign-in with a ChatGPT account, Btrfs RAID 5 and 6. They may change or stop working. Applies to everyone on this NAS.")} />
      {inUse.length > 0 && (
        <p className="mt-3 text-[12.5px] text-muted">{tr("In use on this NAS: {0}.", inUse.map((id) => NAMES[id] ?? id).join(", "))}</p>
      )}
    </Card>
  );
}
