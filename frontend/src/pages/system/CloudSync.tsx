import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowDownToLine, ArrowLeftRight, ArrowUpFromLine, ChevronRight, CloudCog, Edit3, Folder, History, Lock, Play, Plug, Plus, RefreshCcw, Trash2 } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { ScheduleRun } from "../../lib/types";
import { ago, cx, dateTime } from "../../lib/format";
import { Badge, Button, Card, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, useUI } from "../../components/ui";
import { ScheduleEditor, describeCron, fromCron, toCron, type Plan } from "./Schedules";
import { HistoryModal } from "../backup/shared";
import { RunIcon, runTone, StopJobButton } from "../../components/StopJob";
import { FolderPicker } from "../../components/FolderPicker";
import { tr, srv } from "../../lib/i18n";
import { certChanged, TLSTrustField, trustOf, type TLSTrust } from "../../components/TLSTrust";

type ProviderField = { key: string; label: string; secret?: boolean; required?: boolean; options?: string[]; hint?: string };
type Provider = { id: string; label: string; fields: ProviderField[]; authorize?: string; bucket?: boolean };
type Task = {
  id: string; name: string; provider: string; params: Record<string, string>; secrets: Record<string, string>;
  localPath: string; remotePath: string; direction: "upload" | "download" | "bisync"; mirror: boolean;
  encrypted?: boolean;
  excludes?: string[]; bwLimit?: string; cron: string; enabled: boolean; synced?: boolean;
  history: ScheduleRun[]; nextRun?: string | null; running?: boolean; jobId?: string;
} & TLSTrust;
type Data = { installed: boolean; tasks: Task[]; providers: Provider[] };
type Sources = { folders: { path: string; label: string }[] };

const directions = {
  upload: { label: tr("Uploading to the cloud"), sub: tr("The NAS is the source of truth"), icon: <ArrowUpFromLine size={18} /> },
  download: { label: tr("Download from the cloud"), sub: tr("The cloud is the source of truth"), icon: <ArrowDownToLine size={18} /> },
  bisync: { label: tr("Bidirectional (beta)"), sub: tr("Changes on both sides are propagated"), icon: <ArrowLeftRight size={18} /> },
};

// A password a human can read out loud and write down in a safe place.
const genPass = () => {
  const a = "ABCDEFGHJKMNPQRSTUVWXYZ23456789";
  const rnd = crypto.getRandomValues(new Uint8Array(21));
  return Array.from({ length: 3 }, (_, g) => Array.from(rnd.slice(g * 7, g * 7 + 7), (n) => a[n % a.length]).join("")).join("-");
};

const blank = (p: Provider): Task => ({ id: "", name: "", provider: p.id, params: Object.fromEntries(p.fields.filter((f) => f.options).map((f) => [f.key, f.options![0]])), secrets: {}, localPath: "", remotePath: "", direction: "upload", mirror: false, cron: "0 */6 * * *", enabled: true, history: [] });

function RemoteBrowser({ task, onPick, onClose }: { task: Task; onPick: (p: string) => void; onClose: () => void }) {
  const [path, setPath] = useState(task.remotePath);
  const { data, isLoading, error } = useQuery({ queryKey: ["cloud-browse", task.provider, path], queryFn: () => api.post<string[]>(`/api/cloudsync/browse${q({ path })}`, task), retry: false });
  const parts = path.split("/").filter(Boolean);
  return (
    <Modal open onClose={onClose} title={tr("Choose the remote folder")} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" onClick={() => { onPick(path); onClose(); }}>{tr("Choose \"/")}{path} »</Button></>}>
      <div className="mb-3 flex flex-wrap items-center gap-1 text-[13px]">
        <button className="rounded px-1.5 py-0.5 hover:bg-panel-2" onClick={() => setPath("")}>{tr("Root")}</button>
        {parts.map((p, i) => <span key={i} className="flex items-center gap-1"><ChevronRight size={13} className="text-muted" /><button className="rounded px-1.5 py-0.5 hover:bg-panel-2" onClick={() => setPath(parts.slice(0, i + 1).join("/"))}>{p}</button></span>)}
      </div>
      <ErrorBox error={error} />
      {isLoading ? <Spinner /> : (
        <div className="max-h-72 space-y-0.5 overflow-y-auto rounded-xl border border-line p-1">
          {data?.length === 0 && <div className="text-muted px-3 py-2 text-[13px]">{tr("No subfolders")}</div>}
          {data?.map((d) => (
            <button key={d} onClick={() => setPath(path ? `${path}/${d}` : d)} className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left text-[13px] hover:bg-panel-2"><Folder size={15} className="text-accent" />{d}</button>
          ))}
        </div>
      )}
    </Modal>
  );
}

