// Import from a cloud (0.16, migration assistant): Google Photos through a
// Google Takeout archive, and Dropbox through rclone (the sign-in of Cloud
// sync). Nothing on the NAS is ever replaced: the Takeout import skips
// duplicates and renames on a name clash, the Dropbox copy skips the files
// already there and resumes when it is run again.
// 0.21: a stopped Takeout import goes on (or starts over), albums, favorites,
// descriptions and places are kept; Dropbox signs in from the browser (OAuth
// with PKCE: open Dropbox, paste the code), rclone authorize stays the other way.
import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, ChevronLeft, CloudDownload, ExternalLink, Folder, Images, Play, RotateCcw } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { useJobs } from "../../lib/jobs";
import { ago, bytes } from "../../lib/format";
import { srv, tr } from "../../lib/i18n";
import type { Job } from "../../lib/types";
import { Badge, Button, Card, Checkbox, ErrorBox, Field, Modal, Notice, Spinner } from "../../components/ui";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { FolderPicker } from "../../components/FolderPicker";

type Entry = { name: string; path: string; dir: boolean; size?: number };
type TakeoutStopped = { stopped: boolean; running: boolean; parts: string[]; imported: number };
const isTakeout = (n: string) => /\.(zip|tgz|tar\.gz)$/i.test(n);

/** The progress and the report of a job started here. */
function JobStatus({ id }: { id: string | null }) {
  const { jobs } = useJobs();
  const j = jobs.find((x) => x.id === id);
  const detail = useQuery({ queryKey: ["job", id, j?.status], queryFn: () => api.get<Job>(`/api/jobs/${id}`), enabled: !!id && !!j && j.status !== "running" });
  if (!id || !j) return null;
  if (j.status === "running") {
    return (
      <div className="space-y-1">
        <div className="h-2 overflow-hidden rounded-full bg-panel-2"><div className="h-full bg-accent transition-all" style={{ width: `${Math.max(2, j.progress)}%` }} /></div>
        <div className="text-[12px] text-muted">{j.progress >= 0 ? `${Math.round(j.progress)} %` : tr("Starting…")} · {tr("You can close this window: the import goes on.")}</div>
      </div>
    );
  }
  const log = (detail.data?.log ?? "").trim().split("\n").filter(Boolean).slice(-6);
  return (
    <div className="space-y-2">
      {j.status === "success" ? <Notice tone="info"><Check size={14} className="mr-1 inline" />{tr("Import finished.")}</Notice> : <ErrorBox error={new Error(j.error ?? tr("failed"))} />}
      {log.length > 0 && <ul className="space-y-0.5 text-[12.5px]">{log.map((l, i) => <li key={i}>{srv(l)}</li>)}</ul>}
    </div>
  );
}

