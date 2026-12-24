// "This computer": back up its folders to the NAS in one click, restore
// from any date, import the photos of a phone or a camera. The work is done
// by the sync engine (desktop/internal/backup, internal/agent/backups.go,
// volumes.go); this page shows it and asks.
import { useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { open } from "@tauri-apps/plugin-dialog";
import { ArrowLeft, Camera, CheckCircle2, ChevronRight, Clock, FileIcon, Folder, FolderPlus, History, Loader2, Lock, Pause, Play, RotateCcw, ShieldCheck, Trash2, UploadCloud } from "lucide-react";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, Modal, Notice, Progress, Select, Spinner, Switch, useUI } from "@nas/components/ui";
import { ago, bytes, cx, dateTime } from "@nas/lib/format";
import { agent } from "../lib/agent";
import { rootClient, useApp } from "../lib/state";
import { t } from "../lib/i18n";
import { PageHeader, Section } from "../components/kit";
import { RemoteFolderPicker } from "../components/RemoteFolderPicker";
import type { PageProps } from "../lib/nav";
import type { BackupConfig, BackupItem, BackupSource, BackupVersion, BackupView, Volume } from "../lib/types";

const enc = encodeURIComponent;
const errText = (e: unknown) => String((e as Error)?.message ?? e);

export function useBackup(account: string) {
  return useQuery({
    queryKey: ["backup", account],
    queryFn: () => agent.get<BackupView>(`/v1/accounts/${enc(account)}/backup`),
    enabled: !!account,
    refetchInterval: (q) => (q.state.data?.status.running ? 1500 : 30_000),
  }, rootClient);
}

/** One line about the backup: running, waiting, failed, last one. */
export function backupLine(v: BackupView | undefined): string {
  if (!v?.config.enabled) return "";
  const s = v.status;
  if (s.running) return s.pending ? t("Backing up: {0} of {1} files", s.done, s.pending) : t("Backing up…");
  if (s.waiting === "paused") return t("Backup paused");
  if (s.waiting === "battery") return t("Backup waits for the power cable");
  if (s.waiting === "window") return s.nextRun ? t("Backup waits for its hours (from {0})", hhmm(s.nextRun)) : t("Backup waits for its hours");
  if (s.waiting === "nodest") return t("Backup waits for a folder on the NAS");
  if (s.error) return t("Last backup failed");
  return s.lastOk ? t("Last backup: {0}", ago(s.lastOk)) : t("Backup not done yet");
}

const hhmm = (d: string) => new Date(d).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
const hour = (h: number) => `${String(h).padStart(2, "0")}:00`;

export function ComputerPage({ params }: PageProps) {
  const { accountId } = useApp();
  const q = useBackup(accountId);
  const [restoring, setRestoring] = useState(false);
  if (q.isLoading) return <Spinner />;
  const v = q.data;
  return (
    <>
      <PageHeader title={t("This computer")} subtitle={t("Its folders kept safe on the NAS, its photos sent there.")} />
      <ErrorBox error={q.error} />
      {v && (restoring ? <Restore v={v} onBack={() => setRestoring(false)} /> : <BackupCard v={v} onRestore={() => setRestoring(true)} />)}
      {!restoring && <Cameras highlight={params.volume} />}
    </>
  );
}

function useSave(account: string) {
  const { toast } = useUI();
  const [busy, setBusy] = useState(false);
  const save = async (body: Record<string, unknown>, ok?: string) => {
    setBusy(true);
    try {
      await agent.put(`/v1/accounts/${enc(account)}/backup`, body);
      if (ok) toast(ok);
      await rootClient.invalidateQueries({ queryKey: ["backup", account] });
      return true;
    } catch (e) {
      toast(errText(e), "error");
      return false;
    } finally {
      setBusy(false);
    }
  };
  return { save, busy };
}

const baseName = (p: string) => p.split(/[\\/]/).filter(Boolean).pop() ?? p;

/** No private shared folder to back up to: create one (administrators) or
 * ask for one, or choose any folder (with the warning when others read it). */
