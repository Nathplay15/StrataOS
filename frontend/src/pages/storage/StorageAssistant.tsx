import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { HardDrive, Loader2, Settings2, Sparkles } from "lucide-react";
import { api } from "../../lib/api";
import { bytes, cx } from "../../lib/format";
import type { Disk, Job, Volume } from "../../lib/types";
import { Button, Checkbox, ErrorBox, Field, Input, Modal, Notice, useUI } from "../../components/ui";
import { tr } from "../../lib/i18n";

// The guided storage of the setup wizard (Protection / Capacity, usable
// size shown), also offered outside the wizard: Overview without storage,
// Storage Manager → Volumes. The expert dialog stays as "Advanced options".

export type Layout = "protect" | "capacity" | "later";
export type StoragePlan = { kind: "btrfs-single" | "btrfs-raid1" | "raid5"; label: string; size: number; safe: boolean };

/** What StrataOS recommends for the free disks (like Synology SHR: redundancy first). */
export function plan(disks: Disk[], layout: Layout): StoragePlan | null {
  const n = disks.length;
  const smallest = Math.min(...disks.map((d) => d.size));
  if (layout === "later" || n === 0) return null;
  if (layout === "capacity" || n === 1) {
    return { kind: "btrfs-single", label: n === 1 ? tr("Btrfs volume on one disk (no redundancy)") : tr("Btrfs volume on {0} disks, no redundancy", n), size: disks.reduce((s, d) => s + d.size, 0), safe: false };
  }
  if (n === 2) return { kind: "btrfs-raid1", label: tr("Btrfs RAID 1 mirror: every file is on both disks"), size: smallest, safe: true };
  return { kind: "raid5", label: tr("RAID 5 on {0} disks + Btrfs: one disk can fail", n), size: (n - 1) * smallest, safe: true };
}

/** The disks the assistant may erase: free, not the system's, not removable;
 *  in the order people read them (model, serial), not the kernel's sdX. */
export const freeDisks = (d: Disk[]) => d.filter((x) => x.usage === "free" && !x.system && !x.removable).sort((a, b) => `${a.model || a.name} ${a.serial ?? ""} ${a.name}`.localeCompare(`${b.model || b.name} ${b.serial ?? ""} ${b.name}`, undefined, { numeric: true }));

/** Volume names the server accepts (storage.ValidName). */
export const validVolumeName = (n: string) => /^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$/.test(n);

/** Waits for a background job started by the API and fails on its error. */
export async function waitJob(j: Job, onLog?: (l: string) => void): Promise<void> {
  for (;;) {
    const s = await api.get<Job & { log?: string }>(`/api/jobs/${j.id}`);
    if (s.log && onLog) onLog(s.log.trim().split("\n").pop() ?? "");
    if (s.status === "success") return;
    if (s.status !== "running") throw new Error(s.error || tr("failed"));
    await new Promise((r) => setTimeout(r, 1500));
  }
}

/** Creates the planned storage on devs; returns the volume's mount point. */
export async function createPlanned(p: StoragePlan, devs: string[], name: string, setProgress: (s: string) => void): Promise<string> {
  let target = devs;
  if (p.kind === "raid5") {
    setProgress(tr("Creating RAID 5 array…"));
    await waitJob(await api.post<Job>("/api/storage/raid", { name, level: "5", devices: devs }), setProgress);
    target = [`/dev/md/${name}`];
  }
  setProgress(tr("Creating volume…"));
  const profile = p.kind === "btrfs-raid1" ? "raid1" : "single";
  await waitJob(await api.post<Job>("/api/storage/volumes", { name, fsType: "btrfs", devices: target, dataProfile: profile, compression: true }), setProgress);
  return `/srv/strata/${name}`;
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
        </Notice>
      )}
      {layout === "protect" && selected.length === 1 && <Notice tone="warn">{tr("With a single disk, there is no protection against failure: remember to back up.")}</Notice>}
    </div>
  );
}

