// New stack: write or open a compose file, and in advanced mode import it
// from an address or a Git repository, convert a docker run command, adopt
// a compose project made elsewhere (command line, Portainer) or restore a
// stack backup. Backend: api/h_docker_stacks.go.
import { useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Copy, FileUp, Sparkles } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { useJobs } from "../../lib/jobs";
import { tr } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { copyText } from "../../lib/clipboard";
import { Badge, Button, Checkbox, Empty, Field, IconButton, Input, Modal, Notice, Spinner, Switch, Tabs, useUI } from "../../components/ui";
import { FolderPicker } from "../../components/FolderPicker";
import { fromCron, ScheduleEditor, toCron, type Plan } from "../system/Schedules";
import { ComposeEditor } from "./ComposeEditor";
import type { ComposeIssue, ForeignProject } from "./stackTypes";
import { stackNameOK } from "./stackTypes";
import { exampleCompose, withDataDir } from "./dockerCards";

/** The IDs of the signed-in account, for PUID/PGID (api/h_apps0260.go). */
type AccountIDs = { user: string; found: boolean; uid?: number; gid?: number };


type Mode = "write" | "url" | "git" | "run" | "adopt" | "restore";

function NameField({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return (
    <Field label={tr("Stack name")} hint={value && !stackNameOK(value) ? <span className="text-danger">{tr("lowercase letters, digits, - and _")}</span> : tr("lowercase letters, digits, - and _")}>
      <Input value={value} onChange={(e) => onChange(e.target.value.toLowerCase())} />
    </Field>
  );
}

/** The schedule and webhook options of an imported stack. */
function SyncOptions({ pull, setPull, webhook, setWebhook, showPull }: { pull: { on: boolean; plan: Plan }; setPull: (p: { on: boolean; plan: Plan }) => void; webhook: boolean; setWebhook: (v: boolean) => void; showPull: boolean }) {
  return (
    <div className="space-y-3">
      {showPull && (
        <>
          <Switch checked={pull.on} onChange={(v) => setPull({ ...pull, on: v })} label={tr("Fetch it again on a schedule (a change is deployed)")} />
          {pull.on && <ScheduleEditor plan={pull.plan} onChange={(p) => setPull({ ...pull, plan: p })} />}
        </>
      )}
      <Switch checked={webhook} onChange={setWebhook} label={tr("Deploy webhook")} hint={tr("An address with a secret that a Git host or a CI job calls to redeploy the stack.")} />
    </div>
  );
}

function AdoptList({ onDone }: { onDone: () => void }) {
  const { data, isLoading } = useQuery({ queryKey: ["compose-projects"], queryFn: () => api.get<ForeignProject[]>("/api/docker/compose-projects") });
  const [warn, setWarn] = useState<string[] | null>(null);
  const adopt = useAction((n: string) => api.post<{ warnings: string[] }>(`/api/docker/compose-projects/${encodeURIComponent(n)}/adopt`), {
    success: tr("Stack adopted"),
    onDone: (r) => (r.warnings.length ? setWarn(r.warnings) : onDone()),
  });
  if (isLoading) return <Spinner />;
  return (
    <div className="space-y-3">
      <div className="text-muted text-[12.5px]">{tr("Compose projects started with the command line, Portainer or another tool. Adopting one keeps its containers running; StrataOS then manages it like its own stacks.")}</div>
      {warn && <Notice tone="warn">{tr("Not carried over: {0}", warn.join(", "))}</Notice>}
      {!data?.length ? <Empty title={tr("No other compose project on this NAS")} /> : (
        <div className="divide-y divide-line rounded-xl border border-line">
          {data.map((p) => (
            <div key={p.name} className="flex flex-wrap items-center gap-3 p-3">
              <div className="min-w-0 flex-1">
                <div className="font-medium">{p.name}</div>
                <div className="text-muted text-[12px]">{tr("{0}/{1} running", p.running, p.containers)} · {p.services.join(", ")}</div>
                <div className="text-muted text-[11.5px]">{p.readable ? tr("Compose file: {0}", p.files.join(", ")) : tr("Its compose file is not on the NAS: one is written from its containers.")}</div>
              </div>
              {!p.valid && <Badge tone="warn">{tr("Name not supported")}</Badge>}
              <Button size="sm" variant="primary" disabled={!p.valid} loading={adopt.isPending && adopt.variables === p.name} onClick={() => adopt.mutate(p.name)}>{tr("Adopt")}</Button>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export function NewStack({ onClose, onCreated }: { onClose: () => void; onCreated: (name: string) => void }) {
  const ui = useUILevel();
  const advanced = !simpleMode(ui);
  const { track } = useJobs();
  const { toast } = useUI();
  const [mode, setMode] = useState<Mode>("write");
  const [name, setName] = useState("");
  const [compose, setCompose] = useState("");
  const [env, setEnv] = useState("");
  // Where the project keeps its files (created if missing, DATA_DIR in .env), and whether it starts at once.
  const [folder, setFolder] = useState("");
  const [start, setStart] = useState(true);
  const ids = useQuery({ queryKey: ["docker-ids"], queryFn: () => api.get<AccountIDs>("/api/docker/ids"), staleTime: Infinity });
  const myIds = ids.data?.found && ids.data.uid !== undefined && ids.data.gid !== undefined ? { uid: ids.data.uid, gid: ids.data.gid } : null;
  const [issue, setIssue] = useState<ComposeIssue | null>(null);
  const [ek, setEk] = useState(0); // remounts the editor after a file is opened
  const [src, setSrc] = useState({ url: "", branch: "", path: "" });
  const [pull, setPull] = useState({ on: false, plan: fromCron("*/15 * * * *") as Plan });
  const [webhook, setWebhook] = useState(false);
  const [secret, setSecret] = useState("");
  const [run, setRun] = useState("");
  const [runWarn, setRunWarn] = useState<string[]>([]);
  const [restore, setRestore] = useState({ path: "", name: "", overwrite: false });
  const file = useRef<HTMLInputElement>(null);
  const envFile = useRef<HTMLInputElement>(null);

  const save = useAction(async (deploy: boolean) => {
    const dir = folder.trim();
    const e = withDataDir(env, dir);
    const v = await api.post<{ ok: boolean; issue: ComposeIssue | null }>("/api/docker/stacks/validate", { name: "", compose, env: e });
    if (!v.ok) {
      setIssue(v.issue);
      throw new Error(v.issue?.message ?? tr("Invalid compose file"));
    }
    return api.post("/api/docker/stacks", { name, compose, env: e, deploy, folder: dir });
  }, { success: tr("Stack saved"), onDone: () => onCreated(name) });
  const insertExample = () => {
    setCompose(exampleCompose(myIds, folder.trim()));
    setEk((k) => k + 1);
    setIssue(null);
  };
  const doImport = useAction((deploy: boolean) => api.post<{ job: unknown; secret: string }>("/api/docker/stacks/import", {
    name, type: mode, url: src.url.trim(), branch: src.branch.trim(), path: src.path.trim(), env, autoPull: pull.on ? toCron(pull.plan) : "", webhook, deploy,
  }), { onDone: (r) => { track(r.job); if (r.secret) setSecret(r.secret); else onClose(); } });
  const convert = useAction(() => api.post<{ compose: string; warnings: string[] }>("/api/docker/convert-run", { command: run }), {
    onDone: (r) => { setCompose(r.compose); setRunWarn(r.warnings); setEk(ek + 1); setMode("write"); },
  });
  const doRestore = useAction(() => api.post("/api/docker/stacks/restore", restore), { onDone: () => onClose() });

  const open = (f: File | undefined, set: (v: string) => void) => {
    if (!f) return;
    if (f.size > 1 << 20) { toast(tr("the file is too large (1 MiB at most)"), "error"); return; }
    void f.text().then((t) => { set(t); setEk((k) => k + 1); setIssue(null); });
  };
  const hookURL = `${location.origin}/api/docker/hooks/${name}`;
  if (secret)
    return (
      <Modal open onClose={onClose} title={tr("Deploy webhook")} footer={<Button variant="primary" onClick={onClose}>{tr("Done")}</Button>}>
        <div className="space-y-3">
          <div className="flex items-center gap-2"><Input readOnly className="mono" value={`${hookURL}?token=${secret}`} /><IconButton title={tr("Copy")} onClick={() => { void copyText(`${hookURL}?token=${secret}`); toast(tr("Copied")); }}><Copy size={15} /></IconButton></div>
          <Notice tone="warn">{tr("The secret is shown only now. For GitHub or Gitea, put it in the webhook's \"Secret\" field and use the address without ?token=.")}</Notice>
        </div>
      </Modal>
    );

  const tabs: { id: Mode; label: string }[] = [{ id: "write", label: tr("Write or open a file") }];
  if (advanced) tabs.push({ id: "url", label: tr("From an address") }, { id: "git", label: "Git" }, { id: "run", label: "docker run" }, { id: "adopt", label: tr("Adopt") }, { id: "restore", label: tr("Restore a backup") });
  const nameOK = stackNameOK(name);
  const footer =
    mode === "write" ? <>
      <span className="mr-auto"><Checkbox checked={start} onChange={setStart} label={tr("Start right after creating")} /></span>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!nameOK || !compose.trim()} onClick={() => save.mutate(start)} data-deploy>{start ? tr("Deploy") : tr("Save")}</Button>
    </> : mode === "url" || mode === "git" ? <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button loading={doImport.isPending} disabled={!nameOK || !src.url} onClick={() => doImport.mutate(false)}>{tr("Import")}</Button>
      <Button variant="primary" loading={doImport.isPending} disabled={!nameOK || !src.url} onClick={() => doImport.mutate(true)}>{tr("Import and deploy")}</Button>
    </> : mode === "run" ? <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!run.trim()} loading={convert.isPending} onClick={() => convert.mutate()}>{tr("Convert")}</Button>
    </> : mode === "restore" ? <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!restore.path || (!!restore.name && !stackNameOK(restore.name))} loading={doRestore.isPending} onClick={() => doRestore.mutate()}>{tr("Restore")}</Button>
    </> : <Button onClick={onClose}>{tr("Close")}</Button>;

  return (
    <Modal open onClose={onClose} title={tr("New Compose stack")} wide="xl" footer={footer}>
      <div className="space-y-4">
        {tabs.length > 1 && <Tabs value={mode} onChange={setMode} tabs={tabs} />}
        {mode === "write" && (
          <>
            <div className="grid gap-4 sm:grid-cols-2">
              <NameField value={name} onChange={setName} />
              <Field label={tr("Data folder (optional)")} hint={tr("Where the app keeps its files; created if missing. In the compose file, write it {0}.", "${DATA_DIR}")}>
                <FolderPicker value={folder} onChange={setFolder} allowShare={false} placeholder="/srv/strata/…" label={tr("Data folder (optional)")} />
              </Field>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button icon={<Sparkles size={14} />} onClick={insertExample} data-insert-example>{tr("Insert an example")}</Button>
              <Button icon={<FileUp size={14} />} onClick={() => file.current?.click()}>{tr("Open a compose file…")}</Button>
              <Button icon={<FileUp size={14} />} onClick={() => envFile.current?.click()}>{tr("Open a .env file…")}</Button>
              <input ref={file} type="file" accept=".yml,.yaml,text/yaml,text/plain" className="hidden" onChange={(e) => { open(e.target.files?.[0], setCompose); e.target.value = ""; }} />
              <input ref={envFile} type="file" className="hidden" onChange={(e) => { open(e.target.files?.[0], setEnv); e.target.value = ""; }} />
            </div>
            <div className="text-[12.5px] text-muted" data-puid-hint>
              {myIds ? tr("Apps that ask for PUID and PGID save their files as you with PUID={0} and PGID={1} (account {2}).", myIds.uid, myIds.gid, ids.data!.user) : tr("Apps that ask for PUID and PGID save their files as that user and group (1000 is the first account).")}
            </div>
            {runWarn.length > 0 && <Notice tone="warn">{tr("These options of the command were not carried over: {0}", runWarn.join(" "))}</Notice>}
            <ComposeEditor key={ek} stack="" compose={compose} env={env} onCompose={setCompose} onEnv={setEnv} issue={issue} onIssue={setIssue} height="42vh" />
          </>
        )}
        {(mode === "url" || mode === "git") && (
          <div className="space-y-4">
            <NameField value={name} onChange={setName} />
            <Field label={mode === "git" ? tr("Repository address") : tr("Address of the compose file")} hint={mode === "git" ? tr("https address of a public repository, e.g. https://github.com/user/project.git") : tr("e.g. the raw address of a docker-compose.yml")}>
              <Input className="mono" value={src.url} onChange={(e) => setSrc({ ...src, url: e.target.value })} />
            </Field>
            {mode === "git" && (
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={tr("Branch (optional)")}><Input className="mono" placeholder="main" value={src.branch} onChange={(e) => setSrc({ ...src, branch: e.target.value })} /></Field>
                <Field label={tr("Compose file path (optional)")} hint={tr("Default: compose.yaml or docker-compose.yml at the root")}><Input className="mono" placeholder="deploy/compose.yaml" value={src.path} onChange={(e) => setSrc({ ...src, path: e.target.value })} /></Field>
              </div>
            )}
            <Notice>{tr("The file is checked like a pasted one before anything starts. Read it before deploying: a compose file can give an app access to the whole NAS.")}</Notice>
            <SyncOptions pull={pull} setPull={setPull} webhook={webhook} setWebhook={setWebhook} showPull />
          </div>
        )}
        {mode === "run" && (
          <Field label={tr("docker run command")} hint={tr("Paste the command given by the app's documentation: it becomes a compose file you can check and change before saving.")}>
            <textarea spellCheck={false} className="input mono h-40 resize-y" placeholder="docker run -d --name app -p 8080:80 -v /srv/strata/app:/data image:tag" value={run} onChange={(e) => setRun(e.target.value)} />
          </Field>
        )}
        {mode === "adopt" && <AdoptList onDone={onClose} />}
        {mode === "restore" && (
          <div className="space-y-4">
            <Field label={tr("Backup folder")} hint={tr("The folder of the stack inside a backup (stacks/<name>, with manifest.json). Restore a restic backup into a folder first.")}>
              <FolderPicker value={restore.path} onChange={(v) => setRestore({ ...restore, path: v })} allowShare={false} />
            </Field>
            <Field label={tr("New name (optional)")} hint={tr("Empty: the name of the backed-up stack")}><Input value={restore.name} onChange={(e) => setRestore({ ...restore, name: e.target.value.toLowerCase() })} /></Field>
            <Switch checked={restore.overwrite} onChange={(v) => setRestore({ ...restore, overwrite: v })} label={tr("Replace volumes and folders that already hold data")} />
            <div className="text-muted text-[12.5px]">{tr("The stack is restored stopped: start it from its page.")}</div>
          </div>
        )}
      </div>
    </Modal>
  );
}
