import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArchiveRestore, Download, ExternalLink, HardDrive, LifeBuoy, RefreshCw, Usb } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { ago, bytes, dateTime } from "../../lib/format";
import { Badge, Button, Card, ErrorBox, Field, Notice, Select, Switch, useUI } from "../../components/ui";
import { FolderPicker } from "../../components/FolderPicker";
import { tr, srv } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";

type Plan = { enabled?: boolean; folder?: string; cron?: string; keep?: number; offsite?: string };
type SysBackup = { id: string; path: string; size: number; created: string; version?: string; keyFingerprint?: string };
type Disk = { device: string; model: string; size: number; serial?: string; why?: string };
type RescueState = {
  supported: boolean; raspberryPi: boolean; arch: string; version: string; isoName: string; isoUrl: string; cached?: number;
  disks: Disk[]; plan: Plan; keep: number; backups: SysBackup[]; offsiteTasks: { id: string; name: string }[];
};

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
  const write = useAction((d: string) => api.post("/api/system/rescue/usb", { device: d }));
  if (!data) return error ? <ErrorBox error={error} /> : null;
  const last = data.backups[0];
  const changed = JSON.stringify({ ...data.plan, keep: data.plan.keep || data.keep }) !== JSON.stringify(plan);
  const askWrite = async (d: Disk) => {
    if (await confirm({ title: tr("Make the rescue stick on this USB disk?"), text: tr("{0} ({1}) will be erased: everything on it is lost. The NAS downloads the StrataOS installer (about 1 GB) if it does not have it yet, writes it, then checks it.", d.model || d.device, bytes(d.size)), danger: true, confirm: tr("Erase and write") })) write.mutate(d.device);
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
          {data.disks.map((d) => (
            <div key={d.device} className="flex flex-wrap items-center gap-3 rounded-xl border border-line bg-panel-2 px-3 py-2.5">
              <Usb size={18} className="shrink-0 text-accent" />
              <div className="min-w-0 flex-1">
                <div className="truncate text-[13px] font-medium">{d.model || tr("USB disk")}{!simple ? ` · ${d.device}` : ""}</div>
                <div className="text-[11.5px] text-muted">{bytes(d.size)}{d.why ? ` · ${srv(d.why)}` : ""}</div>
              </div>
              <Button size="sm" disabled={!!d.why} loading={write.isPending && write.variables === d.device} onClick={() => askWrite(d)}>{tr("Make the stick")}</Button>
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
            <li>{tr("If the data disks were lost too: install StrataOS from the stick on new disks, restore your files and the system backup from the off-site copy (Backup → Restore, with its password), then start from the stick again and choose the restore.")}</li>
          </ol>
          <div className="flex items-center gap-2 text-muted text-[11.5px]"><HardDrive size={13} />{tr("Details: Help → Guide, “Rescue of the NAS”.")}</div>
        </Step>
      </>)}
    </Card>
  );
}
