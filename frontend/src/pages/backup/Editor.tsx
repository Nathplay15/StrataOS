import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Cloud, Copy, HardDrive } from "lucide-react";
import { SetupSteps } from "../../components/SetupGuide";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { BackupTask } from "../../lib/types";
import { cx } from "../../lib/format";
import { Button, Checkbox, ErrorBox, Field, IconButton, Input, Modal, Notice, Select, Switch, useUI } from "../../components/ui";
import { ScheduleEditor, describeCron, fromCron, toCron, type Plan } from "../system/Schedules";
import { tr, trn, srv } from "../../lib/i18n";
import { TLSTrustField, trustOf } from "../../components/TLSTrust";
import { BackupVMPicker } from "../system/BackupVMs";
import { useDatastores } from "../system/Datastores";
import { FolderPicker } from "../../components/FolderPicker";
import { ExcludeChips } from "../../components/ExcludeChips";
import { DEFAULT_EXCLUDES } from "../../lib/excludes";
import { AdvancedOptions } from "../../components/AdvancedOptions";
import { sourceLabel } from "../../lib/shares";
import { editorSteps, hasDestination, reachable, stepReady, type StepId } from "./steps";
import { blank, bulkyFolder, cardOf, kinds, plainDest, shareFolders, SpaceCheck, UsbPicker, type CardKind, type Sources } from "./shared";

// The dialog that creates or edits a backup task: two plain choices first
// (a USB disk, the cloud or another NAS), every kind behind "Other types".
function SSHKey() {
  const { data } = useQuery({ queryKey: ["backup-key"], queryFn: () => api.get<{ publicKey: string }>("/api/backups/ssh-key") });
  const { toast } = useUI();
  return (
    <Notice>
      <div className="space-y-2">
        <div>{tr("Add this public key to")}{" "}<span className="mono">~/.ssh/authorized_keys</span> {" "}{tr("of the remote account (another StrataOS NAS, a Synology, a Linux server…):")}</div>
        <div className="flex items-center gap-2">
          <code className="mono min-w-0 flex-1 truncate rounded-lg bg-panel px-2.5 py-1.5">{data?.publicKey ?? "…"}</code>
          <IconButton title={tr("Copy")} onClick={() => { if (data) { navigator.clipboard?.writeText(data.publicKey); toast(tr("Key copied")); } }}><Copy size={15} /></IconButton>
        </div>
      </div>
    </Notice>
  );
}

/** SSH authentication of a task: the NAS's key (recommended) or a password,
 *  for servers that cannot be given a key. */
function SSHAuth({ b, set }: { b: BackupTask; set: (k: Partial<BackupTask>) => void }) {
  const [usePassword, setUsePassword] = useState(!!b.sshPassword);
  return (
    <div className="space-y-3">
      <Field label={tr("Authentication")}>
        <Select value={usePassword ? "password" : "key"} onChange={(e) => { const p = e.target.value === "password"; setUsePassword(p); if (!p) set({ sshPassword: "" }); }}>
          <option value="key">{tr("Key of this NAS (recommended)")}</option>
          <option value="password">{tr("Password")}</option>
        </Select>
      </Field>
      {usePassword ? (
        <>
          <Field label={tr("SSH password")} hint={tr("Stored on this NAS and never shown again. Use a key when the server accepts one: it cannot be guessed or reused elsewhere.")}>
            <Input type="password" autoComplete="new-password" value={b.sshPassword ?? ""} onChange={(e) => set({ sshPassword: e.target.value })} />
          </Field>
        </>
      ) : <SSHKey />}
    </div>
  );
}