function DestCard({ computer, onChoose }: { computer: string; onChoose: () => void }) {
  const { accountId, isAdmin } = useApp();
  const { toast } = useUI();
  const [busy, setBusy] = useState(false);
  const create = async () => {
    setBusy(true);
    try {
      const r = await agent.post<{ name: string; dest: string }>(`/v1/accounts/${enc(accountId)}/backup/private-folder`, {});
      toast(t("Private folder {0} created: the backup goes to {1}", r.name, r.dest));
      await rootClient.invalidateQueries({ queryKey: ["backup", accountId] });
    } catch (e) {
      toast(errText(e), "error");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Card className="mt-4 border-accent/40">
      <div className="flex flex-wrap items-start gap-4">
        <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl bg-accent-soft text-accent"><Lock size={20} /></div>
        <div className="min-w-[240px] flex-1">
          <div className="text-[15px] font-semibold">{t("Choose where your backups go")}</div>
          <p className="mt-1 text-[13px] text-muted">
            {isAdmin
              ? t("None of your shared folders is private yet. Create one for the backups of your computers: other accounts (except administrators) cannot read it. This computer goes to Backups/{0} in it.", computer)
              : t("None of your shared folders is private yet. Ask the administrator of the NAS for a shared folder of your own, that other accounts (except administrators) cannot read, then choose it here.")}
          </p>
          <div className="mt-3 flex flex-wrap gap-2">
            {isAdmin && <Button variant="primary" icon={<Lock size={14} />} loading={busy} onClick={() => void create()}>{t("Create a private folder for my backups")}</Button>}
            <Button icon={<Folder size={14} />} onClick={onChoose}>{t("Choose a folder…")}</Button>
          </div>
        </div>
      </div>
    </Card>
  );
}

function BackupCard({ v, onRestore }: { v: BackupView; onRestore: () => void }) {
  const { accountId, state } = useApp();
  const { save, busy } = useSave(accountId);
  const { toast } = useUI();
  const [dest, setDest] = useState<string | null>(null);
  const c = v.config;
  const e: BackupConfig = v.effective ?? c;
  const pol = c.policy;
  const locked = !!pol?.locked;
  const s = v.status;
  const on = !!e.enabled;
  const folders = on ? v.folders.map((f) => f.local) : (v.folders.length ? v.folders.map((f) => f.local) : v.suggested);
  const names = folders.map(baseName);
  const run = async () => {
    try {
      await agent.post(`/v1/accounts/${enc(accountId)}/backup/run`, {});
    } catch (e) {
      toast(errText(e), "error");
    }
  };
  const start = async () => {
    if (await save({ enabled: true, dest: c.dest, folders, paused: false }, t("Backup turned on"))) void run();
  };
  const addFolder = async () => {
    const d = await open({ directory: true, title: t("Add a folder"), defaultPath: state?.home });
    if (typeof d === "string") await save({ folders: [...folders, d] });
  };
  const pct = s.pending ? (s.done / s.pending) * 100 : 0;
  return (
    <>
      <div className={cx("hero-card card overflow-hidden p-0", on && "hero-on")}>
        <div className="flex flex-wrap items-center gap-4 p-5">
          <div className={cx("tile-icon tile-backup flex h-14 w-14 shrink-0 items-center justify-center rounded-2xl text-white")}>
            {s.running ? <Loader2 className="animate-spin" size={26} /> : on && !s.error ? <ShieldCheck size={26} /> : <UploadCloud size={26} />}
          </div>
          <div className="min-w-[240px] flex-1">
            {on ? (
              <>
                <div className="text-[17px] font-semibold">{backupLine(v)}</div>
                <div className="text-[12.5px] text-muted">
                  {s.files > 0 && t("{0} files, {1} on the NAS", s.files, bytes(s.bytes))}
                  {s.nextRun && !s.running && !s.waiting ? ` · ${t("next one at {0}", new Date(s.nextRun).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }))}` : ""}
                </div>
              </>
            ) : (
              <>
                <div className="text-[17px] font-semibold">{names.length ? t("Back up my {0} to the NAS", listNames(names)) : t("Back up this computer to the NAS")}</div>
                <div className="text-[12.5px] text-muted">{t("Every hour, one way: nothing is deleted on the NAS when you delete here, and earlier versions are kept {0} days.", e.keepDays || 30)}</div>
              </>
            )}
          </div>
          {on ? (
            <div className="flex flex-wrap gap-2">
              <Button icon={<RotateCcw size={14} />} onClick={onRestore}>{t("Restore")}</Button>
              {!locked && <Button icon={c.paused ? <Play size={14} /> : <Pause size={14} />} loading={busy} onClick={() => void save({ paused: !c.paused })}>{c.paused ? t("Resume") : t("Pause")}</Button>}
              <Button variant="primary" icon={<UploadCloud size={14} />} disabled={s.running || e.paused} onClick={() => void run()}>{t("Back up now")}</Button>
            </div>
          ) : (
            <Button variant="primary" size="md" loading={busy} disabled={!folders.length || !c.dest} icon={<ShieldCheck size={15} />} onClick={() => void start()}>{t("Back up now")}</Button>
          )}
        </div>
        {s.running && s.pending > 0 && (
          <div className="border-t border-line px-5 py-3">
            <Progress value={pct} />
            {s.current && <div className="mono mt-1.5 truncate text-[11.5px] text-muted">{s.current}</div>}
          </div>
        )}
        {s.error && !s.running && <div className="border-t border-line px-5 py-3"><Notice tone="warn">{s.error}</Notice></div>}
        {s.failed && s.failed.length > 0 && !s.running && (
          <div className="border-t border-line px-5 py-3 text-[12px] text-muted">
            <div className="mb-1 font-medium text-warn">{t("{0} files were not backed up:", s.failed.length)}</div>
            {s.failed.slice(0, 5).map((f) => <div key={f} className="mono truncate">{f}</div>)}
            {!!s.inUse && <div className="mt-1">{t("Files open in another program (a mailbox, a database) are tried again at the next backup: close the program to back them up.")}</div>}
          </div>
        )}
        {!!s.cloud && !s.running && (
          <div className="border-t border-line px-5 py-3 text-[12px] text-muted">{t("{0} files are only in the cloud (OneDrive or iCloud) and not on this computer: they are left out. Keep them on this computer to back them up.", s.cloud)}</div>
        )}
      </div>

      {pol && (
        <Card className="mt-4">
          <div className="flex items-start gap-3 text-[13px]">
            <ShieldCheck size={18} className="mt-0.5 shrink-0 text-accent" />
            <div>
              <div className="font-medium">{t("Backup plan of the NAS: {0}", pol.name)}</div>
              <div className="text-muted">{locked
                ? t("An administrator of the NAS chose what this computer backs up, when and for how long. The backup cannot be paused or turned off here; you can add folders and restore.")
                : t("An administrator of the NAS chose what this computer backs up, when and for how long. You can add folders, pause the backup and restore.")}</div>
            </div>
          </div>
        </Card>
      )}

      {!c.dest && <DestCard computer={v.computer} onChoose={() => setDest("")} />}

      <Section title={t("Folders")} actions={<Button size="sm" icon={<FolderPlus size={14} />} onClick={() => void addFolder()}>{t("Add a folder")}</Button>}>
        <Card pad={false} className="divide-y divide-line">
          {folders.length === 0 && <div className="p-4 text-[13px] text-muted">{t("Add the folders to back up.")}</div>}
          {folders.map((f) => {
            const fx = v.folders.find((x) => x.local === f);
            const missing = fx?.missing;
            return (
              <div key={f} className="flex items-center gap-3 px-4 py-2.5">
                <Folder size={18} className="shrink-0 text-[#FF9500]" />
                <div className="min-w-0 flex-1">
                  <div className="text-[13px] font-medium">{baseName(f)}</div>
                  <div className="mono truncate text-[11.5px] text-muted">{f}</div>
                </div>
                {missing && <Badge tone="warn">{t("Not found")}</Badge>}
                {fx?.policy && <Badge tone="accent">{t("Plan")}</Badge>}
                <Button size="sm" variant="ghost" icon={<Trash2 size={13} />} title={t("Remove")} disabled={busy || (locked && !!fx?.policy)}
                  onClick={() => void save({ folders: folders.filter((x) => x !== f) }, on ? t("The copies already on the NAS stay there.") : undefined)} />
              </div>
            );
          })}
        </Card>
      </Section>

      <Section title={t("On the NAS")}>
        <Card>
          <div className="flex flex-wrap items-center gap-3">
            <div className="min-w-0 flex-1">
              <div className="mono truncate text-[13px]">{c.dest || "—"}</div>
              <div className="text-[12px] text-muted">{v.share ? t("Shared folder {0}", v.share) : t("Choose where the backup goes.")}</div>
            </div>
            {!(locked && c.dest) && <Button size="sm" onClick={() => setDest(c.dest ?? "")}>{t("Change")}</Button>}
          </div>
          {v.shared && <div className="mt-3"><Notice tone="warn">{t("Other accounts of the NAS may read this shared folder. If the backup is private, choose a folder that other accounts (except administrators) cannot read.")}</Notice></div>}
          <div className="mt-4 grid gap-4 sm:grid-cols-2">
            <Field label={t("Keep earlier versions and deleted files")}>
              <Select value={e.keepDays || 30} disabled={!!pol} onChange={(x) => void save({ keepDays: +x.target.value })}>
                {[...new Set([7, 30, 90, 365, e.keepDays || 30])].sort((a, b) => a - b).map((d) => <option key={d} value={d}>{t("{0} days", d)}</option>)}
              </Select>
            </Field>
            <Field label={t("How often")}>
              <Select value={e.everyMin || 60} disabled={!!pol} onChange={(x) => void save({ everyMin: +x.target.value })}>
                <option value={15}>{t("Every 15 minutes")}</option>
                <option value={60}>{t("Every hour")}</option>
                <option value={360}>{t("Every 6 hours")}</option>
                <option value={1440}>{t("Once a day")}</option>
              </Select>
            </Field>
          </div>
          <div className="mt-4 space-y-3">
            <Switch checked={!!e.onBattery} disabled={!!pol} onChange={(x) => void save({ onBattery: x })} label={t("Also back up on battery")} hint={t("Off: a laptop waits for its power cable.")} />
            {on && <Switch checked={on} disabled={locked} onChange={(x) => void save({ enabled: x })} label={t("Back up this computer")} hint={t("Turning it off keeps the copies on the NAS.")} />}
          </div>
          <MoreSettings c={c} e={e} planned={!!pol} busy={busy} save={save} />
        </Card>
      </Section>

      <Modal open={dest !== null} onClose={() => setDest(null)} title={t("Where the backup goes")}
        footer={<><Button onClick={() => setDest(null)}>{t("Cancel")}</Button><Button variant="primary" disabled={!dest} loading={busy} onClick={async () => { if (await save({ dest })) setDest(null); }}>{t("Choose")}</Button></>}>
        <p className="mb-3 text-[13px] text-muted">{t("A folder named after this computer ({0}) is best: each computer keeps its own.", v.computer)}</p>
        <RemoteFolderPicker account={accountId} value={dest ?? ""} onChange={setDest} />
        {dest && <div className="mono mt-2 text-[12px] text-muted">{dest}</div>}
      </Modal>
    </>
  );
}

/** Backup hours, versions per file and files left out (folded: most
 * people never need them). */
function MoreSettings({ c, e, planned, busy, save }: { c: BackupConfig; e: BackupConfig; planned: boolean; busy: boolean; save: (b: Record<string, unknown>, ok?: string) => Promise<boolean> }) {
  const windowed = (e.fromHour ?? 0) !== (e.toHour ?? 0);
  const [excl, setExcl] = useState((c.exclude ?? []).join("\n"));
  useEffect(() => setExcl((c.exclude ?? []).join("\n")), [c.exclude]);
  const planEx = (c.policy?.exclude ?? []);
  const lines = excl.split("\n").map((x) => x.trim()).filter(Boolean);
  return (
    <details className="mt-4 rounded-xl border border-line px-3 py-2">
      <summary className="cursor-pointer text-[13px] font-medium">{t("More settings")}</summary>
      <div className="mt-3 space-y-4">
        <div className="space-y-2">
          <Switch checked={windowed} disabled={planned} onChange={(on) => void save(on ? { fromHour: 20, toHour: 7 } : { fromHour: 0, toHour: 0 })}
            label={t("Only at some hours")} hint={t("Backups start in this window only, for example at night. “Back up now” works at any time.")} />
          {windowed && (
            <div className="flex flex-wrap items-center gap-2 pl-12 text-[13px]">
              {t("From")}
              <Select aria-label={t("From")} className="!w-28" disabled={planned} value={e.fromHour ?? 0} onChange={(x) => void save({ fromHour: +x.target.value })}>{Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{hour(h)}</option>)}</Select>
              {t("to")}
              <Select aria-label={t("to")} className="!w-28" disabled={planned} value={e.toHour ?? 0} onChange={(x) => void save({ toHour: +x.target.value })}>{Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{hour(h)}</option>)}</Select>
            </div>
          )}
        </div>
        <Field label={t("Versions kept per file")}>
          <Select value={e.keepVersions ?? 0} disabled={planned} onChange={(x) => void save({ keepVersions: +x.target.value })}>
            <option value={0}>{t("No limit (only the days above)")}</option>
            {[...new Set([3, 5, 10, 30, 100, ...(e.keepVersions ? [e.keepVersions] : [])])].sort((a, b) => a - b).map((n) => <option key={n} value={n}>{t("At most {0} versions", n)}</option>)}
          </Select>
        </Field>
        <Field label={t("Leave out")} hint={t("One per line: a name (*.iso, node_modules) or a path inside a backed-up folder (Projects/*/build). Files left out stay in the earlier versions on the NAS until their time.")}>
          {planEx.length > 0 && <div className="mono mb-1.5 text-[12px] text-muted">{t("From the plan: {0}", planEx.join(", "))}</div>}
          <textarea className="input mono min-h-[64px] w-full text-[12.5px]" value={excl} onChange={(x) => setExcl(x.target.value)} />
          <div className="mt-2 flex justify-end">
            <Button size="sm" disabled={busy || lines.join("\n") === (c.exclude ?? []).join("\n")} onClick={() => void save({ exclude: lines }, t("Saved"))}>{t("Save")}</Button>
          </div>
        </Field>
      </div>
    </details>
  );
}