function Editor({ initial, providers, sources, onClose }: { initial: Task | null; providers: Provider[]; sources: Sources; onClose: () => void }) {
  const editing = !!initial;
  const [t, setT] = useState<Task>(initial ?? blank(providers[0]));
  const [scheduled, setScheduled] = useState(!!(initial?.cron ?? "0 */6 * * *"));
  const [plan, setPlan] = useState<Plan>(fromCron(initial?.cron || "0 */6 * * *"));
  const [excludes, setExcludes] = useState((initial?.excludes ?? []).join("\n"));
  const [browse, setBrowse] = useState(false);
  const p = providers.find((x) => x.id === t.provider)!;
  const set = (k: Partial<Task>) => setT((o) => ({ ...o, ...k }));
  const payload = () => ({ ...t, cron: scheduled ? toCron(plan) : "", excludes: excludes.split("\n").map((x) => x.trim()).filter(Boolean) });
  const save = useAction(() => (editing ? api.put(`/api/cloudsync/${t.id}`, payload()) : api.post("/api/cloudsync", payload())), { success: editing ? tr("Sync updated") : tr("Sync created"), onDone: onClose });
  const test = useAction(() => api.post<{ message: string }>("/api/cloudsync/test", payload()), { success: (r) => srv(r.message) });
  const field = (f: ProviderField) => {
    const v = (f.secret ? t.secrets[f.key] : t.params[f.key]) ?? "";
    const upd = (val: string) => (f.secret ? set({ secrets: { ...t.secrets, [f.key]: val } }) : set({ params: { ...t.params, [f.key]: val } }));
    if (f.options) return <Select value={v} onChange={(e) => upd(e.target.value)}>{f.options.map((o) => <option key={o}>{o}</option>)}</Select>;
    if (f.key === "token") return <textarea className="input mono h-24 w-full text-[12px]" value={v} onChange={(e) => upd(e.target.value)} placeholder='{"access_token":"…","token_type":"Bearer","refresh_token":"…","expiry":"…"}' />;
    return <Input type={f.secret ? "password" : "text"} value={v} onChange={(e) => upd(e.target.value)} autoComplete="off" />;
  };

  return (
    <Modal open onClose={onClose} wide title={editing ? tr("Edit \"{0}\"", t.name) : tr("New cloud sync")} footer={<>
      <Button onClick={() => test.mutate()} loading={test.isPending}>{tr("Test connection")}</Button>
      <div className="flex-1" />
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!t.name || !t.localPath} onClick={() => save.mutate()}>{editing ? tr("Save") : tr("Create")}</Button>
    </>}>
      <div className="space-y-5">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("Name")}><Input value={t.name} onChange={(e) => set({ name: e.target.value })} placeholder={tr("Photos → Google Drive")} autoFocus /></Field>
          <Field label={tr("Service")}>
            <Select value={t.provider} disabled={editing} onChange={(e) => { const np = providers.find((x) => x.id === e.target.value)!; setT({ ...blank(np), name: t.name, localPath: t.localPath, direction: t.direction }); }}>
              {providers.map((x) => <option key={x.id} value={x.id}>{srv(x.label)}</option>)}
            </Select>
          </Field>
        </div>

        <div className="space-y-4 rounded-xl border border-line p-4">
          <div className="font-medium text-[13px]">{tr("Sign in")}</div>
          {p.authorize && (
            <Notice>
              
              {tr("On a computer with a browser, install")}{" "}<a className="text-accent underline" href="https://rclone.org/downloads/" target="_blank" rel="noreferrer">rclone</a> {" "}{tr("then run")}{" "}<code className="mono rounded bg-panel px-1.5 py-0.5">rclone authorize "{p.authorize}"</code>. {tr("Sign in to the account, then paste the displayed JSON text here (between the ---> and <--- lines).")}
            </Notice>
          )}
          <div className="grid gap-4 sm:grid-cols-2">
            {p.fields.map((f) => <Field key={f.key} label={srv(f.label) + (f.required ? "" : tr(" (optional)"))} hint={srv(f.hint)} className={f.key === "token" || f.key === "url" ? "sm:col-span-2" : ""}>{field(f)}</Field>)}
          </div>
          {p.id === "sftp" && !t.secrets.pass && <div className="text-muted text-[12px]">{tr("Without a password, the StrataOS SSH key is used (shown in Backup → new backup → SSH server).")}</div>}
          {(p.id === "webdav" || p.id === "s3") && <TLSTrustField address={t.params.url || t.params.endpoint || ""} value={trustOf(t)} onChange={(v) => set(v)} />}
        </div>

        <div className="space-y-3 rounded-xl border border-line p-4">
          <div className="flex items-center gap-2 font-medium text-[13px]"><Lock size={15} />{tr("End-to-end encryption")}</div>
          <Switch checked={!!t.encrypted} onChange={(v) => set({ encrypted: v, secrets: v && !t.secrets.crypt_pass ? { ...t.secrets, crypt_pass: genPass() } : t.secrets })} label={tr("Encrypt everything before it leaves the NAS")} hint={tr("File names and contents are unreadable in the cloud; only this NAS with the password can read them back.")} />
          {!!t.encrypted && <>
            <Field label={tr("Encryption password")} hint={tr("Also needed to restore on a new NAS. Empty field when editing: the password does not change.")}>
              <div className="flex gap-2">
                <Input className="mono" value={t.secrets.crypt_pass ?? ""} onChange={(e) => set({ secrets: { ...t.secrets, crypt_pass: e.target.value } })} autoComplete="off" />
                <Button icon={<RefreshCcw size={15} />} onClick={() => set({ secrets: { ...t.secrets, crypt_pass: genPass() } })}>{tr("Generate")}</Button>
              </div>
            </Field>
            <Notice tone="warn">{tr("Write this password down outside the NAS and keep it safe: without it, the copy in the cloud can never be read again, by anyone.")}</Notice>
          </>}
        </div>

        <div>
          <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Sync direction")}</div>
          <div className="grid gap-2 sm:grid-cols-3">
            {(Object.keys(directions) as Task["direction"][]).map((d) => (
              <button key={d} type="button" onClick={() => set({ direction: d })} className={cx("flex items-start gap-2.5 rounded-xl border px-3 py-2.5 text-left transition", t.direction === d ? "border-accent bg-accent-soft" : "border-line bg-panel-2 hover:border-accent/40")}>
                <span className="mt-0.5 text-accent">{directions[d].icon}</span>
                <span><span className="block text-[13px] font-medium">{directions[d].label}</span><span className="block text-muted text-[11.5px]">{directions[d].sub}</span></span>
              </button>
            ))}
          </div>
        </div>

        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("NAS folder")} className="sm:col-span-2" hint={t.direction === "download" ? tr("Created if it does not exist yet") : undefined}>
            <FolderPicker value={t.localPath} onChange={(v) => set({ localPath: v })} label={tr("NAS folder")} quick={sources.folders} quickLabel={tr("Choose…")} />
          </Field>
          <Field label={p.bucket ? tr("Remote bucket / folder") : tr("Remote folder")} hint={p.bucket ? tr("e.g. my-bucket/photos") : tr("Empty for the account root")}>
            <div className="flex gap-2">
              <Input className="mono" value={t.remotePath} onChange={(e) => set({ remotePath: e.target.value })} placeholder={p.bucket ? "bucket/dossier" : "NAS/Photos"} />
              <Button onClick={() => setBrowse(true)} icon={<Folder size={15} />}>{tr("Browse")}</Button>
            </div>
          </Field>
        </div>

        {t.direction !== "bisync" ? (
          <Switch checked={t.mirror} onChange={(v) => set({ mirror: v })} label={tr("Exact mirror")} hint={t.direction === "upload" ? tr("Also deletes from the cloud what was deleted on the NAS (otherwise files are only added and updated)") : tr("Also deletes from the NAS what was deleted in the cloud")} />
        ) : (
          <Notice tone="warn">{tr("Two-way sync: a deletion on one side is replicated on the other. The first run merges both folders without deleting anything; in case of conflict, both versions are kept (suffixes ..path1 / ..path2).")}</Notice>
        )}

        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("Exclusions")} hint={tr("One pattern per line, e.g. *.tmp or Cache/**")}><textarea className="input mono h-20 w-full text-[12.5px]" value={excludes} onChange={(e) => setExcludes(e.target.value)} /></Field>
          <Field label={tr("Bandwidth limit")} hint={tr("e.g. 5M = 5 MB/s, empty = unlimited")}><Input value={t.bwLimit ?? ""} onChange={(e) => set({ bwLimit: e.target.value })} placeholder={tr("unlimited")} /></Field>
        </div>

        <div className="space-y-3 rounded-xl border border-line p-4">
          <Switch checked={scheduled} onChange={setScheduled} label={tr("Run automatically")} hint={tr("Otherwise, only on demand")} />
          {scheduled && <ScheduleEditor plan={plan} onChange={setPlan} />}
        </div>
        <Switch checked={t.enabled} onChange={(v) => set({ enabled: v })} label={tr("Sync active")} />
        <ErrorBox error={save.error || test.error} />
      </div>
      {browse && <RemoteBrowser task={payload()} onPick={(path) => set({ remotePath: path })} onClose={() => setBrowse(false)} />}
    </Modal>
  );
}

