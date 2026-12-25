import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeftRight, Cloud, Download, FolderSync, HardDrive, History, Layers, RefreshCw } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { BackupTask, Job, ScheduleRun } from "../../lib/types";
import { waitJob } from "../storage/StorageAssistant";
import { ago, bytes, cx, dateTime } from "../../lib/format";
import { Button, Empty, ErrorBox, Modal, Notice, TechnicalDetails, useUI } from "../../components/ui";
import { tr, trn, srv } from "../../lib/i18n";
import { RunIcon } from "../../components/StopJob";
import { sourceLabel, type SourceFolder } from "../../lib/shares";

// What the pages of the Backup suite share: the folders a backup can copy,
// the USB disk picker, the kinds of task and their words, the history dialog,
// and the queries of the task list and the sources.
export type UsbDisk = { path?: string; device?: string; name: string; model: string; size: number; fsType?: string; free?: number; blank?: boolean };
export type Sources = { folders: SourceFolder[]; datasets: { path: string; label: string }[]; usb?: UsbDisk[] };

// The shared folders among the sources (the guided backups offer these).
export const shareFolders = (s: Sources) => s.folders.filter((f) => f.label.startsWith("Share"));

/** Big media and other backups (films, Time Machine) are not ticked at first
 *  for a USB disk: documents and photos are; the others stay a tick away. */
export const bulkyFolder = (name: string) => /^(media|m[ée]dias?|vid[ée]os?|films?|movies|tv|s[ée]ries|time ?machine|backups?|sauvegardes?|downloads?|t[ée]l[ée]chargements?)$/i.test(name.trim());

// A volume name for a USB disk used as it is (letters, digits, - and _),
// not taken yet.
function usbVolumeName(d: UsbDisk, s: Sources) {
  const base = "usb-" + ((d.name || d.model || "disk").normalize("NFD").replace(/[^A-Za-z0-9_-]+/g, "-").replace(/^-+|-+$/g, "").toLowerCase().slice(0, 24) || "disk");
  const taken = new Set(s.folders.filter((f) => f.label.startsWith("Volume ")).map((f) => f.label.slice(7)));
  let n = base;
  for (let i = 2; taken.has(n); i++) n = `${base}-${i}`;
  return n;
}

// "To a USB disk": the disks plugged into the NAS, already in use or found
// with their own file system (used as they are, without formatting).
export function UsbPicker({ sources, value, onPick }: { sources: Sources; value: string; onPick: (mount: string) => void }) {
  const qc = useQueryClient();
  const [pending, setPending] = useState("");
  const refresh = () => qc.invalidateQueries({ queryKey: ["backup-sources"] });
  const { confirm } = useUI();
  const use = useAction((d: UsbDisk) => { const name = usbVolumeName(d, sources); setPending(name); return api.post("/api/storage/volumes/import", { name, device: d.device }); }, { onDone: refresh });
  // A blank disk (new from the shop): formatted for the NAS, after a confirmation.
  const prepare = useAction(async (d: UsbDisk) => {
    const name = usbVolumeName(d, sources);
    const j = await api.post<Job>("/api/storage/volumes", { name, fsType: "ext4", devices: [d.device] });
    await waitJob(j);
    setPending(name);
  }, { onDone: refresh });
  const askPrepare = async (d: UsbDisk) => {
    if (await confirm({ title: tr("Prepare this USB disk?"), text: tr("{0} ({1}) is empty. Preparing it for the backups erases everything on it.", d.model || tr("USB disk"), bytes(d.size)), danger: true, confirm: tr("Erase and prepare") })) prepare.mutate(d);
  };
  const disks = sources.usb ?? [];
  useEffect(() => {
    const d = pending && disks.find((x) => x.path && x.name === pending);
    if (d) { setPending(""); onPick(d.path!); }
  }, [pending, disks, onPick]);
  const foreign = (f?: string) => !!f && ["vfat", "exfat", "ntfs"].includes(f);
  return (
    <div className="space-y-2">
      {!disks.length && (
        <Notice>{tr("No USB disk found. Plug the disk into the NAS, wait a few seconds, then click \"Search again\".")}</Notice>
      )}
      {disks.map((d) => {
        const on = !!d.path && value.startsWith(d.path + "/");
        return (
          <div key={d.path ?? d.device} className={cx("flex flex-wrap items-center gap-3 rounded-xl border px-3 py-2.5", on ? "border-accent bg-accent-soft" : "border-line bg-panel-2")}>
            <HardDrive size={18} className="shrink-0 text-accent" />
            <div className="min-w-0 flex-1">
              <div className="truncate text-[13px] font-medium">{d.model || d.name || tr("USB disk")}{d.name && d.model ? ` · ${d.name}` : ""}</div>
              <div className="text-[11.5px] text-muted">{d.blank ? tr("USB disk found, empty: prepare it (erases it)") : d.free !== undefined && d.path ? tr("{0} free of {1}", bytes(d.free), bytes(d.size)) : bytes(d.size)}{foreign(d.fsType) ? ` · ${tr("formatted for Windows and Mac: files and dates are copied, not the owners and rights")}` : ""}</div>
            </div>
            {d.blank ? (
              <Button size="sm" loading={prepare.isPending} onClick={() => askPrepare(d)}>{tr("Prepare")}</Button>
            ) : d.path ? (
              <Button size="sm" variant={on ? "primary" : "secondary"} onClick={() => onPick(d.path!)}>{on ? tr("Chosen") : tr("Choose")}</Button>
            ) : (
              <Button size="sm" loading={use.isPending} onClick={() => use.mutate(d)}>{tr("Use this disk")}</Button>
            )}
          </div>
        );
      })}
      <Button size="sm" variant="ghost" icon={<RefreshCw size={14} />} onClick={refresh}>{tr("Search again")}</Button>
      <ErrorBox error={use.error || prepare.error} />
    </div>
  );
}

