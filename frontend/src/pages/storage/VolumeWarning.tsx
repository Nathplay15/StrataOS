import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "../../lib/api";
import { bytes } from "../../lib/format";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import type { Settings, Volume } from "../../lib/types";
import { Button, ErrorBox, Field, Input, Modal, Switch } from "../../components/ui";

/** "…" › Low-space warning: from which fill level this volume is alerted. */
export function VolumeWarning({ v, onClose }: { v: Volume; onClose: () => void }) {
  const settings = useQuery({ queryKey: ["settings"], queryFn: () => api.get<Settings>("/api/settings") });
  const nas = settings.data?.volumeFullPct || 90;
  const [own, setOwn] = useState(!!v.fullPct);
  const [pct, setPct] = useState(String(v.fullPct || ""));
  const value = own ? Number(pct || nas) : nas;
  const valid = Number.isInteger(value) && value >= 50 && value <= 99;
  const save = useAction(() => api.put(`/api/storage/volumes/${v.id}/settings`, { fullPct: own ? value : 0 }), { success: tr("Warning saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Low-space warning of {0}", v.name)} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" data-save-warning disabled={!valid || !settings.data} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <ErrorBox error={settings.error || save.error} />
        <p className="text-[13px] text-muted">{tr("The NAS tells you when this volume is nearly full, so that you can make room before copies and backups fail.")}</p>
        <Switch checked={own} onChange={setOwn} label={tr("A level of its own for this volume")} hint={tr("Off: the level of the whole NAS is used ({0} %). It is changed in Control Panel → Notifications.", nas)} />
        {own && (
          <Field label={tr("Warn when this much is used (%)")} hint={tr("From 50 to 99.")}>
            <Input type="number" inputMode="numeric" min={50} max={99} value={pct} placeholder={String(nas)} onChange={(e) => setPct(e.target.value)} />
          </Field>
        )}
        {valid && v.mounted && v.usage.total > 0 && <p className="text-[13px]">{tr("You will be told when less than about {0} is left.", bytes(v.usage.total * (1 - value / 100)))}</p>}
      </div>
    </Modal>
  );
}