export default function CloudSync() {
  const { confirm } = useUI();
  const [edit, setEdit] = useState<Task | null | undefined>(undefined);
  const [hist, setHist] = useState<Task | null>(null);
  const { data, isLoading, error } = useQuery({ queryKey: ["cloudsync"], queryFn: () => api.get<Data>("/api/cloudsync"), refetchInterval: 8000 });
  const sources = useQuery({ queryKey: ["backup-sources"], queryFn: () => api.get<Sources>("/api/backups/sources") });
  const install = useAction(() => api.post("/api/system/components/rclone/install"));
  const run = useAction((id: string) => api.post(`/api/cloudsync/${id}/run`));
  // One-time override of the deletion guard, after explicit confirmation:
  // nothing is persisted on the task, scheduled runs keep the default cap.
  const runOverride = useAction((id: string) => api.post(`/api/cloudsync/${id}/run`, { maxDelete: 100000, confirm: true }));
  const resync = useAction((id: string) => api.post(`/api/cloudsync/${id}/resync`));
  const toggle = useAction((t: Task) => api.put(`/api/cloudsync/${t.id}`, { ...t, enabled: !t.enabled }));
  const del = useAction((id: string) => api.del(`/api/cloudsync/${id}`), { success: tr("Sync deleted (files are kept on both sides)") });
  const header = <PageHeader title={tr("Cloud sync")} subtitle={tr("Google Drive, OneDrive, Dropbox, S3, Backblaze B2, WebDAV, SFTP…")} icon={<CloudCog size={20} />} actions={data?.installed && <Button variant="primary" icon={<Plus size={15} />} disabled={!sources.data} onClick={() => setEdit(null)}>{tr("New sync")}</Button>} />;

  if (isLoading || !data) return <div>{header}<ErrorBox error={error} /><Spinner /></div>;
  if (!data.installed) return <div>{header}<Card><Empty icon={<Plug />} title={tr("rclone is not installed")} action={<Button variant="primary" loading={install.isPending} onClick={() => install.mutate()}>{tr("Install")}</Button>} /></Card></div>;
  const pLabel = (id: string) => data.providers.find((p) => p.id === id)?.label.split(" (")[0] ?? id;

  return (
    <div>
      {header}
      <ErrorBox error={error || sources.error} />
      {!data.tasks.length ? (
        <Card><Empty icon={<CloudCog />} title={tr("No syncs")} text={tr("Keep a NAS folder in sync with a cloud service, in one direction or both.")} action={<Button variant="primary" disabled={!sources.data} onClick={() => setEdit(null)}>{tr("Create a sync")}</Button>} /></Card>
      ) : (
        <div className="@container"><div className="grid gap-4 @3xl:grid-cols-2">
          {data.tasks.map((t) => {
            const last = t.history[0];
            const failedBisync = t.direction === "bisync" && last?.status === "failed" && last.message.includes("Resynchroniser");
            return (
              <Card key={t.id} pad={false} className={t.enabled ? "" : "opacity-70"}>
                <div className="p-5">
                  <div className="flex items-start gap-3">
                    <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent">{directions[t.direction].icon}</div>
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2 font-semibold">{t.name}{t.running && <Badge tone="accent" dot>{tr("In progress")}</Badge>}{t.encrypted && <Badge tone="warn"><Lock size={11} className="mr-1 inline" />{tr("E2E")}</Badge>}</div>
                      <div className="text-muted text-[12px]">{pLabel(t.provider)} · {directions[t.direction].label}{t.mirror && t.direction !== "bisync" ? tr(" (mirror)") : ""}</div>
                    </div>
                    <Switch aria-label={tr("Enabled")} checked={t.enabled} onChange={() => toggle.mutate(t)} />
                  </div>
                  <div className="mt-3 space-y-1 text-[12.5px]">
                    <div className="truncate"><span className="text-muted">NAS </span><span className="mono">{t.localPath}</span></div>
                    <div className="truncate"><span className="text-muted">{tr("Cloud")}{" "}</span><span className="mono">/{t.remotePath}</span></div>
                    <div className="text-muted">{t.cron ? describeCron(t.cron) : tr("On demand")}{t.enabled && t.nextRun ? tr(" · next {0}", dateTime(t.nextRun)) : ""}</div>
                  </div>
                  {last && (
                    <button onClick={() => setHist(t)} className={cx("mt-3 flex w-full items-start gap-2 rounded-lg px-3 py-2 text-left text-[12.5px]", runTone(last.status))}>
                      <RunIcon status={last.status} />
                      <span className="min-w-0 break-words">{ago(last.started)} — {srv(last.message)}</span>
                    </button>
                  )}
                </div>
                <div className="flex flex-wrap justify-end gap-1 border-t border-line bg-panel-2/50 px-3 py-2">
                  {t.running && t.jobId ? <StopJobButton id={t.jobId} /> : <Button size="sm" variant="ghost" icon={<Play size={14} />} disabled={t.running} onClick={() => run.mutate(t.id)}>{tr("Sync")}</Button>}
                  {t.direction === "bisync" && (failedBisync || t.synced) && <Button size="sm" variant="ghost" icon={<RefreshCcw size={14} />} disabled={t.running} onClick={async () => { if (await confirm({ title: tr("Resync?"), text: tr("The two folders are merged again: files present on only one side are copied to the other, nothing is deleted. Files deleted since the last sync will reappear."), confirm: tr("Resync") })) resync.mutate(t.id); }}>{tr("Resync")}</Button>}
                  <IconButton title={tr("History")} onClick={() => setHist(t)}><History size={15} /></IconButton>
                  {!t.running && last?.status === "failed" && last.message.includes("would delete more than") && <Button size="sm" variant="ghost" disabled={runOverride.isPending} onClick={async () => { if (await confirm({ title: tr("Allow more deletions?"), text: tr("The last run was refused because it would delete more than 1000 files. Check that the source folder is mounted and the cloud path is correct first: a wrong path can empty the other side. This raises the limit to 100000 deletions for one run only."), confirm: tr("Sync with the higher limit"), danger: true })) runOverride.mutate(t.id); }}>{tr("Allow more deletions…")}</Button>}
                  {!t.running && last?.status === "failed" && certChanged(last.message) && <Button size="sm" variant="ghost" disabled={!sources.data} onClick={() => setEdit(t)}>{tr("Review the certificate")}</Button>}
                  <IconButton title={tr("Edit")} disabled={!sources.data} onClick={() => setEdit(t)}><Edit3 size={15} /></IconButton>
                  <IconButton title={tr("Delete")} className="hover:!text-danger" onClick={async () => { if (await confirm({ title: tr("Delete \"{0}\"?", t.name), text: tr("Synchronization will stop. No files are deleted, either on the NAS or in the cloud."), danger: true })) del.mutate(t.id); }}><Trash2 size={15} /></IconButton>
                </div>
              </Card>
            );
          })}
        </div></div>
      )}
      {edit !== undefined && sources.data && <Editor initial={edit} providers={data.providers} sources={sources.data} onClose={() => setEdit(undefined)} />}
      {hist && <HistoryModal b={data.tasks.find((x) => x.id === hist.id) ?? hist} onClose={() => setHist(null)} />}
    </div>
  );
}