/** The next free volume name: volume1, volume2… */
function nextName(vols: Volume[]) {
  for (let i = 1; ; i++) if (!vols.some((v) => v.name === `volume${i}`)) return `volume${i}`;
}

/** "Create storage": the wizard's storage step in a dialog. */
export function StorageAssistant({ onClose, onAdvanced }: { onClose: () => void; onAdvanced?: () => void }) {
  const qc = useQueryClient();
  const { confirm, toast } = useUI();
  const disksQ = useQuery({ queryKey: ["disks"], queryFn: () => api.get<Disk[]>("/api/storage/disks") });
  const vols = useQuery({ queryKey: ["volumes"], queryFn: () => api.get<Volume[]>("/api/storage/volumes") });
  const disks = freeDisks(disksQ.data ?? []);
  const [chosen, setChosen] = useState<string[] | null>(null);
  const [layout, setLayout] = useState<Layout>("protect");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState("");
  const [err, setErr] = useState<unknown>(null);
  // Every free disk is ticked at first, as in the wizard.
  useEffect(() => { if (chosen === null && disksQ.data) setChosen(freeDisks(disksQ.data).map((d) => d.path)); }, [chosen, disksQ.data]);
  useEffect(() => { if (!name && vols.data) setName(nextName(vols.data)); }, [name, vols.data]);
  const sel = disks.filter((d) => (chosen ?? []).includes(d.path));
  const p = plan(sel, layout);
  const nameOK = validVolumeName(name) && !(vols.data ?? []).some((v) => v.name === name);

  const create = async () => {
    if (!p) return;
    // The name is checked before the disks are erased, not after.
    if (!nameOK) return;
    const ok = await confirm({
      title: tr("Erase and create volume"),
      text: <div className="space-y-2"><p>{tr("These disks will be completely erased:")}</p><ul className="text-[13px]">{sel.map((d) => <li key={d.path}>· <b>{d.model || d.name}</b> {d.serial && `(${tr("S/N")} ${d.serial})`} — {bytes(d.size)}</li>)}</ul><p>{p.label} · {tr("≈ {0} usable", bytes(p.size))}</p></div>,
      danger: true, confirm: tr("Erase and create volume"),
    });
    if (!ok) return;
    setBusy(true);
    setErr(null);
    try {
      await createPlanned(p, sel.map((d) => d.path), name, setProgress);
      toast(tr("Volume {0} created", name));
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

  return (
    <Modal open onClose={() => !busy && onClose()} title={tr("Create storage")} wide footer={<>
      {onAdvanced && <Button className="mr-auto" variant="ghost" icon={<Settings2 size={15} />} disabled={busy} onClick={onAdvanced}>{tr("Advanced options")}</Button>}
      <Button disabled={busy} onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" icon={<Sparkles size={15} />} loading={busy} disabled={!p || !nameOK} onClick={create}>{tr("Erase and create volume")}</Button>
    </>}>
      <div className="space-y-4">
        <p className="text-muted text-[13px]">{tr("Choose the disks: StrataOS recommends how to use them. The selected disks will be completely erased; the system disk is never offered.")}</p>
        {!disksQ.data ? <div className="text-muted flex items-center gap-2 text-[13px]"><Loader2 size={15} className="animate-spin" />{tr("Detecting disks…")}</div> : disks.length === 0 ? (
          <Notice>{tr("No free disk: connect a disk, or wipe one on the Disks page. Disks already in a volume are not offered.")}</Notice>
        ) : (
          <>
            <StorageChoice disks={disks} chosen={chosen ?? []} setChosen={setChosen} layout={layout} setLayout={setLayout} />
            <Field label={tr("Volume name")} hint={nameOK ? tr("Mounted at /srv/strata/{0}", name) : tr("Letters, digits, - and _ (32 at most), not already used")}>
              <Input value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
          </>
        )}
        {progress && <div className="text-muted flex items-center gap-2 text-[13px]"><Loader2 size={15} className="animate-spin" />{progress}</div>}
        <ErrorBox error={err} />
      </div>
    </Modal>
  );
}
