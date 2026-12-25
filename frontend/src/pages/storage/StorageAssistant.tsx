import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { HardDrive, Loader2, Settings2, Sparkles, Usb } from "lucide-react";
import { api } from "../../lib/api";
import { bytes, cx } from "../../lib/format";
import type { Disk, Job, RaidArray, Volume } from "../../lib/types";
import { Button, Checkbox, Details, ErrorBox, Field, Input, Modal, Notice, useUI } from "../../components/ui";
import { srv, tr } from "../../lib/i18n";
import { DangerDialog } from "../../components/DangerDialog";

// The guided storage of the setup wizard (Protection / Capacity, usable
// size shown), also offered outside the wizard: Overview without storage,
// Storage Manager → Volumes. The expert dialog stays as "Advanced options".

export type Layout = "protect" | "capacity" | "later";
export type StoragePlan = { kind: "btrfs-single" | "btrfs-raid1" | "raid5"; label: string; detail: string; size: number; safe: boolean };

/** What StrataOS recommends for the free disks (like Synology SHR: redundancy
 *  first): a plain label, the technical layout as detail. */
export function plan(disks: Disk[], layout: Layout): StoragePlan | null {
  const n = disks.length;
  const smallest = Math.min(...disks.map((d) => d.size));
  if (layout === "later" || n === 0) return null;
  if (layout === "capacity" || n === 1) {
    return { kind: "btrfs-single", label: n === 1 ? tr("One disk: no protection if it fails") : tr("All the space of the {0} disks: no protection if one fails", n), detail: n === 1 ? tr("Btrfs volume on one disk (no redundancy)") : tr("Btrfs volume on {0} disks, no redundancy", n), size: disks.reduce((s, d) => s + d.size, 0), safe: false };
  }
  if (n === 2) return { kind: "btrfs-raid1", label: tr("Protected: every file is on both disks, one can fail without loss"), detail: tr("Btrfs RAID 1 mirror: every file is on both disks"), size: smallest, safe: true };
  return { kind: "raid5", label: tr("Protected: one disk can fail without losing anything"), detail: tr("RAID 5 on {0} disks + Btrfs: one disk can fail", n), size: (n - 1) * smallest, safe: true };
}

/** The disks the assistant may erase: free, not the system's, not removable,
 *  not on USB (a USB disk is kept for backups); in the order people read
 *  them (model, serial), not the kernel's sdX. */
export const freeDisks = (d: Disk[]) => d.filter((x) => x.usage === "free" && !x.system && !x.removable && x.transport !== "usb").sort((a, b) => `${a.model || a.name} ${a.serial ?? ""} ${a.name}`.localeCompare(`${b.model || b.name} ${b.serial ?? ""} ${b.name}`, undefined, { numeric: true }));

/** USB disks: shown apart, never used for storage (backups go to them). */
export const usbDisks = (d: Disk[]) => d.filter((x) => (x.transport === "usb" || x.removable) && !x.system);

/** An array the assistant created whose volume was never made (the
 *  creation was interrupted before 0.19, or the NAS restarted meanwhile):
 *  named volumeN and used by no volume. */
export function unfinishedArrays(raids: RaidArray[], vols: Volume[]): RaidArray[] {
  return raids.filter((r) => /^volume\d+$/.test(r.label || r.name) && !vols.some((v) => v.devices.some((d) => d === r.device || d.endsWith("/" + r.label) || d.endsWith("/" + r.name))));
}

/** Volume names the server accepts (storage.ValidName). */
export const validVolumeName = (n: string) => /^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$/.test(n);

/** Waits for a background job started by the API and fails on its error. */
export async function waitJob(j: Job, onLog?: (l: string) => void): Promise<void> {
  for (;;) {
    const s = await api.get<Job & { log?: string }>(`/api/jobs/${j.id}`);
    if (s.log && onLog) onLog(srv(s.log.trim().split("\n").pop() ?? ""));
    if (s.status === "success") return;
    if (s.status !== "running") throw new Error(s.error || tr("failed"));
    await new Promise((r) => setTimeout(r, 1500));
  }
}

/** Starts the planned storage on devs as one job of the server (array then
 *  volume: a closed tab no longer stops it halfway). setup: the wizard's
 *  storage, whose state follows the job. */