/** What a copy to a USB disk would take, against the disk's free space. */
export function SpaceCheck({ sources, disk, onFit }: { sources: string[]; disk?: UsbDisk; onFit: (fits: boolean) => void }) {
  const est = useQuery({
    queryKey: ["backup-estimate", [...sources].sort().join("|")],
    queryFn: () => api.post<{ total: number; complete: boolean }>("/api/backups/estimate", { paths: sources }),
    enabled: sources.length > 0,
    staleTime: 60_000,
  });
  const free = disk?.free;
  const fits = !est.data || free === undefined || est.data.total <= free;
  useEffect(() => onFit(fits), [fits, onFit]);
  if (!sources.length || !disk?.path) return null;
  if (!est.data) return <p className="text-muted text-[12px]">{tr("Measuring the folders…")}</p>;
  const text = tr("About {0} to copy, {1} free on the disk.", bytes(est.data.total), free !== undefined ? bytes(free) : "?");
  return fits ? <p className="text-muted text-[12px]">{text}</p> : <Notice tone="warn">{text} {tr("Too big for this disk: untick some folders or use a larger disk.")}</Notice>;
}

export const kinds = {
  rsync: { label: tr("File copy"), sub: tr("Mirror files (rsync) to a disk, a volume or an SSH server"), icon: <FolderSync size={18} /> },
  pull: { label: tr("Back up another NAS"), sub: tr("Fetch folders from another NAS or server (rsync, SSH, SMB), with versions"), icon: <Download size={18} /> },
  restic: { label: tr("Versioned backup"), sub: tr("Encrypted and deduplicated (restic): local, SFTP, S3, B2, MinIO…"), icon: <Cloud size={18} /> },
  zfs: { label: tr("ZFS replication"), sub: tr("Snapshots sent to or fetched from another pool, local or remote"), icon: <Layers size={18} /> },
  sync: { label: tr("Two-way sync"), sub: tr("Keep a folder identical on two NAS, changes on both sides (SFTP)"), icon: <ArrowLeftRight size={18} /> },
};
export type CardKind = keyof typeof kinds;
export const cardOf = (b: BackupTask): CardKind => (b.kind === "rsync" && b.sourceType ? "pull" : b.kind);

