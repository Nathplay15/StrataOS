import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArchiveRestore, CloudDownload, Download, ExternalLink, HardDrive, LifeBuoy, RefreshCw, Usb } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { ago, bytes, dateTime } from "../../lib/format";
import { Badge, Button, Card, ErrorBox, Field, Input, Notice, Select, Switch, useUI } from "../../components/ui";
import { FolderPicker } from "../../components/FolderPicker";
import { tr, srv } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";

type Plan = { enabled?: boolean; folder?: string; cron?: string; keep?: number; offsite?: string };
type SysBackup = { id: string; path: string; size: number; created: string; version?: string; keyFingerprint?: string };
type Disk = { device: string; model: string; size: number; serial?: string; why?: string };
type RescueState = {
  supported: boolean; raspberryPi: boolean; arch: string; version: string; isoName: string; isoUrl: string; cached?: number;
  disks: Disk[]; plan: Plan; keep: number; backups: SysBackup[]; offsiteTasks: { id: string; name: string }[];
  minPassphrase: number; stickBackup?: SysBackup; stickNeed?: number;
};
type OffsiteBackup = { task: string; taskName: string; point: string; pointAt: string; path: string; name: string; hostname: string; created: string; version: string; size: number; keyFingerprint: string; here?: boolean };
type OffsiteList = { backups: OffsiteBackup[]; failed: { task: string; taskName: string; error: string }[]; tasks: number };

function Step({ n, title, children }: { n: number; title: string; children: React.ReactNode }) {
  return (
    <div className="flex gap-3">
      <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-accent-soft text-[13px] font-semibold text-accent">{n}</div>
      <div className="min-w-0 flex-1 space-y-2 pb-5"><div className="font-medium text-[13.5px]">{title}</div>{children}</div>
    </div>
  );
}