export const startPlanned = (p: StoragePlan, devs: string[], name: string, setup = false) => api.post<Job>("/api/storage/plan", { kind: p.kind, name, devices: devs, setup });

/** Creates the planned storage on devs; returns the volume's mount point. */
export async function createPlanned(p: StoragePlan, devs: string[], name: string, setProgress: (s: string) => void, setup = false): Promise<string> {
  setProgress(p.kind === "raid5" ? tr("Creating RAID 5 array…") : tr("Creating volume…"));
  await waitJob(await startPlanned(p, devs, name, setup), setProgress);
  return `/srv/strata/${name}`;
}

/** Finishes an interrupted creation: the volume on the array. */
export async function finishArray(a: RaidArray, setProgress: (s: string) => void): Promise<string> {
  const name = a.label || a.name;
  setProgress(tr("Creating volume…"));
  await waitJob(await api.post<Job>("/api/storage/volumes", { name, fsType: "btrfs", devices: [`/dev/md/${name}`], dataProfile: "single", compression: true }), setProgress);
  return `/srv/strata/${name}`;
}

/** The USB disks, apart: kept for backups. */
export function UsbDisks({ disks }: { disks: Disk[] }) {
  if (!disks.length) return null;
  return (
    <div className="space-y-1.5">
      {disks.map((d) => (
        <div key={d.path} className="flex items-center gap-3 rounded-xl border border-dashed border-line px-3 py-2.5 opacity-70">
          <Usb size={16} className="text-muted" />
          <span className="flex-1 text-[13px]"><b>{tr("USB disk — for backups")}</b> <span className="text-muted">{tr("{0}: kept for backups, not used for storage", d.model || d.vendor || d.name)}</span></span>
          <span className="text-[13px]">{bytes(d.size)}</span>
        </div>
      ))}
    </div>
  );
}

/** The disks to use and the choice between protection and capacity, with the usable size. */
export function StorageChoice({ disks, chosen, setChosen, layout, setLayout, allowLater }: { disks: Disk[]; chosen: string[]; setChosen: (c: string[]) => void; layout: Layout; setLayout: (l: Layout) => void; allowLater?: boolean }) {
  const selected = disks.filter((d) => chosen.includes(d.path));
  const p = plan(selected, layout);
  const cards: [Layout, string, string][] = [["protect", tr("Protection"), tr("Survives a single disk failure")], ["capacity", tr("Capacity"), tr("All the space, no redundancy")]];
  if (allowLater) cards.push(["later", tr("Later"), tr("I'll configure it myself")]);
  return (
    <div className="space-y-4">
      <div className="space-y-1.5">
        {disks.map((d) => (
          <label key={d.path} className="flex cursor-pointer items-center gap-3 rounded-xl border border-line px-3 py-2.5">
            <Checkbox checked={chosen.includes(d.path)} onChange={(v) => setChosen(v ? [...chosen, d.path] : chosen.filter((x) => x !== d.path))} />
            <HardDrive size={16} className="text-muted" />
            <span className="flex-1 text-[13px]"><b>{d.model || d.name}</b> <span className="text-muted">{d.rotational ? tr("hard disk") : "SSD"} · {d.serial ? `${tr("S/N")} ${d.serial}` : d.path}</span></span>
            <span className="text-[13px]">{bytes(d.size)}</span>
          </label>
        ))}
      </div>
      <div className={cx("grid gap-2", allowLater ? "sm:grid-cols-3" : "sm:grid-cols-2")}>
        {cards.map(([id, l, s]) => (
          <button key={id} type="button" disabled={id === "protect" && selected.length < 2} onClick={() => setLayout(id)} className={cx("rounded-xl border px-3 py-2.5 text-left transition disabled:opacity-40", layout === id ? "border-accent bg-accent-soft" : "border-line bg-panel-2 hover:border-accent/40")}>
            <div className="text-[13px] font-medium">{l}</div><div className="text-muted text-[11.5px]">{s}</div>
          </button>
        ))}
      </div>
      {p && (
        <Notice tone={p.safe ? "info" : "warn"}>
          <div className="flex items-center justify-between gap-3"><span>{p.label}</span><b className="whitespace-nowrap">{tr("≈ {0} usable", bytes(p.size))}</b></div>
          <Details className="mt-1">{p.detail}</Details>
        </Notice>
      )}
      {layout === "protect" && selected.length === 1 && <Notice tone="warn">{tr("With a single disk, there is no protection against failure: remember to back up.")}</Notice>}
    </div>
  );
}