function listNames(n: string[]) {
  if (n.length === 1) return n[0];
  return t("{0} and {1}", n.slice(0, -1).join(", "), n[n.length - 1]);
}

type Browse = { moments: string[]; files: BackupItem[]; dirs: { name: string; files: number }[]; folders?: string[] };
type Conflict = { conflicts: number; examples: string[]; files: number };

/** Restore: a folder of the backup as it was at a date. */
function Restore({ v, onBack }: { v: BackupView; onBack: () => void }) {
  const { accountId } = useApp();
  const { toast } = useUI();
  // source "": this computer's backup; else another computer's (its NAS
  // folder), whose folders are known by name.
  const [source, setSource] = useState("");
  const sources = useQuery({ queryKey: ["backup-sources", accountId], queryFn: () => agent.get<BackupSource[]>(`/v1/accounts/${enc(accountId)}/backup/sources`) });
  const others = (sources.data ?? []).filter((x) => !x.current);
  const [folder, setFolder] = useState(v.folders[0]?.id ?? "");
  const [at, setAt] = useState("");
  const [dir, setDir] = useState("");
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [ask, setAsk] = useState<{ body: Record<string, unknown>; c: Conflict } | null>(null);
  const [versions, setVersions] = useState<BackupItem | null>(null);
  const [busy, setBusy] = useState(false);
  const base = `/v1/accounts/${enc(accountId)}/backup`;
  const q = useQuery({
    queryKey: ["backup-browse", accountId, source, folder, at, dir],
    queryFn: () => agent.get<Browse>(`${base}/browse?source=${enc(source)}&folder=${enc(folder)}&at=${enc(at)}&path=${enc(dir)}`),
    enabled: !!folder || !!source,
  });
  useEffect(() => setPicked(new Set()), [source, folder, at, dir]);
  const d = q.data;
  useEffect(() => {
    if (source && !folder && d?.folders?.length) setFolder(d.folders[0]);
  }, [source, folder, d]);
  const pickSource = (s: string) => {
    setSource(s);
    setFolder(s ? "" : v.folders[0]?.id ?? "");
    setDir("");
    setAt("");
  };
  const days = useMemo(() => {
    // The moments of the history, newest first, one entry per run.
    return (d?.moments ?? []).slice().sort().reverse();
  }, [d]);
  const f = source ? { id: folder, name: folder } : v.folders.find((x) => x.id === folder);
  const folderOptions = source ? (d?.folders ?? (folder ? [folder] : [])).map((n) => ({ id: n, name: n })) : v.folders;
  const sourceName = others.find((x) => x.dest === source)?.name ?? "";
  const go = async (body: Record<string, unknown>) => {
    setBusy(true);
    try {
      const r = await agent.post<Partial<Conflict> & { transfer?: string; files?: number }>(`${base}/restore`, body);
      if (r.conflicts) {
        setAsk({ body, c: r as Conflict });
        return;
      }
      setAsk(null);
      toast(t("Restoring {0} files: see Transfers.", r.files ?? 0));
    } catch (e) {
      toast(errText(e), "error");
    } finally {
      setBusy(false);
    }
  };
  const restore = async (to: "here" | "elsewhere", paths: string[]) => {
    let dest = "";
    if (to === "elsewhere") {
      const p = await open({ directory: true, title: t("Restore to") });
      if (typeof p !== "string") return;
      dest = p;
    }
    await go({ source, folder, at, paths, to: dest, ifExists: "ask" });
  };
  const sel = [...picked];
  const rel = (name: string) => (dir ? `${dir}/${name}` : name);
  return (
    <>
      <Button variant="ghost" size="sm" icon={<ArrowLeft size={14} />} onClick={onBack}>{t("Back")}</Button>
      <Card className="mt-3">
        {others.length > 0 && (
          <div className="mb-3">
            <Field label={t("Files of")}>
              <Select value={source} onChange={(e) => pickSource(e.target.value)}>
                <option value="">{t("This computer ({0})", v.computer)}</option>
                {others.map((x) => <option key={x.dest} value={x.dest}>{t("The backup of {0}", x.name)}</option>)}
              </Select>
            </Field>
            {source && <p className="mt-2 text-[12.5px] text-muted">{t("Getting the files of {0} on this computer: “Restore” puts each folder in the folder of the same name here (Documents in Documents…), the others in “Restored from {0}” in your home folder. Nothing is overwritten unless you say so.", sourceName)}</p>}
          </div>
        )}
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t("Folder")}>
            <Select value={folder} onChange={(e) => { setFolder(e.target.value); setDir(""); }}>
              {folderOptions.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
            </Select>
          </Field>
          <Field label={t("As it was on")}>
            <Select value={at} onChange={(e) => setAt(e.target.value)}>
              <option value="">{t("Latest copies (with deleted files)")}</option>
              {days.map((m) => <option key={m} value={m}>{dateTime(m)}</option>)}
            </Select>
          </Field>
        </div>
      </Card>
      <div className="mt-4 flex flex-wrap items-center gap-1 text-[13px]">
        <button className="font-medium text-accent hover:underline" onClick={() => setDir("")}>{f?.name}</button>
        {dir.split("/").filter(Boolean).map((p, i, all) => (
          <span key={i} className="flex items-center gap-1"><ChevronRight size={13} className="text-muted" />
            <button className="hover:underline" onClick={() => setDir(all.slice(0, i + 1).join("/"))}>{p}</button></span>
        ))}
        <div className="ml-auto flex gap-2">
          <Button size="sm" disabled={busy} onClick={() => void restore("elsewhere", sel.length ? sel : dir ? [dir] : [])}>{t("Restore to…")}</Button>
          <Button size="sm" variant="primary" loading={busy} icon={<RotateCcw size={13} />} onClick={() => void restore("here", sel.length ? sel : dir ? [dir] : [])}>
            {sel.length ? t("Restore {0} items", sel.length) : t("Restore all")}
          </Button>
        </div>
      </div>
      <ErrorBox error={q.error} />
      {q.isLoading ? <Spinner /> : d && (
        <Card pad={false} className="mt-3 divide-y divide-line">
          {!d.dirs.length && !d.files.length && <Empty icon={<History />} title={t("Nothing here at that date")} />}
          {d.dirs.sort((a, b) => a.name.localeCompare(b.name)).map((x) => (
            <div key={x.name} className="flex items-center gap-3 px-4 py-2">
              <Checkbox checked={picked.has(rel(x.name))} onChange={(c) => setPicked((s) => { const n = new Set(s); if (c) n.add(rel(x.name)); else n.delete(rel(x.name)); return n; })} />
              <button className="flex min-w-0 flex-1 items-center gap-2 text-left" onClick={() => setDir(rel(x.name))}>
                <Folder size={16} className="shrink-0 text-[#FF9500]" /><span className="truncate text-[13px]">{x.name}</span>
                <span className="text-[12px] text-muted">{t("{0} files", x.files)}</span>
              </button>
            </div>
          ))}
          {d.files.sort((a, b) => a.rel.localeCompare(b.rel)).map((x) => {
            const name = baseName(x.rel);
            return (
              <div key={x.rel} className="flex items-center gap-3 px-4 py-2">
                <Checkbox checked={picked.has(x.rel)} onChange={(c) => setPicked((s) => { const n = new Set(s); if (c) n.add(x.rel); else n.delete(x.rel); return n; })} />
                <FileIcon size={16} className="shrink-0 text-muted" />
                <span className={cx("min-w-0 flex-1 truncate text-[13px]", x.deleted && "text-muted line-through")}>{name}</span>
                {x.deleted && <Badge tone="warn">{t("Deleted here")}</Badge>}
                {x.earlier && <Badge tone="accent">{t("Earlier version")}</Badge>}
                <span className="hidden w-36 text-right text-[12px] text-muted sm:block">{dateTime(x.mtime)}</span>
                <span className="w-16 text-right text-[12px] tabular-nums text-muted">{bytes(x.size)}</span>
                <Button size="sm" variant="ghost" icon={<Clock size={13} />} title={t("Versions")} onClick={() => setVersions(x)} />
              </div>
            );
          })}
        </Card>
      )}
      <Modal open={!!ask} onClose={() => setAsk(null)} title={t("Some files are already on this computer")}
        footer={<>
          <Button onClick={() => setAsk(null)}>{t("Cancel")}</Button>
          <Button loading={busy} onClick={() => ask && void go({ ...ask.body, ifExists: "keep" })}>{t("Keep both")}</Button>
          <Button variant="danger" loading={busy} onClick={() => ask && void go({ ...ask.body, ifExists: "replace" })}>{t("Replace them")}</Button>
        </>}>
        {ask && (
          <div className="space-y-2 text-[13px]">
            <p>{t("{0} of the {1} files to restore exist here. Keep both (the restored copy gets the date in its name) or replace them?", ask.c.conflicts, ask.c.files)}</p>
            <div className="mono rounded-lg bg-panel-2 p-2 text-[11.5px] text-muted">{ask.c.examples.map((e) => <div key={e} className="truncate">{e}</div>)}</div>
          </div>
        )}
      </Modal>
      <Versions item={versions} folder={folder} source={source} onClose={() => setVersions(null)} onRestore={(nas, to) => void go({ source, folder, paths: [versions!.rel], version: nas, to, ifExists: "ask" })} />
    </>
  );
}