/** Rescue of the NAS itself: system backup, rescue USB stick, what to do on the day. */
export function RescueCard({ volumes }: { volumes: { path: string; label: string }[] }) {
  const { confirm } = useUI();
  const simple = simpleMode(useUILevel());
  const { data, error, refetch, isFetching } = useQuery({ queryKey: ["rescue"], queryFn: () => api.get<RescueState>("/api/system/rescue") });
  const [plan, setPlan] = useState<Plan>({});
  useEffect(() => { if (data) setPlan({ ...data.plan, keep: data.plan.keep || data.keep }); }, [data]);
  const save = useAction((p: Plan) => api.put("/api/system/rescue/plan", p), { success: tr("Saved") });
  const now = useAction(() => api.post("/api/system/rescue/backup"));
  const [withBackup, setWithBackup] = useState(false);
  const [pass, setPass] = useState("");
  const [pass2, setPass2] = useState("");
  const write = useAction((d: string) => api.post("/api/system/rescue/usb", withBackup ? { device: d, withBackup: true, passphrase: pass } : { device: d }));
  const [lookOffsite, setLookOffsite] = useState(false);
  const offsite = useQuery({ queryKey: ["rescue-offsite"], queryFn: () => api.get<OffsiteList>("/api/system/rescue/offsite"), enabled: lookOffsite });
  const [fetchFolder, setFetchFolder] = useState("");
  const fetchBack = useAction((b: OffsiteBackup) => api.post("/api/system/rescue/offsite/fetch", { task: b.task, point: b.point, path: b.path, folder: fetchFolder || data?.plan.folder || "" }));
  if (!data) return error ? <ErrorBox error={error} /> : null;
  const last = data.backups[0];
  const changed = JSON.stringify({ ...data.plan, keep: data.plan.keep || data.keep }) !== JSON.stringify(plan);
  const passOK = !withBackup || (pass.length >= data.minPassphrase && pass === pass2);
  const tooSmall = (d: Disk) => withBackup && !!data.stickNeed && d.size < data.stickNeed;
  const askWrite = async (d: Disk) => {
    const text = tr("{0} ({1}) will be erased: everything on it is lost. The NAS downloads the StrataOS installer (about 1 GB) if it does not have it yet, writes it, then checks it.", d.model || d.device, bytes(d.size))
      + (withBackup ? " " + tr("The system backup goes on it too, encrypted with your passphrase: without the passphrase it cannot be restored.") : "");
    if (await confirm({ title: tr("Make the rescue stick on this USB disk?"), text, danger: true, confirm: tr("Erase and write") })) write.mutate(d.device);
  };
  const askFetch = async (b: OffsiteBackup) => {
    if (await confirm({ title: tr("Bring this system backup back?"), text: tr("The system backup of {0} ({1}, {2}) is copied from “{3}” to {4}, then checked. Then start the NAS from the rescue stick and choose the restore, or make a stick that carries it.", b.hostname, dateTime(b.created), bytes(b.size), b.taskName, fetchFolder || data.plan.folder || ""), confirm: tr("Bring it back") })) fetchBack.mutate(b);
  };
  return (
    <Card className="mt-6" title={<span className="flex items-center gap-2"><LifeBuoy size={16} />{tr("Rescue of the NAS")}{last ? <Badge tone="ok">{tr("System backed up {0}", ago(last.created))}</Badge> : <Badge tone="warn">{tr("No system backup")}</Badge>}</span>}>
      <p className="mb-4 text-muted text-[12.5px]">{tr("If the disk that holds the system dies, your files on the data disks are safe, but the NAS no longer starts. With a system backup and a rescue USB stick, it comes back as it was (settings, accounts, apps) in about 20 minutes, without the Internet.")}</p>
      {!data.supported ? (
        <Notice tone="warn">{data.raspberryPi ? tr("A Raspberry Pi starts from its SD card: keep a copy of the card with the Raspberry Pi Imager instead of a rescue stick.") : tr("There is no rescue stick for this machine.")}</Notice>
      ) : (<>
        <Step n={1} title={tr("Back up the system regularly")}>
          <Switch checked={!!plan.enabled} onChange={(v) => setPlan({ ...plan, enabled: v })} label={tr("Every Sunday night")} hint={tr("The system and its settings go to a folder of a data volume; the two newest backups are kept.")} />
          <Field label={tr("Folder (on a data disk, not the system disk)")}><FolderPicker value={plan.folder ?? ""} onChange={(v) => setPlan({ ...plan, folder: v })} quick={volumes} suffix="system-backups" label={tr("Folder")} /></Field>
          <Field label={tr("Also keep it away from home")} hint={data.offsiteTasks.length ? tr("The system backup is added to this off-site backup, encrypted like the rest.") : tr("Create an off-site backup first (the 3-2-1 assistant above).")}>
            <Select value={plan.offsite ?? ""} disabled={!data.offsiteTasks.length} onChange={(e) => setPlan({ ...plan, offsite: e.target.value })}>
              <option value="">{tr("No")}</option>
              {data.offsiteTasks.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
            </Select>
          </Field>
          {!simple && <Field label={tr("System backups kept")}><Select className="!w-28" value={String(plan.keep ?? 2)} onChange={(e) => setPlan({ ...plan, keep: +e.target.value })}>{[1, 2, 3, 4, 6, 8].map((n) => <option key={n} value={n}>{n}</option>)}</Select></Field>}
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" size="sm" disabled={!changed || (!!plan.enabled && !plan.folder)} loading={save.isPending} onClick={() => save.mutate(plan)}>{tr("Save")}</Button>
            <Button size="sm" icon={<ArchiveRestore size={14} />} disabled={!data.plan.folder || changed} loading={now.isPending} onClick={() => now.mutate()}>{tr("Back up the system now")}</Button>
          </div>
          {last && <div className="text-muted text-[12px]">{tr("Last system backup: {0}, {1}.", dateTime(last.created), bytes(last.size))}{!simple && last.keyFingerprint ? " " + tr("Signing key: {0}…", last.keyFingerprint.slice(0, 16)) : ""}</div>}
          <ErrorBox error={save.error || now.error} />
        </Step>
        <Step n={2} title={tr("Make the rescue USB stick")}>
          <p className="text-muted text-[12.5px]">{tr("The StrataOS installer, on a USB stick of 2 GB or more. Make it now and keep it with the NAS: the day you need it, the NAS may not start any more.")}</p>
          <Switch checked={withBackup} disabled={!data.stickBackup} onChange={setWithBackup} label={tr("Put the system backup on the stick too")}
            hint={data.stickBackup ? tr("The stick then restores the NAS even if the data disks are lost too. The backup of {0} is encrypted with a passphrase you choose; it holds every secret of the NAS. A new stick is needed to carry a newer backup.", dateTime(data.stickBackup.created)) : tr("Back up the system first (step 1).")} />
          {withBackup && (<>
            <div className="grid gap-2 sm:grid-cols-2">
              <Field label={tr("Passphrase of the stick")} hint={tr("At least {0} characters. Write it down and keep it away from the stick: it is asked when restoring.", data.minPassphrase)}><Input type="password" autoComplete="new-password" value={pass} onChange={(e) => setPass(e.target.value)} /></Field>
              <Field label={tr("Passphrase again")}><Input type="password" autoComplete="new-password" value={pass2} onChange={(e) => setPass2(e.target.value)} /></Field>
            </div>
            {pass2 !== "" && pass !== pass2 && <Notice tone="warn">{tr("The two passphrases differ.")}</Notice>}
            {data.stickNeed !== undefined && <div className="text-muted text-[12px]">{tr("Needs a stick of {0} or more.", bytes(data.stickNeed))}</div>}
          </>)}
          {data.disks.map((d) => (
            <div key={d.device} className="flex flex-wrap items-center gap-3 rounded-xl border border-line bg-panel-2 px-3 py-2.5">
              <Usb size={18} className="shrink-0 text-accent" />
              <div className="min-w-0 flex-1">
                <div className="truncate text-[13px] font-medium">{d.model || tr("USB disk")}{!simple ? ` · ${d.device}` : ""}</div>
                <div className="text-[11.5px] text-muted">{bytes(d.size)}{d.why ? ` · ${srv(d.why)}` : tooSmall(d) ? ` · ${tr("too small for the system backup")}` : ""}</div>
              </div>
              <Button size="sm" disabled={!!d.why || tooSmall(d) || !passOK} loading={write.isPending && write.variables === d.device} onClick={() => askWrite(d)}>{tr("Make the stick")}</Button>
            </div>
          ))}
          {!data.disks.length && <Notice>{tr("Plug a USB stick into the NAS, then click “Search again”.")}</Notice>}
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="ghost" icon={<RefreshCw size={14} />} loading={isFetching} onClick={() => refetch()}>{tr("Search again")}</Button>
          </div>
          <div className="text-[12.5px]">
            {tr("Or on a computer: download the image, then write it to a stick with balenaEtcher (etcher.balena.io).")}
            <div className="mt-1.5 flex flex-wrap gap-2">
              <a href={data.isoUrl} target="_blank" rel="noreferrer"><Button size="sm" icon={<ExternalLink size={14} />}>{tr("Download the image")}</Button></a>
              {data.cached !== undefined && <Button size="sm" icon={<Download size={14} />} onClick={() => { window.location.href = "/api/system/rescue/iso"; }}>{tr("From the NAS ({0})", bytes(data.cached))}</Button>}
            </div>
            {!simple && <div className="mt-1 text-muted text-[11.5px] mono">{data.isoName}</div>}
          </div>
          <ErrorBox error={write.error} />
        </Step>
        <Step n={3} title={tr("The day the system disk dies")}>
          <ol className="list-decimal space-y-1 pl-5 text-[12.5px]">
            <li>{tr("Replace the system disk. Leave the data disks in place: the system backup is on them.")}</li>
            <li>{tr("Plug the rescue stick and start the NAS from it (boot menu key: often F11, F12 or Esc).")}</li>
            <li>{tr("Choose “Restore a StrataOS system backup”. The newest backup is found and put back; the NAS restarts as it was.")}</li>
            <li>{tr("If the stick carries the system backup, the installer asks for its passphrase: the NAS comes back even without its data disks.")}</li>
            <li>{tr("If the data disks were lost too and the stick carries no backup: install StrataOS from the stick, import your configuration backup (it brings back your backup tasks), bring the system backup back from the off-site copy below, then start from the stick again and choose the restore.")}</li>
          </ol>
          <div className="space-y-2 rounded-xl border border-line bg-panel-2 px-3 py-2.5">
            <div className="flex flex-wrap items-center gap-2">
              <CloudDownload size={16} className="text-accent" />
              <div className="flex-1 text-[13px] font-medium">{tr("Bring back a system backup from an off-site copy")}</div>
              <Button size="sm" loading={offsite.isFetching} onClick={() => { if (lookOffsite) offsite.refetch(); else setLookOffsite(true); }}>{tr("Look in the backups")}</Button>
            </div>
            {lookOffsite && offsite.data && (<>
              {!offsite.data.backups.length && <Notice>{offsite.data.tasks ? tr("No system backup was found in the newest version of your versioned backups.") : tr("This NAS has no versioned backup: import your configuration backup first, or create the backup again with the same destination and password.")}</Notice>}
              {offsite.data.backups.length > 0 && <Field label={tr("Bring it back to")} hint={tr("A folder of a data volume. The rescue stick finds it there.")}><FolderPicker value={fetchFolder || data.plan.folder || ""} onChange={setFetchFolder} quick={volumes} suffix="system-backups" label={tr("Folder")} /></Field>}
              {offsite.data.backups.map((b) => (
                <div key={b.task + b.path} className="flex flex-wrap items-center gap-3">
                  <div className="min-w-0 flex-1 text-[12.5px]">
                    <div className="font-medium">{b.hostname}, {dateTime(b.created)} · {bytes(b.size)}</div>
                    <div className="text-muted text-[11.5px]">{tr("In “{0}”", b.taskName)}{!simple ? ` · StrataOS ${b.version} · ${tr("Signing key: {0}…", b.keyFingerprint.slice(0, 16))}` : ""}</div>
                  </div>
                  {b.here ? <Badge tone="ok">{tr("Already on this NAS")}</Badge> : <Button size="sm" disabled={!(fetchFolder || data.plan.folder)} loading={fetchBack.isPending && fetchBack.variables === b} onClick={() => askFetch(b)}>{tr("Bring it back")}</Button>}
                </div>
              ))}
              {offsite.data.failed.map((f) => <div key={f.task} className="text-[11.5px] text-muted">{tr("“{0}” could not be read: {1}", f.taskName, srv(f.error))}</div>)}
            </>)}
            <ErrorBox error={offsite.error || fetchBack.error} />
          </div>
          <div className="flex items-center gap-2 text-muted text-[11.5px]"><HardDrive size={13} />{tr("Details: Help → Guide, “Rescue of the NAS”.")}</div>
        </Step>
      </>)}
    </Card>
  );
}