export function srcLabel(b: BackupTask, src?: Sources) {
  if (b.kind === "zfs" && b.sourceType) return `${b.user}@${b.host}:${b.sources[0] ?? ""}`;
  switch (b.kind === "rsync" ? b.sourceType : "") {
    case "ssh": return b.sources.map((s) => `${b.user}@${b.host}:${s}`).join(", ");
    case "rsyncd": return b.sources.map((s) => `rsync://${b.host}/${s}`).join(", ");
    case "smb": return b.sources.map((s) => `//${b.host}/${s}`).join(", ");
  }
  // Folders of this NAS by their name ("Photos de famille"), the path when unknown.
  return b.sources.map((p) => { const f = src?.folders.find((x) => x.path === p); return f ? sourceLabel(f) : p; }).join(", ");
}

export const blank: BackupTask = { id: "", name: "", kind: "rsync", sources: [], destType: "local", destPath: "", port: 22, cron: "0 1 * * *", enabled: true, history: [], keepDaily: 7, keepWeekly: 4, keepMonthly: 12, keepLast: 7 };

/** Where a backup goes, in words: "USB disk SanDisk › NAS backup", "the other NAS 192.0.2.30". */
export function plainDest(b: BackupTask, stores?: { id: string; name: string }[], src?: Sources): string {
  if (b.destType === "local" && b.kind !== "zfs") {
    const disk = (src?.usb ?? []).find((d) => d.path && b.destPath.startsWith(d.path + "/"));
    if (disk) return tr("USB disk {0} › {1}", disk.model || disk.name, b.destPath.slice(disk.path!.length + 1).split("/").join(" › "));
    const m = /^\/srv\/strata\/([^/]+)\/?(.*)$/.exec(b.destPath);
    if (m) {
      const where = m[2].split("/").filter(Boolean).join(" › ");
      return /^usb-/.test(m[1]) ? tr("USB disk {0} › {1}", m[1].slice(4), where) : where || m[1];
    }
  }
  if ((b.destType === "ssh" || b.destType === "sftp") && b.host) return tr("the other NAS {0}", b.host);
  return destLabel(b, stores) ?? "";
}

/** A successful run in plain words ("12 new or changed files (301 MB)"), null when
 *  unknown (runs before 0.19 have only their message, shown as it is). */
export function runSummary(run: ScheduleRun): string | null {
  const f = run.files;
  if (!f) return null;
  if (f.folders) return trn(f.folders, "{0} folder copied", "{0} folders copied");
  const n = f.new + f.changed;
  return n === 0 ? tr("Nothing new since the last backup") : trn(n, "{0} new or changed file ({1})", "{0} new or changed files ({1})", bytes(f.added));
}

/** The last run in plain words ("Saved 2 hours ago: 12 new or changed files (301 MB)"). */
export function runText(r: ScheduleRun): string {
  const sum = r.status === "success" ? runSummary(r) : null;
  return sum ? tr("Saved {0}: {1}", ago(r.started), sum) : `${ago(r.started)} — ${srv(r.message)}`;
}