function Versions({ item, folder, source, onClose, onRestore }: { item: BackupItem | null; folder: string; source: string; onClose: () => void; onRestore: (nas: string, to: string) => void }) {
  const { accountId } = useApp();
  const q = useQuery({
    queryKey: ["backup-versions", accountId, source, folder, item?.rel],
    queryFn: () => agent.get<BackupVersion[]>(`/v1/accounts/${enc(accountId)}/backup/versions?source=${enc(source)}&folder=${enc(folder)}&rel=${enc(item!.rel)}`),
    enabled: !!item,
  });
  return (
    <Modal open={!!item} onClose={onClose} title={item ? baseName(item.rel) : ""}>
      {q.isLoading ? <Spinner /> : (
        <div className="divide-y divide-line">
          {(q.data ?? []).map((x, i) => (
            <div key={x.nas} className="flex items-center gap-3 py-2 text-[13px]">
              <div className="min-w-0 flex-1">
                <div>{i === 0 && !x.until ? t("Latest copy") : x.deleted ? t("Deleted on {0}", dateTime(x.until!)) : t("Until {0}", dateTime(x.until!))}</div>
                <div className="text-[12px] text-muted">{t("Modified {0}", dateTime(x.mtime))} · {bytes(x.size)}</div>
              </div>
              <Button size="sm" onClick={async () => {
                const p = await open({ directory: true, title: t("Restore to") });
                if (typeof p === "string") onRestore(x.nas, p);
              }}>{t("Restore to…")}</Button>
              <Button size="sm" variant="primary" onClick={() => onRestore(x.nas, "")}>{t("Restore")}</Button>
            </div>
          ))}
        </div>
      )}
    </Modal>
  );
}

