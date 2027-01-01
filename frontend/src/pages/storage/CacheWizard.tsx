import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, X } from "lucide-react";
import { api } from "../../lib/api";
import { deviceLabels, useDisks } from "../../lib/diskLabels";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import type { VG, Volume } from "../../lib/types";
import { DiskPicker } from "../../components/DiskPicker";
import { CacheWear, useSsdWear } from "../../components/DiskHealth";
import { SetupSteps } from "../../components/SetupGuide";
import { Badge, Button, Checkbox, ErrorBox, Modal, Notice, Spinner, useUI } from "../../components/ui";
import { volumeLV } from "./volumeLV";

/** When a cache is worth it, in plain words. */
function WhenItHelps() {
  const line = (ok: boolean, text: string) => <li className="flex gap-2">{ok ? <Check size={15} className="mt-0.5 shrink-0 text-ok" /> : <X size={15} className="mt-0.5 shrink-0 text-muted" />}<span>{text}</span></li>;
  return (
    <div className="space-y-3 text-[13px]">
      <p>{tr("An SSD cache keeps a copy of what you read most often on a fast SSD, in front of the hard disks.")}</p>
      <ul className="space-y-1.5">
        {line(true, tr("It helps with many small files opened again and again: apps, databases, virtual machines, photo thumbnails."))}
        {line(false, tr("It changes little for films, music and large copies: hard disks and the network already keep up."))}
        {line(false, tr("It adds no space and is not a backup."))}
      </ul>
    </div>
  );
}