function VaultPair({ b, set }: { b: BackupTask; set: (k: Partial<BackupTask>) => void }) {
  const [host, setHost] = useState("");
  const [code, setCode] = useState("");
  const pair = useAction(() => api.post<{ vaultUrl: string; vaultToken: string; vaultCert: string; appendOnly: boolean }>("/api/backups/vault-pair", { host, code }), {
    success: tr("Paired with the vault"),
    onDone: (r) => set({ ...r, destPath: r.vaultUrl }),
  });
  return (
    <div className="space-y-3">
      {b.vaultUrl && <Notice>{tr("Paired with {0}", b.vaultUrl.replace(/^https:\/\//, "").split("/")[0])}{b.appendOnly ? ` · ${tr("append-only vault: older versions are never deleted")}` : ""}</Notice>}
      <div className="grid gap-3 sm:grid-cols-3">
        <Field label={tr("Vault NAS address")} className="sm:col-span-2"><Input value={host} onChange={(e) => setHost(e.target.value.trim())} placeholder="192.168.1.30" /></Field>
        <Field label={tr("Pairing code")} hint={tr("Shown by the vault")}><Input className="mono uppercase" value={code} onChange={(e) => setCode(e.target.value)} placeholder="ABCDE-12345" /></Field>
      </div>
      <div className="flex justify-end"><Button loading={pair.isPending} disabled={!host || !code} onClick={() => pair.mutate()}>{b.vaultUrl ? tr("Pair again") : tr("Pair")}</Button></div>
      <ErrorBox error={pair.error} />
    </div>
  );
}

const pullProtos = {
  ssh: { label: tr("rsync over SSH"), port: 22, hint: tr("Absolute folders of the other NAS, one per line, e.g. /volume1/photos") },
  rsyncd: { label: tr("rsync daemon (rsync://)"), port: 873, hint: tr("Modules, optionally with a sub-folder, one per line, e.g. photos or photos/2024 (Synology, QNAP and TrueNAS offer an rsync server)") },
  smb: { label: tr("SMB share (Windows, any NAS)"), port: 445, hint: tr("Shares, optionally with a sub-folder, one per line, e.g. Photos or home/alice. Mounted read-only during the copy.") },
};

function RemoteFields({ b, set, userLabel, userOptional }: { b: BackupTask; set: (k: Partial<BackupTask>) => void; userLabel?: string; userOptional?: boolean }) {
  return (
    <div className="grid gap-4 sm:grid-cols-3">
      <Field label={tr("Server")} className="sm:col-span-2"><Input value={b.host ?? ""} onChange={(e) => set({ host: e.target.value.trim() })} placeholder={tr("nas2.local or 192.168.1.20")} /></Field>
      <Field label={tr("Port")}><Input type="number" value={b.port ?? 22} onChange={(e) => set({ port: +e.target.value })} /></Field>
      <Field label={userLabel ?? tr("User")} hint={userOptional ? tr("Empty for anonymous access") : undefined}><Input value={b.user ?? ""} onChange={(e) => set({ user: e.target.value.trim() })} /></Field>
    </div>
  );
}

function VersionsFields({ b, set, always }: { b: BackupTask; set: (k: Partial<BackupTask>) => void; always?: boolean }) {
  return (
    <div className="space-y-3">
      {!always && <Switch checked={!!b.versions} onChange={(v) => set({ versions: v, keepLast: v && !b.keepLast && !b.keepDays ? 14 : b.keepLast })} label={tr("Keep versions (snapshots)")} hint={tr("After each run, a read-only snapshot of the destination is taken when it is on Btrfs or ZFS: earlier states stay recoverable even if files were deleted or encrypted at the source.")} />}
      {(always || b.versions) && (
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("Snapshots kept")} hint={tr("0: no limit by number")}><Input type="number" min={0} value={b.keepLast ?? 0} onChange={(e) => set({ keepLast: Math.max(0, +e.target.value) })} /></Field>
          <Field label={tr("Days kept")} hint={tr("0: no limit by age")}><Input type="number" min={0} value={b.keepDays ?? 0} onChange={(e) => set({ keepDays: Math.max(0, +e.target.value) })} /></Field>
        </div>
      )}
    </div>
  );
}

function LocalFolder({ value, onChange, sources, suffix }: { value: string; onChange: (v: string) => void; sources: Sources; suffix: string }) {
  return <FolderPicker value={value} onChange={onChange} suffix={suffix} label={tr("Destination folder")} quick={sources.folders.filter((f) => f.label.startsWith("Volume") || f.label.startsWith("ZFS"))} />;
}

/** Where a new task starts: the two plain choices, one of them already
 *  picked (the Create menu), or every kind. */
export type EditorStart = "choose" | "usb" | "cloud" | "full";

// The first values of a guided backup: the shared folders, to a USB disk
// (big media left unticked) or to the cloud.
function guidedStart(m: "usb" | "cloud", sources: Sources): Partial<BackupTask> {
  const shares = shareFolders(sources).map((f) => f.path);
  if (m === "usb") return { kind: "rsync", sourceType: "", destType: "local", destPath: "", sources: shareFolders(sources).filter((f) => !bulkyFolder(f.name ?? f.label.replace(/^Share /, ""))).map((f) => f.path), versions: false, keepLast: 7, name: tr("Copy to the USB disk") };
  return { kind: "restic", sourceType: "", destType: "s3", destPath: "", sources: shares, keepLast: 7, keepDaily: 7, keepWeekly: 4, keepMonthly: 12, name: tr("Copy in the cloud") };
}

/** The numbered steps: a click goes to any step already within reach. */
function StepBar({ steps, at, reach, onGo }: { steps: StepId[]; at: number; reach: number; onGo: (i: number) => void }) {
  const label: Record<StepId, string> = { type: tr("Type"), what: tr("What"), where: tr("Where"), when: tr("When"), summary: tr("Summary") };
  return (
    <ol className="flex flex-wrap items-center gap-x-1 gap-y-2" data-backup-steps>
      {steps.map((id, i) => (
        <li key={id} className="flex items-center gap-1">
          {i > 0 && <span className="h-px w-3 bg-line sm:w-6" aria-hidden />}
          <button type="button" disabled={i > reach} aria-current={i === at ? "step" : undefined} onClick={() => onGo(i)} className={cx("flex items-center gap-1.5 rounded-full px-1.5 py-1 text-[12.5px] disabled:opacity-50", i === at ? "font-semibold" : "text-muted enabled:hover:text-fg")}>
            <span className={cx("flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-[11.5px] font-semibold", i === at ? "bg-accent text-white" : "bg-panel-2")} aria-hidden>{i + 1}</span>
            <span className={cx(i !== at && "max-sm:sr-only")}>{label[id]}</span>
          </button>
        </li>
      ))}
    </ol>
  );
}

export function Editor({ initial, preset, start, sources, onClose }: { initial: BackupTask | null; preset?: Partial<BackupTask>; start?: EditorStart; sources: Sources; onClose: () => void }) {
  const editing = !!initial;
  // A new backup starts with two plain choices; editing a task, a preset or
  // "Other types" show every kind.
  const first: EditorStart = initial || preset ? "full" : start ?? "choose";
  const [b, setB] = useState<BackupTask>(initial ?? { ...blank, ...(first === "usb" || first === "cloud" ? guidedStart(first, sources) : {}), ...preset });
  const [mode, setMode] = useState<EditorStart>(first);
  const guided = mode === "usb" || mode === "cloud";
  // A copy to a USB disk that does not fit is not created.
  const [fits, setFits] = useState(true);
  const [scheduled, setScheduled] = useState(!!(initial ?? blank).cron);
  const [plan, setPlan] = useState<Plan>(fromCron((initial ?? blank).cron || "0 2 * * *"));
  const [excludes, setExcludes] = useState<string[]>(initial ? initial.excludes ?? [] : preset?.excludes ?? DEFAULT_EXCLUDES);
  const [remoteSources, setRemoteSources] = useState(initial?.sourceType && initial.kind === "rsync" ? initial.sources.join("\n") : "");
  const set = (k: Partial<BackupTask>) => setB((p) => ({ ...p, ...k }));
  const card = cardOf(b);
  const pull = !!b.sourceType;
  const payload = () => ({
    ...b,
    sources: card === "pull" ? remoteSources.split("\n").map((x) => x.trim()).filter(Boolean) : b.sources,
    cron: scheduled ? toCron(plan) : "",
    excludes: b.kind === "zfs" ? b.excludes : excludes,
  });
  const run = useAction((id: string) => api.post(`/api/backups/${id}/run`));
  const save = useAction(() => (editing ? api.put<BackupTask | null>(`/api/backups/${b.id}`, payload()) : api.post<BackupTask>("/api/backups", payload())), {
    success: editing ? tr("Backup updated") : tr("Backup created"),
    onDone: (r) => { if (!editing && runNow && b.enabled && r?.id) run.mutate(r.id); onClose(); },
  });
  const test = useAction(() => api.post<{ message: string }>("/api/backups/test", { ...payload(), name: b.name || tr("New backup") }), { success: (r) => srv(r.message) });
  const remote = !pull && (b.destType === "ssh" || b.destType === "sftp");
  const stores = useDatastores();
  const destTypes = b.kind === "restic" ? [["datastore", tr("Backup repository (VMs as deduplicated images)")], ["local", tr("Local folder / USB disk")], ["sftp", tr("SFTP server (SSH)")], ["s3", tr("S3 / B2 / MinIO")], ["rest", tr("restic REST server")], ["strataos", tr("Vault of another StrataOS NAS")]] : [["local", b.kind === "zfs" ? tr("Local pool") : tr("Local folder / USB disk")], ["ssh", tr("Remote server (SSH)")]];
  const pickKind = (k: CardKind) => {
    const reset = { sources: [], destPath: "", sourceType: "" as const, versions: false };
    if (k === "pull") set({ ...reset, kind: "rsync", sourceType: "ssh", destType: "local", port: 22, versions: true, keepLast: 14, keepDays: 0 });
    else if (k === "sync") set({ ...reset, kind: "sync", destType: "sftp", port: 22, keepLast: 7, keepDays: 0 });
    else set({ ...reset, kind: k, destType: "local", keepLast: 7 });
    setRemoteSources("");
  };
  const startGuided = (m: "usb" | "cloud") => {
    set(guidedStart(m, sources));
    setMode(m);
    setIndex(1);
  };
  const hasSources = card === "pull" ? !!remoteSources.trim() : b.sources.length + (b.vms?.length ?? 0) + (b.containers?.length ?? 0) + (b.stacks?.length ?? 0) > 0;
  const steps = editorSteps(editing);
  const state = { typed: mode !== "choose", sources: hasSources, dest: hasDestination(b), fits: mode !== "usb" || fits, name: b.name };
  const reach = reachable(steps, state);
  // A menu entry that already chose the type opens on the next step.
  const [index, setIndex] = useState(!editing && (first !== "choose" && first !== "full" || preset) ? 1 : 0);
  const step = steps[index];
  const at = (id: StepId) => step === id && mode !== "choose";
  const [runNow, setRunNow] = useState(true);
  const last = step === "summary";
  const complete = reach === steps.length - 1 && !!b.name.trim();
  const folders = (paths: string[]) => paths.map((p) => { const f = sources.folders.find((x) => x.path === p); return f ? sourceLabel(f) : p; });
  const machines = (b.vms?.length ?? 0) + (b.containers?.length ?? 0) + (b.stacks?.length ?? 0);
  const what = [...(card === "pull" ? remoteSources.split("\n").map((x) => x.trim()).filter(Boolean).map((x) => `${b.host ?? ""}: ${x}`) : folders(b.sources)), ...(machines ? [trn(machines, "{n} virtual machine or app", "{n} virtual machines and apps")] : [])];
  const recap: { label: string; value: string; step: StepId }[] = [
    { label: tr("Type"), value: kinds[card].label, step: "type" },
    { label: tr("What"), value: what.join(", ") || "—", step: "what" },
    { label: tr("Where"), value: plainDest(b, stores.data, sources) || b.destPath || "—", step: "where" },
    { label: tr("When"), value: scheduled ? describeCron(toCron(plan)) : tr("Only on demand"), step: "when" },
    ...(b.kind !== "zfs" && excludes.length ? [{ label: tr("Files left out"), value: excludes.join(", "), step: "when" as const }] : []),
  ];

  return (
    <Modal open onClose={onClose} title={editing ? tr("Edit \"{0}\"", b.name) : tr("New backup")} wide footer={<>
      {(step === "where" || last) && mode !== "choose" && <Button className="mr-auto" loading={test.isPending} disabled={!state.dest} onClick={() => test.mutate()}>{pull || card === "sync" ? tr("Test connection") : tr("Test destination")}</Button>}
      {index > 0 ? <Button onClick={() => setIndex(index - 1)}>{tr("Back")}</Button> : <Button onClick={onClose}>{tr("Cancel")}</Button>}
      {!last && <Button variant={editing ? "secondary" : "primary"} data-backup-next disabled={!stepReady(step, state)} onClick={() => setIndex(index + 1)}>{tr("Next")}</Button>}
      {(last || editing) && <Button variant="primary" data-backup-save loading={save.isPending} disabled={!complete} onClick={() => save.mutate()}>{editing ? tr("Save") : runNow && b.enabled ? tr("Create and run") : tr("Create")}</Button>}
    </>}>
      <div className="space-y-5" data-backup-step={step}>
        <StepBar steps={steps} at={index} reach={reach} onGo={setIndex} />
        {step === "type" && mode !== "full" && (
          <div className="space-y-4">
            <p className="text-[13px]">{tr("Where should the copy of your folders go? Keep it on other disks than the NAS's own: a USB disk, the cloud or another NAS.")}</p>
            <div className="grid gap-3 sm:grid-cols-2">
              <button type="button" onClick={() => startGuided("usb")} className="flex items-start gap-3 rounded-2xl border border-line bg-panel-2 p-4 text-left transition hover:border-accent/50">
                <HardDrive size={26} className="mt-0.5 shrink-0 text-accent" />
                <span><span className="block text-[15px] font-semibold">{tr("To a USB disk")}</span><span className="mt-1 block text-[12.5px] text-muted">{tr("A disk plugged into the NAS. The files stay readable on any computer.")}</span></span>
              </button>
              <button type="button" onClick={() => startGuided("cloud")} className="flex items-start gap-3 rounded-2xl border border-line bg-panel-2 p-4 text-left transition hover:border-accent/50">
                <Cloud size={26} className="mt-0.5 shrink-0 text-accent" />
                <span><span className="block text-[15px] font-semibold">{tr("To the cloud or another NAS")}</span><span className="mt-1 block text-[12.5px] text-muted">{tr("Away from home, safe from a fire or a theft. Encrypted, with earlier versions kept.")}</span></span>
              </button>
            </div>
            <button type="button" className="text-[13px] text-accent" onClick={() => setMode("full")}>{tr("Other types")} →</button>
          </div>
        )}
        {step === "type" && mode === "full" && <button type="button" className="text-[12.5px] text-accent" onClick={() => setMode("choose")}>← {tr("Back to the two simple choices")}</button>}
        {step === "type" && mode === "full" && <div className="grid gap-2 sm:grid-cols-3">
          {(Object.keys(kinds) as CardKind[]).map((k) => (
            <button key={k} type="button" disabled={editing} onClick={() => pickKind(k)} className={cx("flex items-start gap-2.5 rounded-xl border px-3 py-2.5 text-left transition disabled:opacity-60", card === k ? "border-accent bg-accent-soft" : "border-line bg-panel-2 hover:border-accent/40")}>
              <span className="mt-0.5 text-accent">{kinds[k].icon}</span>
              <span><span className="block text-[13px] font-medium">{kinds[k].label}</span><span className="block text-muted text-[11.5px]">{kinds[k].sub}</span></span>
            </button>
          ))}
        </div>}
        {at("what") && card === "pull" && (
          <div className="space-y-4 rounded-xl border border-line p-4">
            <div className="font-medium text-[13px]">{tr("Source: the other NAS")}</div>
            <Field label={tr("Protocol")}>
              <Select value={b.sourceType} disabled={editing} onChange={(e) => { const st = e.target.value as keyof typeof pullProtos; set({ sourceType: st, port: pullProtos[st].port, remotePassword: "", domain: "" }); }}>
                {(Object.keys(pullProtos) as (keyof typeof pullProtos)[]).map((p) => <option key={p} value={p}>{pullProtos[p].label}</option>)}
              </Select>
            </Field>
            <RemoteFields b={b} set={set} userLabel={b.sourceType === "ssh" ? tr("SSH user") : tr("User")} userOptional={b.sourceType !== "ssh"} />
            {b.sourceType !== "ssh" && (
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={tr("Password")} hint={tr("Stored on this NAS and never shown again; handed to rsync or mount.cifs through a file readable by root only.")}><Input type="password" autoComplete="new-password" value={b.remotePassword ?? ""} onChange={(e) => set({ remotePassword: e.target.value })} /></Field>
                {b.sourceType === "smb" && <Field label={tr("Domain or workgroup")} hint={tr("Optional")}><Input value={b.domain ?? ""} onChange={(e) => set({ domain: e.target.value.trim() })} placeholder="WORKGROUP" /></Field>}
              </div>
            )}
            <Field label={b.sourceType === "rsyncd" ? tr("Modules") : b.sourceType === "smb" ? tr("Shares") : tr("Remote folders")} hint={pullProtos[(b.sourceType || "ssh") as keyof typeof pullProtos].hint}>
              <textarea className="input mono h-20" value={remoteSources} onChange={(e) => setRemoteSources(e.target.value)} />
            </Field>
            {b.sourceType === "ssh" && <SSHAuth b={b} set={set} />}
          </div>
        )}
        {at("what") && card === "sync" && (
          <div className="space-y-4">
            <Notice tone="warn">{tr("Deletions propagate both ways: a file deleted on one NAS is deleted on the other at the next run. A snapshot of the local folder is taken before each run (Btrfs or ZFS volume), so a mistake can be recovered from Snapshots / Previous versions.")}</Notice>
            <Field label={tr("Folder of this NAS")}>
              <FolderPicker value={b.sources[0] ?? ""} onChange={(v) => set({ sources: v ? [v] : [] })} label={tr("Folder of this NAS")} quick={sources.folders} quickLabel={tr("Choose…")} />
            </Field>
          </div>
        )}
        {at("what") && card !== "pull" && card !== "sync" && b.kind !== "zfs" && !guided && <BackupVMPicker b={b} set={set} />}
        {at("what") && card !== "pull" && card !== "sync" && (
          <div>
            {b.kind === "zfs" && (
              <Field label={tr("Direction")} className="mb-3">
                <Select value={b.sourceType ? "pull" : "push"} disabled={editing} onChange={(e) => set(e.target.value === "pull" ? { sourceType: "ssh", destType: "local", sources: [], port: 22 } : { sourceType: "", sources: [] })}>
                  <option value="push">{tr("Send a dataset of this NAS (push)")}</option>
                  <option value="pull">{tr("Fetch a dataset from a remote ZFS host (pull)")}</option>
                </Select>
              </Field>
            )}
            {b.kind === "zfs" && <p className="mb-3 text-muted text-[12px]">{tr("ZFS can only replicate one way: the copy is a read-only image of the source. To keep two folders identical with changes on both sides, use a Two-way sync (it works on files).")}</p>}
            {b.kind === "zfs" && pull ? (
              <div className="space-y-4 rounded-xl border border-line p-4">
                <div className="font-medium text-[13px]">{tr("Source: remote ZFS host (StrataOS or any ZFS server)")}</div>
                <RemoteFields b={b} set={set} userLabel={tr("SSH user")} />
                <Field label={tr("Remote dataset")} hint={tr("e.g. tank/photos")}><Input className="mono" value={b.sources[0] ?? ""} onChange={(e) => set({ sources: e.target.value.trim() ? [e.target.value.trim()] : [] })} /></Field>
                <Notice>{tr("This NAS connects to the source; the source holds no access to this NAS, so even compromised it cannot delete its backups. The remote account needs root or: zfs allow <user> snapshot,send,hold,destroy,mount <dataset>")}</Notice>
                <SSHAuth b={b} set={set} />
              </div>
            ) : (
              <>
                <div className="mb-2 text-[12.5px] font-medium text-muted">{b.kind === "zfs" ? tr("Dataset to replicate") : tr("Folders to back up")}</div>
                {guided && !shareFolders(sources).length && <Notice tone="warn">{tr("No shared folder yet: create one in Shared folders first.")}</Notice>}
                {b.kind === "zfs" ? (
                  sources.datasets.length === 0 ? <Notice tone="warn">{tr("No ZFS datasets.")}</Notice> : (
                    <Select value={b.sources[0] ?? ""} onChange={(e) => set({ sources: e.target.value ? [e.target.value] : [] })}>
                      <option value="">{tr("Choose…")}</option>
                      {sources.datasets.map((d) => <option key={d.path} value={d.path}>{d.label}</option>)}
                    </Select>
                  )
                ) : (
                  <div className="grid gap-2 sm:grid-cols-2">
                    {(guided ? shareFolders(sources) : sources.folders).map((f) => (
                      <Checkbox key={f.path} checked={b.sources.includes(f.path)} onChange={(v) => set({ sources: v ? [...b.sources, f.path] : b.sources.filter((x) => x !== f.path) })} label={<span title={f.path}><span className="text-[13px]">{sourceLabel(f)}</span>{!guided && <> <span className="mono text-muted text-[11px]">{f.path}</span></>}</span>} />
                    ))}
                  </div>
                )}
              </>
            )}
          </div>
        )}
        {/* Ticking more folders after choosing the disk may no longer fit. */}
        {mode === "usb" && (at("what") || at("summary")) && <SpaceCheck sources={b.sources} disk={(sources.usb ?? []).find((d) => d.path && b.destPath.startsWith(d.path + "/"))} onFit={setFits} />}
        {at("where") && mode === "cloud" && (
          <div className="grid gap-2 sm:grid-cols-3">
            {([["s3", tr("A cloud storage"), tr("Backblaze B2, Amazon S3, Wasabi…")], ["strataos", tr("Another StrataOS NAS"), tr("At a friend's or family's home")], ["sftp", tr("Another NAS or server"), tr("Synology, QNAP, a Linux server… (SFTP)")]] as const).map(([v, l, sub]) => (
              <button key={v} type="button" onClick={() => set({ destType: v, destPath: "", port: 22 })} className={cx("rounded-xl border px-3 py-2.5 text-left", b.destType === v ? "border-accent bg-accent-soft" : "border-line bg-panel-2 hover:border-accent/40")}>
                <span className="block text-[13px] font-medium">{l}</span><span className="block text-[11.5px] text-muted">{sub}</span>
              </button>
            ))}
          </div>
        )}
        {at("where") && mode === "usb" && (
          <div className="space-y-3 rounded-xl border border-line p-4">
            <div className="font-medium text-[13px]">{tr("USB disk")}</div>
            <UsbPicker sources={sources} value={b.destPath} onPick={(m) => set({ destPath: `${m}/${tr("NAS backup")}` })} />
            <SpaceCheck sources={b.sources} disk={(sources.usb ?? []).find((d) => d.path && b.destPath.startsWith(d.path + "/"))} onFit={setFits} />
          </div>
        )}
        {at("where") && card === "sync" && (
          <div className="space-y-4">
            <div className="space-y-4 rounded-xl border border-line p-4">
              <div className="font-medium text-[13px]">{tr("The other NAS (SFTP)")}</div>
              <RemoteFields b={b} set={set} userLabel={tr("SSH user")} />
              <Field label={tr("Remote folder")} hint={tr("Absolute path, e.g. /volume1/shared. On another StrataOS NAS, an account without SSH access sees the volumes at the root: /main/Shared")}><Input className="mono" value={b.destPath} onChange={(e) => set({ destPath: e.target.value })} /></Field>
              <SSHAuth b={b} set={set} />
            </div>
            <p className="text-muted text-[12px]">{tr("The first run merges both folders without deleting anything. A file changed on both sides is kept twice (both versions, renamed). Two-way sync works on files, on any file system.")}</p>
          </div>
        )}
        {at("where") && card !== "sync" && mode !== "usb" && (
          <div className="space-y-4 rounded-xl border border-line p-4">
            <div className="font-medium text-[13px]">{tr("Destination")}{pull ? ` ${tr("(this NAS)")}` : ""}</div>
            {!pull && !guided && (
              <Field label={tr("Type")}>
                <Select value={b.destType} onChange={(e) => set({ destType: e.target.value as BackupTask["destType"], destPath: "" })}>
                  {destTypes.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
                </Select>
              </Field>
            )}
            {remote && <RemoteFields b={b} set={set} />}
            {b.destType === "datastore" && (
              <Field label={tr("Repository")} hint={tr("Backup → Backup repositories. Its location, password and integrity checks are set there.")}>
                <Select value={b.datastore ?? ""} onChange={(e) => set({ datastore: e.target.value })}>
                  <option value="">{stores.data?.length ? tr("Choose…") : tr("No repositories yet: create one below this list first")}</option>
                  {stores.data?.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
                </Select>
              </Field>
            )}
            {b.destType === "datastore" && ((b.vms?.length ?? 0) > 0 || (b.containers?.length ?? 0) > 0) && <Notice>{tr("VM disks and containers are stored as images cut into blocks: blocks already in the repository (other VMs, earlier runs, other NAS) are not stored again. A VM disk backup can be opened in Restore… to bring back single files.")}</Notice>}
            {b.destType === "strataos" && <VaultPair b={b} set={set} />}
            {b.destType === "s3" && <S3Steps open={!b.accessKey} />}
            {b.destType === "s3" && (
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={tr("Endpoint")} className="sm:col-span-2" hint={tr("e.g. https://s3.eu-west-3.amazonaws.com, https://s3.us-west-002.backblazeb2.com, http://minio:9000")}><Input value={b.s3Endpoint ?? ""} onChange={(e) => set({ s3Endpoint: e.target.value })} /></Field>
                <Field label={tr("Access key")}><Input value={b.accessKey ?? ""} onChange={(e) => set({ accessKey: e.target.value })} /></Field>
                <Field label={tr("Secret key")}><Input type="password" value={b.secretKey ?? ""} onChange={(e) => set({ secretKey: e.target.value })} /></Field>
              </div>
            )}
            {b.destType !== "strataos" && b.destType !== "datastore" && <Field
              label={b.kind === "zfs" ? tr("Destination dataset") : b.destType === "s3" ? tr("Bucket / folder") : b.destType === "rest" ? tr("REST server URL") : b.destType === "local" ? tr("Destination folder") : tr("Remote path")}
              hint={b.kind === "zfs" ? tr("e.g. backup/media (created automatically)") : pull ? tr("Each source is copied into a sub-folder. A new folder on Btrfs or ZFS becomes its own sub-volume or dataset, so its snapshots hold only this backup.") : b.destType === "local" ? tr("Inside a volume, e.g. /srv/strata/usb/backups (a USB disk is imported from Storage Manager)") : undefined}
            >
              {b.destType === "local" && b.kind !== "zfs" ? <LocalFolder value={b.destPath} onChange={(v) => set({ destPath: v })} sources={sources} suffix={pull ? "other-nas" : "sauvegardes"} /> : <Input className="mono" value={b.destPath} onChange={(e) => set({ destPath: e.target.value })} />}
            </Field>}
            {b.destType === "local" && !pull && <Switch checked={!!b.offsite} onChange={(v) => set({ offsite: v })} label={tr("Kept off-site")} hint={tr("A USB disk you take away from the NAS between backups: it then counts as the off-site copy of the 3-2-1 rule.")} />}
            {(b.destType === "s3" || b.destType === "rest") && <TLSTrustField address={(b.destType === "s3" ? b.s3Endpoint : b.destPath) ?? ""} value={trustOf(b)} onChange={(v) => set(v)} />}
            {remote && <SSHAuth b={b} set={set} />}
          </div>
        )}
        {at("where") && b.kind === "restic" && b.destType !== "datastore" && (
          <div className="space-y-3 rounded-xl border border-line p-4">
            {<Field label={tr("Repository password")} hint={tr("Encrypts all data. Without it, the backup is unrecoverable: keep it outside the NAS.")}><Input type="password" value={b.password ?? ""} onChange={(e) => set({ password: e.target.value })} /></Field>}
          </div>
        )}
        {at("when") && (
          <div className="space-y-3">
            <Switch checked={scheduled} onChange={setScheduled} label={tr("Run automatically")} hint={scheduled ? describeCron(toCron(plan)) : tr("Otherwise, only on demand")} />
            {scheduled && <ScheduleEditor presets plan={plan} onChange={setPlan} />}
          </div>
        )}
        {at("when") && b.kind === "rsync" && (
          <div className="space-y-3">
            {<Switch checked={!!b.delete} onChange={(v) => set({ delete: v })} label={tr("Exact mirror")} hint={pull ? tr("Deletes from the copy the files deleted on the other NAS (snapshots still keep them). Without this option, nothing is ever erased from the copy.") : tr("Deletes from the destination the files deleted at the source. Without this option, nothing is ever erased from the copy.")} />}
            {pull && <VersionsFields b={b} set={set} />}
          </div>
        )}
        {at("when") && card === "sync" && (
          <div className="space-y-3">
            <div className="text-[12.5px] font-medium text-muted">{tr("Snapshots of the local folder before each run")}</div>
            <VersionsFields b={b} set={set} always />
          </div>
        )}
        {at("when") && b.kind === "restic" && (
          <AdvancedOptions label={tr("Versions kept")} open={!guided} summary={tr("{0} daily, {1} weekly, {2} monthly", b.keepDaily ?? 0, b.keepWeekly ?? 0, b.keepMonthly ?? 0)}>
            <div className="grid grid-cols-3 gap-3 sm:grid-cols-6">
              <Field label={tr("Latest")}><Input type="number" min={0} value={b.keepLast ?? 0} onChange={(e) => set({ keepLast: +e.target.value })} /></Field>
              <Field label={tr("Hourly")}><Input type="number" min={0} value={b.keepHourly ?? 0} onChange={(e) => set({ keepHourly: +e.target.value })} /></Field>
              <Field label={tr("Daily")}><Input type="number" min={0} value={b.keepDaily ?? 0} onChange={(e) => set({ keepDaily: +e.target.value })} /></Field>
              <Field label={tr("Weekly")}><Input type="number" min={0} value={b.keepWeekly ?? 0} onChange={(e) => set({ keepWeekly: +e.target.value })} /></Field>
              <Field label={tr("Monthly")}><Input type="number" min={0} value={b.keepMonthly ?? 0} onChange={(e) => set({ keepMonthly: +e.target.value })} /></Field>
              <Field label={tr("Yearly")}><Input type="number" min={0} value={b.keepYearly ?? 0} onChange={(e) => set({ keepYearly: +e.target.value })} /></Field>
            </div>
            {b.destType === "datastore" && <p className="text-muted text-[12px]">{tr("Each VM, container and the folders keep their own versions by these rules; the data no version uses any more is removed by the repository's daily cleanup.")}</p>}
          </AdvancedOptions>
        )}
        {at("when") && b.kind === "zfs" && (
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={tr("Replication points kept")}><Input type="number" min={1} value={b.keepLast ?? 7} onChange={(e) => set({ keepLast: Math.max(1, +e.target.value) })} /></Field>
            <div className="pt-6"><Switch checked={!!b.recursive} onChange={(v) => set({ recursive: v })} label={tr("Include child datasets")} /></div>
          </div>
        )}
        {at("when") && (b.kind === "rsync" || b.kind === "sync" || b.kind === "restic") && <ExcludeChips value={excludes} onChange={setExcludes} hint={b.kind === "sync" ? tr("e.g. *.tmp, Thumbs.db, cache/**") : tr("e.g. *.tmp, Thumbs.db, cache/")} />}
        {at("when") && (b.kind === "rsync" || b.kind === "sync") && (
          <AdvancedOptions open={editing && (!!b.bwLimit || !!b.offsite)} summary={tr("Bandwidth limit")}>
            <Field label={tr("Bandwidth limit")} hint={tr("e.g. 10M (per second); empty: no limit")}><Input className="!w-40" value={b.bwLimit ?? ""} onChange={(e) => set({ bwLimit: e.target.value.trim() })} placeholder={tr("None")} /></Field>
            {mode === "usb" && <Switch checked={!!b.offsite} onChange={(v) => set({ offsite: v })} label={tr("Kept off-site")} hint={tr("A USB disk you take away from the NAS between backups: it then counts as the off-site copy of the 3-2-1 rule.")} />}
          </AdvancedOptions>
        )}
        {at("summary") && (
          <div className="space-y-5">
            <Field label={tr("Name of the backup")}><Input value={b.name} onChange={(e) => set({ name: e.target.value })} placeholder={card === "pull" ? tr("e.g. Office NAS to this NAS") : tr("e.g. Photos to USB disk")} /></Field>
            <dl className="divide-y divide-line rounded-xl border border-line text-[13px]" data-backup-summary>
              {recap.map((r) => (
                <div key={r.label} className="flex items-start gap-3 px-4 py-2.5">
                  <dt className="w-28 shrink-0 text-muted">{r.label}</dt>
                  <dd className="min-w-0 flex-1 break-words">{r.value}</dd>
                  {steps.includes(r.step) && <button type="button" className="shrink-0 text-[12.5px] text-accent" aria-label={tr("Change: {0}", r.label)} onClick={() => setIndex(steps.indexOf(r.step))}>{tr("Change")}</button>}
                </div>
              ))}
            </dl>
            {(editing || !guided) && <Switch checked={b.enabled} onChange={(v) => set({ enabled: v })} label={tr("Backup active")} />}
            {!editing && b.enabled && <Checkbox checked={runNow} onChange={setRunNow} label={tr("Run it now, as soon as it is created")} />}
            {!editing && runNow && b.enabled && <p className="text-[12px] text-muted">{tr("The first copy takes the longest: everything is copied. The following ones only take what changed. You can close this page meanwhile.")}</p>}
          </div>
        )}
        <ErrorBox error={save.error || test.error} />
      </div>
    </Modal>
  );
}

/** How to get the cloud storage details (Backblaze B2, S3…), step by step. */
function S3Steps({ open: initial }: { open: boolean }) {
  const [open, setOpen] = useState(initial);
  return (
    <div className="rounded-xl border border-line bg-panel-2/50 p-4">
      <button type="button" className="text-[13px] font-medium text-accent" aria-expanded={open} onClick={() => setOpen(!open)}>{tr("A copy in the cloud, step by step")}</button>
      {open && <div className="mt-3"><SetupSteps steps={[
        tr("At your cloud storage provider (Backblaze B2, Amazon S3, Wasabi, Scaleway…), create a private bucket."),
        tr("Create an access key allowed to use this bucket only: Backblaze calls it an application key (keyID and applicationKey)."),
        tr("Copy the endpoint shown with the bucket (for Backblaze, on the bucket page: s3.<region>.backblazeb2.com) and write https:// in front."),
        tr("Fill in the fields below, with the bucket name as the folder, and choose the repository password: keep it outside the NAS, without it the backup cannot be restored."),
      ]} /></div>}
    </div>
  );
}