export function destLabel(b: BackupTask, stores?: { id: string; name: string }[]) {
  switch (b.destType) {
    case "datastore": return tr("Repository {0}", stores?.find((d) => d.id === b.datastore)?.name ?? "?");
    case "local": return b.destPath;
    case "ssh": case "sftp": return `${b.user}@${b.host}:${b.destPath}`;
    case "s3": return tr("S3 {0}/{1}", b.s3Endpoint?.replace(/^https?:\/\//, ""), b.destPath);
    case "rest": return b.destPath;
    case "strataos": return tr("Vault of {0}", (b.vaultUrl ?? "").replace(/^https:\/\//, "").split(/[:/]/)[0]);
  }
}

export function HistoryModal({ b, onClose }: { b: Pick<BackupTask, "name" | "history">; onClose: () => void }) {
  return (
    <Modal open onClose={onClose} title={tr("History — {0}", b.name)} wide>
      {b.history.length === 0 ? <Empty icon={<History />} title={tr("Never run")} /> : (
        <div className="space-y-2">
          {b.history.map((h, i) => (
            <div key={i} className="flex items-start gap-3 rounded-xl bg-panel-2 px-4 py-3">
              <RunIcon status={h.status} size={17} />
              <div className="min-w-0"><div className="text-[13px] break-words">{(h.status === "success" && runSummary(h)) || srv(h.message)}</div>{h.detail && <TechnicalDetails text={h.detail} />}<div className="text-muted text-[11.5px]">{dateTime(h.started)} · {Math.max(1, Math.round(h.duration))} s{h.manual ? tr(" · manual") : ""}</div></div>
            </div>
          ))}
        </div>
      )}
    </Modal>
  );
}

/** The backup tasks (every kind, two-way syncs included), refreshed while open. */
export const useBackups = () => useQuery({ queryKey: ["backups"], queryFn: () => api.get<BackupTask[]>("/api/backups"), refetchInterval: 8000 });

/** The folders, datasets and USB disks a backup can use. */
export const useSources = () => useQuery({ queryKey: ["backup-sources"], queryFn: () => api.get<Sources>("/api/backups/sources") });

/** The volumes among the sources (where a repository, a vault or a system backup can go). */
export const volumesOf = (s?: Sources) => s?.folders.filter((f) => f.label.startsWith("Volume") || f.label.startsWith("ZFS")) ?? [];

/** The place a task copies to (or fetches from, for a pull), to group the
 *  tasks by device as the list shows them: a USB disk, this NAS, another NAS,
 *  a cloud storage, a repository. */
export type Target = { key: string; label: string; kind: "usb" | "local" | "nas" | "cloud" | "repository" | "vault" | "source" };

export function targetOf(b: BackupTask, stores?: { id: string; name: string }[], src?: Sources): Target {
  const hostOf = (u?: string) => (u ?? "").replace(/^[a-z]+:\/\//, "").split(/[:/]/)[0];
  if (b.sourceType) return { key: `from:${b.host}`, label: tr("From {0}", b.host ?? "?"), kind: "source" };
  switch (b.destType) {
    case "local": {
      if (b.kind === "zfs") return { key: "local", label: tr("This NAS"), kind: "local" };
      const disk = (src?.usb ?? []).find((d) => d.path && b.destPath.startsWith(d.path + "/"));
      if (disk) return { key: `usb:${disk.path}`, label: tr("USB disk {0}", disk.model || disk.name), kind: "usb" };
      const m = /^\/srv\/strata\/(usb-[^/]+)/.exec(b.destPath);
      if (m) return { key: `usb:${m[1]}`, label: tr("USB disk {0}", m[1].slice(4)), kind: "usb" };
      return { key: "local", label: tr("This NAS"), kind: "local" };
    }
    case "ssh": case "sftp": return { key: `nas:${b.host}`, label: tr("the other NAS {0}", b.host ?? "?"), kind: "nas" };
    case "s3": return { key: `s3:${hostOf(b.s3Endpoint)}`, label: tr("Cloud storage {0}", hostOf(b.s3Endpoint)), kind: "cloud" };
    case "rest": return { key: `rest:${hostOf(b.destPath)}`, label: tr("Cloud storage {0}", hostOf(b.destPath)), kind: "cloud" };
    case "strataos": return { key: `vault:${hostOf(b.vaultUrl)}`, label: tr("Vault of {0}", hostOf(b.vaultUrl)), kind: "vault" };
    case "datastore": return { key: `ds:${b.datastore}`, label: tr("Repository {0}", stores?.find((d) => d.id === b.datastore)?.name ?? "?"), kind: "repository" };
  }
  return { key: "other", label: tr("Other"), kind: "local" };
}

/** Tasks grouped by target, in the order the targets first appear. */
export function byTarget(list: BackupTask[], stores?: { id: string; name: string }[], src?: Sources) {
  const groups = new Map<string, { target: Target; tasks: BackupTask[] }>();
  for (const b of list) {
    const t = targetOf(b, stores, src);
    const g = groups.get(t.key) ?? { target: t, tasks: [] };
    g.tasks.push(b);
    groups.set(t.key, g);
  }
  return [...groups.values()];
}

/** The state of a group of tasks: the worst last run. */
export function groupState(tasks: BackupTask[]): "failed" | "running" | "ok" | "never" {
  if (tasks.some((t) => t.history[0]?.status === "failed")) return "failed";
  if (tasks.some((t) => t.running)) return "running";
  if (tasks.some((t) => t.history.length)) return "ok";
  return "never";
}