/** Phones, cameras and memory cards plugged in (a DCIM folder). */
function Cameras({ highlight }: { highlight?: string }) {
  const { accountId } = useApp();
  const vols = useQuery({ queryKey: ["volumes"], queryFn: () => agent.get<Volume[]>("/v1/volumes"), refetchInterval: 5000 });
  const dest = useQuery({ queryKey: ["photodest", accountId], queryFn: () => agent.get<{ dest: string }>(`/v1/accounts/${enc(accountId)}/photodest`) });
  const [pick, setPick] = useState<string | null>(null);
  const qc = useQueryClient();
  const { toast } = useUI();
  return (
    <Section title={t("Photos from a phone or a camera")}>
      <Card>
        <p className="text-[13px] text-muted">{t("Plug a phone, a camera or a memory card: the app offers to send its photos and videos to the NAS, sorted by year and month, without the ones already there.")}</p>
        <div className="mt-3 flex flex-wrap items-center gap-3 text-[13px]">
          <span className="text-muted">{t("They go to")}</span>
          <span className="mono">{dest.data?.dest || "—"}</span>
          <Button size="sm" variant="ghost" onClick={() => setPick(dest.data?.dest ?? "")}>{t("Change")}</Button>
        </div>
        {(vols.data ?? []).length > 0 && (
          <div className="mt-4 space-y-2">
            {vols.data!.map((x) => <VolumeRow key={x.id} v={x} highlight={x.id === highlight} />)}
          </div>
        )}
      </Card>
      <Modal open={pick !== null} onClose={() => setPick(null)} title={t("Where photos go")}
        footer={<><Button onClick={() => setPick(null)}>{t("Cancel")}</Button><Button variant="primary" disabled={!pick} onClick={async () => {
          try {
            await agent.put(`/v1/accounts/${enc(accountId)}/photodest`, { dest: pick });
            setPick(null);
            void qc.invalidateQueries({ queryKey: ["photodest", accountId] });
          } catch (e) {
            toast(errText(e), "error");
          }
        }}>{t("Choose")}</Button></>}>
        <RemoteFolderPicker account={accountId} value={pick ?? ""} onChange={setPick} />
      </Modal>
    </Section>
  );
}