/** An interrupted creation, with the button that finishes it. */
export function Unfinished({ a, busy, onFinish }: { a: RaidArray; busy: boolean; onFinish: () => void }) {
  return (
    <Notice tone="warn">
      <div className="flex flex-wrap items-center gap-3">
        <span className="min-w-0 flex-1">{tr("The creation of the storage was interrupted: its disks are ready, the volume is missing ({0}).", bytes(a.size))}</span>
        <Button variant="primary" size="sm" loading={busy} onClick={onFinish}>{tr("Finish")}</Button>
      </div>
    </Notice>
  );
}

/** The next free volume name: volume1, volume2… */
function nextName(vols: Volume[]) {
  for (let i = 1; ; i++) if (!vols.some((v) => v.name === `volume${i}`)) return `volume${i}`;
}

/** "Create storage" in a dialog, in three steps: the drives and their
 *  protection, the name, a summary; then the erase warning. */
export function StorageAssistant({ onClose, onAdvanced }: { onClose: () => void; onAdvanced?: () => void }) {
  const qc = useQueryClient();
  const { toast } = useUI();
  const disksQ = useQuery({ queryKey: ["disks"], queryFn: () => api.get<Disk[]>("/api/storage/disks") });
  const vols = useQuery({ queryKey: ["volumes"], queryFn: () => api.get<Volume[]>("/api/storage/volumes") });
  const raids = useQuery({ queryKey: ["raid"], queryFn: () => api.get<RaidArray[]>("/api/storage/raid") });
  const disks = freeDisks(disksQ.data ?? []);
  const usb = usbDisks(disksQ.data ?? []);
  const unfinished = unfinishedArrays(raids.data ?? [], vols.data ?? []);
  const [chosen, setChosen] = useState<string[] | null>(null);
  const [layout, setLayout] = useState<Layout>("protect");
  const [name, setName] = useState("");
  const [step, setStep] = useState(0);
  const [warn, setWarn] = useState(false);
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState("");
  const [err, setErr] = useState<unknown>(null);
  // Every free disk is ticked at first, as in the wizard.
  useEffect(() => { if (chosen === null && disksQ.data) setChosen(freeDisks(disksQ.data).map((d) => d.path)); }, [chosen, disksQ.data]);
  useEffect(() => { if (!name && vols.data) setName(nextName(vols.data)); }, [name, vols.data]);
  const sel = disks.filter((d) => (chosen ?? []).includes(d.path));
  const p = plan(sel, layout);
  const nameOK = validVolumeName(name) && !(vols.data ?? []).some((v) => v.name === name);
  const steps = [tr("Drives and protection"), tr("Name"), tr("Summary")];

  // The name is checked before the disks are erased, not after.
  const create = async () => {
    if (!p || !nameOK) return;
    setErr(null);
    try {
      await createPlanned(p, sel.map((d) => d.path), name, setProgress);
      toast(tr("Volume {0} created", name));
      qc.invalidateQueries();
      onClose();
    } catch (e) {
      setErr(e);
      qc.invalidateQueries();
      throw e;
    } finally {
      setProgress("");
    }
  };

  const finish = async (a: RaidArray) => {
    setBusy(true);
    setErr(null);
    try {
      await finishArray(a, setProgress);
      toast(tr("Volume {0} created", a.label || a.name));
      qc.invalidateQueries();
      onClose();
    } catch (e) {
      setErr(e);
      qc.invalidateQueries();
    } finally {
      setBusy(false);
      setProgress("");
    }
  };

  const canNext = step === 0 ? !!p : step === 1 ? nameOK : true;
  return (
    <>
      <Modal open={!warn} onClose={() => !busy && onClose()} title={tr("Create storage")} wide footer={<>
        {onAdvanced && step === 0 && <Button className="mr-auto" variant="ghost" icon={<Settings2 size={15} />} disabled={busy} onClick={onAdvanced}>{tr("Advanced options")}</Button>}
        {step > 0 ? <Button disabled={busy} onClick={() => setStep(step - 1)}>{tr("Back")}</Button> : <Button disabled={busy} onClick={onClose}>{tr("Cancel")}</Button>}
        {step < 2
          ? <Button variant="primary" disabled={!canNext || busy} onClick={() => setStep(step + 1)}>{tr("Next")}</Button>
          : <Button variant="primary" icon={<Sparkles size={15} />} disabled={!p || !nameOK} onClick={() => setWarn(true)} data-create-storage>{tr("Create")}</Button>}
      </>}>
        <div className="space-y-4">
          <ol className="flex flex-wrap gap-x-4 gap-y-1 text-[12.5px]" aria-label={tr("Steps")}>
            {steps.map((l, i) => (
              <li key={l} aria-current={i === step ? "step" : undefined} className={cx("flex items-center gap-1.5", i === step ? "font-semibold text-accent" : i < step ? "text-fg" : "text-muted")}>
                <span className={cx("flex h-5 w-5 items-center justify-center rounded-full text-[11px]", i <= step ? "bg-accent-fill text-white" : "bg-field")}>{i + 1}</span>{l}
              </li>
            ))}
          </ol>
          {step === 0 && <>
            <p className="text-muted text-[13px]">{tr("Choose the disks: StrataOS recommends how to use them. The selected disks will be completely erased; the system disk is never offered.")}</p>
            {unfinished.map((a) => <Unfinished key={a.name} a={a} busy={busy} onFinish={() => finish(a)} />)}
            {!disksQ.data ? <div className="text-muted flex items-center gap-2 text-[13px]"><Loader2 size={15} className="animate-spin" />{tr("Detecting disks…")}</div> : disks.length === 0 ? (
              !unfinished.length && <Notice>{tr("No free disk: connect a disk, or wipe one on the Disks page. Disks already in a volume are not offered.")}</Notice>
            ) : <StorageChoice disks={disks} chosen={chosen ?? []} setChosen={setChosen} layout={layout} setLayout={setLayout} />}
            <UsbDisks disks={usb} />
          </>}
          {step === 1 && (
            <Field label={tr("Volume name")} hint={nameOK ? tr("Mounted at /srv/strata/{0}", name) : tr("Letters, digits, - and _ (32 at most), not already used")}>
              <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
          )}
          {step === 2 && p && (
            <dl className="grid gap-x-4 gap-y-2 text-[13px] sm:grid-cols-[10rem_1fr]">
              <dt className="text-muted">{tr("Volume name")}</dt><dd className="font-medium">{name}</dd>
              <dt className="text-muted">{tr("Protection")}</dt><dd>{p.label}</dd>
              <dt className="text-muted">{tr("Usable space")}</dt><dd>{tr("≈ {0} usable", bytes(p.size))}</dd>
              <dt className="text-muted">{tr("Disks to erase")}</dt>
              <dd><ul>{sel.map((d) => <li key={d.path}><b>{d.model || d.name}</b> {d.serial && `(${tr("S/N")} ${d.serial})`} — {bytes(d.size)}</li>)}</ul></dd>
              <dt className="text-muted">{tr("File system")}</dt><dd>Btrfs</dd>
            </dl>
          )}
          {progress && <div className="text-muted flex items-center gap-2 text-[13px]"><Loader2 size={15} className="animate-spin" />{progress}</div>}
          <ErrorBox error={err} />
        </div>
      </Modal>
      <DangerDialog open={warn} onClose={() => setWarn(false)} password={false}
        title={tr("Erase the disks and create {0}?", name)}
        consequence={<div className="space-y-2">
          <p>{tr("Everything on these disks will be lost:")}</p>
          <ul className="text-[13px]">{sel.map((d) => <li key={d.path}>· <b>{d.model || d.name}</b> {d.serial && `(${tr("S/N")} ${d.serial})`} — {bytes(d.size)}</li>)}</ul>
          {progress && <div className="text-muted flex items-center gap-2"><Loader2 size={15} className="animate-spin" />{progress}</div>}
        </div>}
        action={tr("Erase and create volume")} accept={tr("I understand that the data will be lost")}
        onConfirm={create} />
    </>
  );
}