/** "…" › SSD cache of a volume: adds one in three steps, or shows and removes the one it has. */
export function CacheWizard({ v, onClose }: { v: Volume; onClose: () => void }) {
  const { confirm } = useUI();
  const disks = useDisks();
  const lvm = useQuery({ queryKey: ["lvm"], queryFn: () => api.get<VG[]>("/api/storage/lvm") });
  const wear = useSsdWear();
  const on = lvm.data ? volumeLV(v, lvm.data) : null;
  const [step, setStep] = useState(0);
  const [dev, setDev] = useState<string[]>([]);
  const [fast, setFast] = useState(false);
  const url = on ? `/api/storage/lvm/${encodeURIComponent(on.vg)}/lv/${encodeURIComponent(on.lv.name)}/cache` : "";
  const add = useAction(() => api.post(url, { device: dev[0], mode: fast ? "writeback" : "writethrough" }), { onDone: onClose });
  const del = useAction(() => api.del(url), { onDone: onClose });
  const names = (d: string[]) => d.flatMap((x) => deviceLabels(x, disks)).join(", ") || d.join(", ");
  const title = tr("SSD cache of {0}", v.name);
  const close = <Button onClick={onClose}>{tr("Close")}</Button>;

  if (!lvm.data) return <Modal open onClose={onClose} title={title} footer={close}><ErrorBox error={lvm.error} />{lvm.isLoading && <Spinner />}</Modal>;

  if (on?.lv.cache) {
    const c = on.lv.cache;
    const reads = c.readHits + c.readMisses;
    const key = `${on.vg}/${on.lv.name}`;
    const w = wear.data?.find((x) => x.caches.some((k) => k.kind === "lvm" && k.name === key));
    const remove = async () => { if (await confirm({ title: tr("Remove the SSD cache?"), text: tr("Pending data is first copied to the disks; the volume remains usable during the operation.") })) del.mutate(); };
    return (
      <Modal open onClose={onClose} title={title} footer={<><Button loading={del.isPending} onClick={() => void remove()}>{tr("Remove cache")}</Button>{close}</>}>
        <div className="space-y-4 text-[13px]" data-cache="on">
          <ErrorBox error={del.error} />
          <p className="flex flex-wrap items-center gap-2"><Badge tone="ok" dot>{tr("Active")}</Badge>{c.device && names([c.device])} · {c.mode === "writeback" ? tr("write-back") : tr("write-through")}</p>
          <p className="text-muted">{tr("{0} % full", c.usedPercent.toFixed(0))}{reads > 0 && <> · {tr("{0} % of reads served by the SSD", Math.round((c.readHits * 100) / reads))}</>}</p>
          {w && <CacheWear w={w} cache={w.caches.find((k) => k.kind === "lvm" && k.name === key)} />}
        </div>
      </Modal>
    );
  }

  if (!on) {
    return (
      <Modal open onClose={onClose} title={title} footer={close}>
        <div className="space-y-4" data-cache="unavailable">
          <WhenItHelps />
          <Notice>{tr("This volume was created without the layer a cache needs, and it cannot be added to a volume that already holds data. To get one, the volume has to be created again:")}</Notice>
          <SetupSteps steps={[
            tr("Back up the files of this volume to another disk or another NAS."),
            tr("Erase the volume, then create it again on one disk or one RAID array: Create storage → advanced options, with “SSD cache” turned on."),
            tr("Restore your files from the backup."),
          ]} />
        </div>
      </Modal>
    );
  }

  const hdd = (disks ?? []).filter((d) => d.rotational).map((d) => d.path);
  const last = step === 2;
  const start = async () => {
    if (await confirm({ title: tr("Add the SSD cache?"), text: tr("Everything on {0} will be erased. The files of the volume {1} are not touched.", names(dev), v.name), danger: true, confirm: tr("Erase and add") })) add.mutate();
  };
  return (
    <Modal open onClose={onClose} title={title} wide footer={<>
      <Button onClick={step ? () => setStep(step - 1) : onClose}>{step ? tr("Back") : tr("Cancel")}</Button>
      <Button variant="primary" data-cache-next disabled={step > 0 && dev.length !== 1} loading={add.isPending} onClick={() => (last ? void start() : setStep(step + 1))}>{last ? tr("Add cache") : tr("Next")}</Button>
    </>}>
      <div className="space-y-4" data-cache={`step${step + 1}`}>
        <p className="text-[12px] font-medium text-muted" aria-live="polite">{tr("Step {0} of {1}", step + 1, 3)} · {[tr("Is it useful for you?"), tr("The SSD"), tr("Safety and summary")][step]}</p>
        <ErrorBox error={add.error} />
        {step === 0 && <WhenItHelps />}
        {step === 1 && <>
          <p className="text-[13px] text-muted">{tr("Choose a free SSD: it is erased, then used only for the cache. The volume stays in use meanwhile.")}</p>
          <DiskPicker value={dev} onChange={(d) => setDev(d.slice(-1))} includeVirtual single exclude={hdd} empty={tr("No free SSD. Plug one in, or erase one you no longer use in Storage → Disks.")} />
        </>}
        {last && <>
          <Checkbox checked={fast} onChange={setFast} label={tr("Speed up writing too")} />
          {fast
            ? <Notice tone="warn">{tr("With write-back, data not yet copied to the disks is lost if the SSD fails. Use a reliable SSD, ideally mirrored.")}</Notice>
            : <p className="text-[13px] text-muted">{tr("Only reading is sped up: every file is written to the disks at once, so nothing is lost if the SSD fails.")}</p>}
          <dl className="grid grid-cols-[minmax(6rem,auto)_1fr] gap-x-4 gap-y-2 rounded-xl border border-line p-4 text-[13px]">
            <dt className="text-muted">{tr("Volume")}</dt><dd>{v.name}</dd>
            <dt className="text-muted">{tr("SSD erased")}</dt><dd className="break-words">{names(dev)}</dd>
            <dt className="text-muted">{tr("Speeds up")}</dt><dd>{fast ? tr("Reading and writing") : tr("Reading")}</dd>
          </dl>
          <p className="text-[12px] text-muted">{tr("You can remove the cache at any time from the same menu, without losing files.")}</p>
        </>}
      </div>
    </Modal>
  );
}