function VolumeRow({ v, highlight }: { v: Volume; highlight?: boolean }) {
  const { accountId } = useApp();
  const { toast } = useUI();
  const qc = useQueryClient();
  const [always, setAlways] = useState(v.decision === "always");
  const importNow = async () => {
    try {
      await agent.post(`/v1/volumes/${enc(v.id)}/import`, { account: accountId, remember: always ? "always" : "" });
      toast(t("Importing the photos of {0}: see Transfers.", v.name));
      void qc.invalidateQueries({ queryKey: ["volumes"] });
    } catch (e) {
      toast(errText(e), "error");
    }
  };
  return (
    <div className={cx("flex flex-wrap items-center gap-3 rounded-xl border border-line px-3 py-2.5", highlight && "border-accent bg-accent-soft")}>
      <div className="tile-icon tile-photos flex h-10 w-10 items-center justify-center rounded-xl text-white"><Camera size={18} /></div>
      <div className="min-w-0 flex-1">
        <div className="text-[13.5px] font-medium">{v.name}</div>
        <div className="text-[12px] text-muted">{t("{0} photos and videos", v.media)}{v.imported ? ` · ${t("{0} imported before", v.imported)}` : ""}</div>
      </div>
      {v.importing ? <Badge tone="accent"><Loader2 size={12} className="animate-spin" /> {t("Importing")}</Badge> : (
        <>
          <Checkbox checked={always} onChange={setAlways} label={t("Every time it is plugged in")} />
          <Button variant="primary" size="sm" icon={<UploadCloud size={14} />} onClick={() => void importNow()}>{t("Import the photos to the NAS")}</Button>
        </>
      )}
      {v.decision === "never" && <Badge>{t("Not offered")}</Badge>}
    </div>
  );
}