export function TakeoutModal({ onClose, initialDest = "" }: { onClose: () => void; initialDest?: string }) {
  const [folder, setFolder] = useState("");
  const [dest, setDest] = useState(initialDest);
  const [picked, setPicked] = useState<Record<string, boolean>>({});
  const [job, setJob] = useState<string | null>(null);
  const list = useQuery({ queryKey: ["takeout-files", folder], queryFn: () => api.get<{ entries: Entry[] }>(`/api/files${q({ path: folder })}`), enabled: folder.startsWith("/srv/strata/"), retry: false });
  const files = (list.data?.entries ?? []).filter((e) => !e.dir && isTakeout(e.name));
  const chosen = files.filter((f) => picked[f.path] ?? true).map((f) => f.path);
  const start = useAction(() => api.post<Job>("/api/migrations/takeout", { archives: chosen, dest }), { onDone: (j) => setJob(j?.id ?? null) });
  const stopped = useQuery({ queryKey: ["takeout-stopped", dest, job], queryFn: () => api.get<TakeoutStopped>(`/api/migrations/takeout${q({ dest })}`), enabled: dest.startsWith("/srv/strata/") && !job, retry: false });
  const startOver = useAction(() => api.del(`/api/migrations/takeout${q({ dest })}`), { onDone: () => stopped.refetch() });
  return (
    <Modal open wide onClose={onClose} title={tr("Import from Google Photos")} footer={<>
      <Button onClick={onClose}>{job ? tr("Close") : tr("Cancel")}</Button>
      {!job && <Button variant="primary" loading={start.isPending} disabled={!chosen.length || !dest} onClick={() => start.mutate()}>{tr("Start the import")}</Button>}
    </>}>
      <div className="space-y-4">
        <div className="rounded-xl bg-panel-2 p-4 text-[13px]">
          <div className="mb-2 font-medium">{tr("Get your photos from Google in 3 steps")}</div>
          <ol className="list-decimal space-y-1 pl-5">
            <li>{tr("On takeout.google.com, click \"Deselect all\", tick only Google Photos, then Next step.")}</li>
            <li>{tr("Choose .zip and the largest size (50 GB), then Create export. Google sends an e-mail when it is ready (hours or days).")}</li>
            <li>{tr("Download every part, then copy them into a shared folder of the NAS (with Files, or from your computer).")}</li>
          </ol>
          <p className="mt-2 text-muted">{tr("Without a computer download: in step 2, choose \"Add to Dropbox\" as delivery method; then import the Dropbox folder \"Apps/Google Download Your Data\" with Dropbox (in this assistant) and come back here.")}</p>
          <p className="mt-1 text-muted">{tr("Albums, favorites, descriptions and places are kept. Google no longer lets other apps read a whole Google Photos library, so the Takeout archive is the way to get everything.")}</p>
          <a className="mt-2 inline-block text-accent underline" href="https://takeout.google.com/" target="_blank" rel="noreferrer noopener">takeout.google.com</a>
        </div>
        <ErrorBox error={start.error} />
        <Field label={tr("Folder where the Takeout files are")}>
          <FolderPicker value={folder} onChange={setFolder} allowShare={false} label={tr("Folder where the Takeout files are")} />
        </Field>
        {folder && (list.isLoading ? <Spinner /> : files.length === 0 ? <p className="text-[12.5px] text-muted">{tr("No .zip or .tgz file in this folder.")}</p> : (
          <div className="space-y-1">
            {files.map((f) => (
              <Checkbox key={f.path} checked={picked[f.path] ?? true} onChange={(v) => setPicked({ ...picked, [f.path]: v })} label={<span><span className="mono">{f.name}</span>{f.size ? <span className="text-muted"> · {bytes(f.size)}</span> : null}</span>} />
            ))}
          </div>
        ))}
        <Field label={tr("Folder for the photos")} hint={tr("They are sorted by year and month (2019/07…). Photos already there are skipped, nothing is replaced.")}>
          <FolderPicker value={dest} onChange={setDest} label={tr("Folder for the photos")} />
        </Field>
        {!job && stopped.data?.running && <Notice tone="info">{tr("An import into this folder is running.")}</Notice>}
        {!job && stopped.data?.stopped && !stopped.data.running && (
          <Notice tone="warn">
            <div>{tr("An import into this folder stopped before the end ({0} photos sorted). Start it again with the same files: it goes on where it stopped.", String(stopped.data.imported))}</div>
            <ErrorBox error={startOver.error} />
            <Button className="mt-2" size="sm" variant="ghost" icon={<RotateCcw size={13} />} loading={startOver.isPending} onClick={() => startOver.mutate()}>{tr("Start over")}</Button>
          </Notice>
        )}
        <JobStatus id={job} />
      </div>
    </Modal>
  );
}

type CloudTask = { id: string; name: string; provider: string; import?: boolean; localPath: string; remotePath: string; history: { started: string; status: string; message: string }[] };
type CloudList = { installed: boolean; tasks: (CloudTask & { running: boolean; jobId?: string })[] };

/** The key of the person's own Dropbox app, kept in this browser. */
const keyStore = "strata-dropbox-app-key";

function DropboxModal({ installed, onClose }: { installed: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const simple = simpleMode(useUILevel());
  const info = useQuery({ queryKey: ["dropbox-signin"], queryFn: () => api.get<{ builtinKey: boolean }>("/api/migrations/dropbox") });
  const [appKey, setAppKey] = useState(() => localStorage.getItem(keyStore) ?? "");
  const [signin, setSignin] = useState<{ state: string; url: string } | null>(null);
  const [code, setCode] = useState("");
  const [token, setToken] = useState("");
  const [clientId, setClientId] = useState("");
  const [other, setOther] = useState(false);
  const [path, setPath] = useState<string[]>([]);
  const [dirs, setDirs] = useState<string[] | null>(null);
  const [dest, setDest] = useState("");
  const [job, setJob] = useState<string | null>(null);
  const task = (remote: string) => ({ name: tr("Dropbox import"), provider: "dropbox", params: clientId ? { client_id: clientId } : {}, secrets: { token: token.trim() }, localPath: dest || "/srv/strata/x", remotePath: remote, direction: "download", import: true, enabled: true, cron: "" });
  const install = useAction(() => api.post("/api/system/components/rclone/install"));
  const browse = useAction((p: string[]) => api.post<string[]>(`/api/cloudsync/browse${q({ path: p.join("/") })}`, task(p.join("/"))), { onDone: (d) => setDirs(d) });
  const open = (p: string[]) => { setPath(p); browse.mutate(p); };
  // Once signed in, the root of Dropbox is listed.
  useEffect(() => { if (token && dirs === null && !browse.isPending && !browse.error) open([]); }, [token]); // eslint-disable-line react-hooks/exhaustive-deps
  const auth = useAction(() => api.post<{ state: string; url: string }>("/api/migrations/dropbox/auth", { appKey: appKey.trim() }), {
    onDone: (d) => {
      if (!d) return;
      if (appKey.trim()) localStorage.setItem(keyStore, appKey.trim());
      setSignin(d);
      setCode("");
      window.open(d.url, "_blank", "noopener,noreferrer");
    },
  });
  const connect = useAction(() => api.post<{ token: string; appKey: string }>("/api/migrations/dropbox/token", { state: signin?.state, code: code.trim() }), {
    onDone: (d) => { if (d) { setClientId(d.appKey); setToken(d.token); } },
  });
  const start = useAction(async () => {
    const t = await api.post<{ id: string }>("/api/cloudsync", task(path.join("/")));
    qc.invalidateQueries({ queryKey: ["cloudsync"] });
    return api.post<Job>(`/api/cloudsync/${t.id}/run`);
  }, { onDone: (j) => setJob(j?.id ?? null) });
  const builtin = !!info.data?.builtinKey;
  return (
    <Modal open wide onClose={onClose} title={tr("Import from Dropbox")} footer={<>
      <Button onClick={onClose}>{job ? tr("Close") : tr("Cancel")}</Button>
      {!job && <Button variant="primary" loading={start.isPending} disabled={dirs === null || !dest} onClick={() => start.mutate()}>{tr("Start the import")}</Button>}
    </>}>
      <div className="space-y-4">
        {!installed ? (
          <Notice tone="warn">
            <div>{tr("The cloud tools (rclone) are needed first.")}</div>
            <Button className="mt-2" size="sm" loading={install.isPending} onClick={() => install.mutate()}>{tr("Install them")}</Button>
          </Notice>
        ) : !token ? <>
          {!other && <>
            {!builtin && info.data && (
              <div className="rounded-xl bg-panel-2 p-4 text-[13px]">
                <div className="mb-2 font-medium">{tr("Once: create your Dropbox app (2 minutes)")}</div>
                <p className="mb-2 text-muted">{tr("Dropbox lets the NAS in only through an \"app\". It is free, stays private to you, and only reads your files.")}</p>
                <ol className="list-decimal space-y-1 pl-5">
                  <li>{tr("Open")}{" "}<a className="text-accent underline" href="https://www.dropbox.com/developers/apps/create" target="_blank" rel="noreferrer noopener">dropbox.com/developers/apps</a>{" "}{tr("and sign in to Dropbox.")}</li>
                  <li>{tr("Choose \"Scoped access\" and \"Full Dropbox\", give it any name (for example \"My NAS import\"), then Create app.")}</li>
                  <li>{tr("In the Permissions tab, tick files.metadata.read and files.content.read, then Submit.")}</li>
                  <li>{tr("In the Settings tab, copy the App key and paste it below (leave \"Allow public clients\" on Allow).")}</li>
                </ol>
                <Field className="mt-3" label={tr("App key")}>
                  <input className="input mono w-full" value={appKey} onChange={(e) => setAppKey(e.target.value)} placeholder="abcd1234efgh567" autoComplete="off" spellCheck={false} />
                </Field>
              </div>
            )}
            <div className="rounded-xl bg-panel-2 p-4 text-[13px]">
              <div className="mb-2 font-medium">{tr("Sign in with Dropbox")}</div>
              <ol className="list-decimal space-y-1 pl-5">
                <li>{tr("Click Open Dropbox, sign in and allow access.")}</li>
                <li>{tr("Dropbox then shows a code: copy it and paste it below.")}</li>
              </ol>
              <div className="mt-3 flex flex-wrap items-center gap-2">
                <Button icon={<ExternalLink size={14} />} loading={auth.isPending} disabled={!builtin && !appKey.trim()} onClick={() => auth.mutate()}>{tr("Open Dropbox")}</Button>
                {signin && <a className="text-[12.5px] text-accent underline" href={signin.url} target="_blank" rel="noreferrer noopener">{tr("Nothing opened? Click here")}</a>}
              </div>
              {signin && (
                <Field className="mt-3" label={tr("Code shown by Dropbox")}>
                  <div className="flex gap-2">
                    <input className="input mono flex-1" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="off" spellCheck={false} />
                    <Button variant="primary" loading={connect.isPending} disabled={!code.trim()} onClick={() => connect.mutate()}>{tr("Connect to Dropbox")}</Button>
                  </div>
                </Field>
              )}
            </div>
            <ErrorBox error={auth.error || connect.error} />
          </>}
          {!simple && (other ? (
            <div className="space-y-3">
              <div className="rounded-xl bg-panel-2 p-4 text-[13px]">
                <div className="mb-2 font-medium">{tr("Sign in with rclone on a computer")}</div>
                <ol className="list-decimal space-y-1 pl-5">
                  <li>{tr("On a computer with a browser, install")}{" "}<a className="text-accent underline" href="https://rclone.org/downloads/" target="_blank" rel="noreferrer noopener">rclone</a>{" "}{tr("then run")}{" "}<code className="mono rounded bg-panel px-1.5 py-0.5">rclone authorize "dropbox"</code></li>
                  <li>{tr("Sign in to Dropbox in the page that opens and allow access.")}</li>
                  <li>{tr("Copy the text shown between the ---> and <--- lines and paste it below.")}</li>
                </ol>
              </div>
              <Field label={tr("Dropbox sign-in (token)")}>
                <textarea className="input mono min-h-20 w-full text-[12px]" value={code} onChange={(e) => setCode(e.target.value)} placeholder='{"access_token":"…"}' />
              </Field>
              <div className="flex gap-2">
                <Button disabled={!code.trim()} onClick={() => { setClientId(""); setToken(code.trim()); }}>{tr("Connect to Dropbox")}</Button>
                <Button variant="ghost" onClick={() => { setOther(false); setCode(""); }}>{tr("Back")}</Button>
              </div>
            </div>
          ) : <button className="text-[12.5px] text-muted underline" onClick={() => { setOther(true); setSignin(null); setCode(""); }}>{tr("Other way: rclone authorize on a computer")}</button>)}
        </> : <>
          <ErrorBox error={browse.error || start.error} />
          {browse.error && <Button size="sm" variant="ghost" onClick={() => { setToken(""); setDirs(null); setSignin(null); browse.reset(); }}>{tr("Sign in again")}</Button>}
          {dirs === null ? (browse.isPending ? <Spinner /> : null) : (
            <Field label={tr("Dropbox folder to import")} hint={tr("Everything inside it is copied, sub-folders included.")}>
              <div className="rounded-xl border border-line">
                <div className="flex items-center gap-2 border-b border-line px-3 py-2 text-[12.5px]">
                  {path.length > 0 && <Button size="sm" variant="ghost" icon={<ChevronLeft size={14} />} onClick={() => open(path.slice(0, -1))}>{tr("Back")}</Button>}
                  <span className="mono">/{path.join("/")}</span>
                  {path.length === 0 && <span className="text-muted">{tr("(all of Dropbox)")}</span>}
                </div>
                <div className="max-h-48 overflow-y-auto">
                  {browse.isPending ? <Spinner /> : dirs.length === 0 ? <div className="px-3 py-2 text-[12.5px] text-muted">{tr("No sub-folder")}</div> : dirs.map((d) => (
                    <button key={d} className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-[13px] hover:bg-panel-2" onClick={() => open([...path, d])}><Folder size={14} />{d}</button>
                  ))}
                </div>
              </div>
            </Field>
          )}
          {dirs !== null && (
            <Field label={tr("Folder of the NAS for the files")} hint={tr("Files already there are kept: nothing is replaced or deleted. The dates of the files are kept. If the import stops, run it again: it goes on where it stopped.")}>
              <FolderPicker value={dest} onChange={setDest} label={tr("Folder of the NAS for the files")} />
            </Field>
          )}
          <JobStatus id={job} />
        </>}
      </div>
    </Modal>
  );
}

/** The "Import from a cloud" part of the migration assistant. */
export function CloudImport() {
  const [open, setOpen] = useState<"" | "takeout" | "dropbox">("");
  const clouds = useQuery({ queryKey: ["cloudsync"], queryFn: () => api.get<CloudList>("/api/cloudsync"), refetchInterval: 10000 });
  const imports = (clouds.data?.tasks ?? []).filter((t) => t.import);
  const run = useAction((id: string) => api.post(`/api/cloudsync/${id}/run`));
  return (
    <Card title={<span className="flex items-center gap-2"><CloudDownload size={16} /> {tr("Import from a cloud")}</span>} className="mb-4">
      <div className="grid gap-3 sm:grid-cols-2">
        <button className="flex items-start gap-3 rounded-xl border border-line p-4 text-left hover:border-accent" onClick={() => setOpen("takeout")}>
          <Images size={22} className="mt-0.5 shrink-0 text-accent" />
          <span><span className="block font-medium">{tr("Google Photos")}</span><span className="text-[12.5px] text-muted">{tr("From a Google Takeout archive: photos and videos sorted by year and month, with their dates.")}</span></span>
        </button>
        <button className="flex items-start gap-3 rounded-xl border border-line p-4 text-left hover:border-accent" onClick={() => setOpen("dropbox")}>
          <CloudDownload size={22} className="mt-0.5 shrink-0 text-accent" />
          <span><span className="block font-medium">{tr("Dropbox")}</span><span className="text-[12.5px] text-muted">{tr("Copy a Dropbox folder to the NAS. It can be stopped and resumed.")}</span></span>
        </button>
      </div>
      {imports.length > 0 && (
        <div className="mt-4 space-y-2">
          {imports.map((t) => {
            const last = t.history[0];
            return (
              <div key={t.id} className="flex flex-wrap items-center gap-2 rounded-xl bg-panel-2 px-3 py-2 text-[12.5px]">
                <span className="font-medium">{t.name}</span>
                <span className="mono text-muted">/{t.remotePath} → {t.localPath}</span>
                <span className="flex-1" />
                {t.running ? <Badge tone="accent" dot>{tr("In progress")}</Badge> : last ? <Badge tone={last.status === "success" ? "ok" : "danger"}>{last.status === "success" ? tr("Done {0}", ago(last.started)) : tr("Stopped {0}", ago(last.started))}</Badge> : null}
                {!t.running && <Button size="sm" icon={<Play size={13} />} loading={run.isPending} onClick={() => run.mutate(t.id)}>{last?.status === "success" ? tr("Copy the new files") : tr("Continue")}</Button>}
              </div>
            );
          })}
        </div>
      )}
      {open === "takeout" && <TakeoutModal onClose={() => setOpen("")} />}
      {open === "dropbox" && <DropboxModal installed={!!clouds.data?.installed} onClose={() => setOpen("")} />}
    </Card>
  );
}