/** The question when a camera is plugged (once per device). */
export function VolumePrompt({ vol, onClose }: { vol: { id: string; name: string } | null; onClose: () => void }) {
  const { accountId } = useApp();
  const { toast } = useUI();
  const [busy, setBusy] = useState(false);
  const act = async (remember: "" | "always" | "never") => {
    if (!vol) return;
    setBusy(true);
    try {
      await agent.post(`/v1/volumes/${enc(vol.id)}/import`, { account: accountId, remember });
      if (remember !== "never") toast(t("Importing the photos of {0}: see Transfers.", vol.name));
      onClose();
    } catch (e) {
      toast(errText(e), "error");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal open={!!vol} onClose={onClose} title={t("Photos found on {0}", vol?.name ?? "")}
      footer={<>
        <Button variant="ghost" disabled={busy} onClick={() => void act("never")}>{t("Never for this device")}</Button>
        <Button disabled={busy} onClick={() => void act("always")}>{t("Always for this device")}</Button>
        <Button variant="primary" loading={busy} icon={<CheckCircle2 size={14} />} onClick={() => void act("")}>{t("Import the photos to the NAS")}</Button>
      </>}>
      <div className="flex items-start gap-3 text-[13px]">
        <div className="tile-icon tile-photos flex h-11 w-11 shrink-0 items-center justify-center rounded-xl text-white"><Camera size={20} /></div>
        <p>{t("Send its photos and videos to the NAS, sorted by year and month? Photos already on the NAS are skipped, nothing is deleted from the device.")}</p>
      </div>
    </Modal>
  );
}
