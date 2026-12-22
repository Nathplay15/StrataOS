// One compose stack: its services (status, health, ports, CPU/RAM, logs,
// console, start/stop of one service), combined logs with search, the
// compose editor, and in advanced mode its history (diff, rollback), deploy
// options, profiles, automatic updates, source (Git/URL, webhook), backup
// and clone. Backend: api/h_docker_stacks.go.
import { useMemo, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDownToLine, ArrowLeft, Copy, ExternalLink, FileText, GitBranch, History, Package, Play, RefreshCw, RotateCw, Save, Square, SquareTerminal, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { ContainerStats } from "../../lib/types";
import { ago, bytes, cx, dateTime } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { lineDiff } from "../../lib/linediff";
import { secretName } from "../../lib/envfile";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { copyText } from "../../lib/clipboard";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, Health, IconButton, Input, Notice, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../../components/ui";
import { FolderPicker } from "../../components/FolderPicker";
import { describeCron, fromCron, ScheduleEditor, toCron, type Plan } from "../system/Schedules";
import { DockerGuard, LogsModal, ShellModal } from "./Containers";
import { ComposeEditor } from "./ComposeEditor";
import type { ComposeIssue, HistoryEntry, HistoryVersion, ServiceContainer, StackDetail, StackServices } from "./stackTypes";
import { stackNameOK } from "./stackTypes";

type Tab = "services" | "logs" | "compose" | "history" | "settings";

function ServicesTab({ name }: { name: string }) {
  const { data, isLoading, error } = useQuery({ queryKey: ["stack-services", name], queryFn: () => api.get<StackServices>(`/api/docker/stacks/${name}/services`), refetchInterval: 5000 });
  const stats = useQuery({ queryKey: ["container-stats"], queryFn: () => api.get<Record<string, ContainerStats>>("/api/docker/stats"), refetchInterval: 5000 });
  const act = useAction((p: { svc: string; action: string }) => api.post(`/api/docker/stacks/${name}/services/${encodeURIComponent(p.svc)}/${p.action}`));
  const [logs, setLogs] = useState<ServiceContainer | null>(null);
  const [shell, setShell] = useState<ServiceContainer | null>(null);
  const host = location.hostname;
  if (isLoading) return <Spinner />;
  return (
    <Card pad={false}>
      <ErrorBox error={error} />
      {data?.error && <div className="p-4"><Notice tone="warn">{data.error}</Notice></div>}
      {!data?.services.length ? <Empty icon={<Package />} title={tr("No services")} /> : (
        <div className="overflow-x-auto">
          <table className="table">
            <thead><tr><th>{tr("Service")}</th><th>{tr("Status")}</th><th>{tr("Ports")}</th><th>CPU</th><th>{tr("Memory")}</th><th /></tr></thead>
            <tbody>
              {data.services.map((s) => {
                const c = s.containers[0];
                const running = s.containers.some((x) => x.state === "running");
                const cpu = s.containers.reduce((a, x) => a + (stats.data?.[x.id]?.cpuPercent ?? 0), 0);
                const mem = s.containers.reduce((a, x) => a + (stats.data?.[x.id]?.memUsage ?? 0), 0);
                return (
                  <tr key={s.name}>
                    <td>
                      <div className="font-medium">{s.name}</div>
                      <div className="mono text-muted max-w-[260px] truncate text-[11.5px]" title={s.image}>{s.build ? tr("built from a Dockerfile") : s.image}</div>
                      {s.profiles.length > 0 && <div className="mt-1 flex gap-1">{s.profiles.map((p) => <Badge key={p}>{p}</Badge>)}</div>}
                    </td>
                    <td>
                      {c ? (
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Health value={c.state} />
                          {c.health === "healthy" && <Badge tone="ok">{tr("Healthy")}</Badge>}
                          {c.health === "unhealthy" && <Badge tone="danger">{tr("Unhealthy")}</Badge>}
                          {c.health === "starting" && <Badge tone="warn">{tr("Starting")}</Badge>}
                          {s.containers.length > 1 && <Badge>×{s.containers.length}</Badge>}
                        </div>
                      ) : <span className="text-muted text-[12.5px]">{tr("Not created")}</span>}
                      {c && <div className="text-muted text-[11.5px]">{c.status}</div>}
                    </td>
                    <td>
                      <div className="flex flex-wrap gap-1">
                        {s.ports.map((p) => p.protocol === "tcp" ? (
                          <a key={`${p.host}${p.protocol}`} href={`http://${host}:${p.host}`} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 rounded-md bg-accent-soft px-1.5 py-0.5 text-[11.5px] text-accent hover:underline">{p.host}<ExternalLink size={10} /></a>
                        ) : <Badge key={`${p.host}${p.protocol}`}>{p.host}/{p.protocol}</Badge>)}
                      </div>
                    </td>
                    <td className="text-[12.5px]">{running ? `${cpu.toFixed(1)} %` : "—"}</td>
                    <td className="text-[12.5px]">{running ? bytes(mem) : "—"}</td>
                    <td className="whitespace-nowrap text-right">
                      {running ? (
                        <>
                          <IconButton title={tr("Stop")} onClick={() => act.mutate({ svc: s.name, action: "stop" })}><Square size={15} /></IconButton>
                          <IconButton title={tr("Restart")} onClick={() => act.mutate({ svc: s.name, action: "restart" })}><RotateCw size={15} /></IconButton>
                          {c && <IconButton title={tr("Console")} onClick={() => setShell(c)}><SquareTerminal size={15} /></IconButton>}
                        </>
                      ) : <IconButton title={tr("Start")} onClick={() => act.mutate({ svc: s.name, action: "start" })}><Play size={15} /></IconButton>}
                      {c && <IconButton title={tr("Logs")} onClick={() => setLogs(c)}><FileText size={15} /></IconButton>}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {logs && <LogsModal id={logs.id} title={logs.name} onClose={() => setLogs(null)} />}
      {shell && <ShellModal id={shell.id} title={shell.name} onClose={() => setShell(null)} />}
    </Card>
  );
}

function LogsTab({ name }: { name: string }) {
  const svcs = useQuery({ queryKey: ["stack-services", name], queryFn: () => api.get<StackServices>(`/api/docker/stacks/${name}/services`) });
  const [service, setService] = useState("");
  const [search, setSearch] = useState("");
  const [live, setLive] = useState(true);
  const { data, isLoading, refetch, isFetching } = useQuery({
    queryKey: ["stack-logs", name, service],
    queryFn: () => api.get<{ logs: string }>(`/api/docker/stacks/${name}/logs?tail=1000${service ? `&service=${encodeURIComponent(service)}` : ""}`),
    refetchInterval: live ? 5000 : false,
  });
  const lines = useMemo(() => {
    const all = (data?.logs ?? "").split("\n").filter((l) => l.trim());
    const q = search.trim().toLowerCase();
    return q ? all.filter((l) => l.toLowerCase().includes(q)) : all;
  }, [data, search]);
  return (
    <Card>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <Select className="!w-auto" aria-label={tr("Service")} value={service} onChange={(e) => setService(e.target.value)}>
          <option value="">{tr("All services")}</option>
          {svcs.data?.services.map((s) => <option key={s.name} value={s.name}>{s.name}</option>)}
        </Select>
        <Input className="!w-60" placeholder={tr("Search the logs…")} value={search} onChange={(e) => setSearch(e.target.value)} />
        <Switch checked={live} onChange={setLive} label={tr("Refresh every 5 s")} />
        <Button size="sm" icon={<RefreshCw size={13} />} loading={isFetching} onClick={() => refetch()}>{tr("Refresh")}</Button>
        {search && <span className="text-muted text-[12px]">{tr("{0} matching lines", lines.length)}</span>}
      </div>
      {isLoading ? <Spinner /> : (
        <pre className="mono h-[60vh] overflow-auto whitespace-pre-wrap break-all rounded-xl bg-[#0b0f1c] p-3 text-[12px] text-[#cbd3e6]">
          {lines.length ? lines.join("\n") : tr("(no log)")}
        </pre>
      )}
    </Card>
  );
}

function ComposeTab({ name, detail, advanced }: { name: string; detail: StackDetail; advanced: boolean }) {
  const [compose, setCompose] = useState(detail.compose);
  const [env, setEnv] = useState(detail.env);
  const [dockerfile, setDockerfile] = useState(detail.dockerfile);
  const [issue, setIssue] = useState<ComposeIssue | null>(null);
  const save = useAction(async (deploy: boolean) => {
    const is = await api.post<{ ok: boolean; issue: ComposeIssue | null }>("/api/docker/stacks/validate", { name, compose, env });
    if (!is.ok) {
      setIssue(is.issue);
      throw new Error(is.issue?.message ?? tr("Invalid compose file"));
    }
    setIssue(null);
    if (advanced && dockerfile !== detail.dockerfile) await api.put(`/api/docker/stacks/${name}/dockerfile`, { dockerfile });
    return api.put(`/api/docker/stacks/${name}`, { compose, env, deploy });
  }, { success: tr("Stack saved") });
  const dirty = compose !== detail.compose || env !== detail.env || dockerfile !== detail.dockerfile;
  return (
    <Card>
      {detail.source?.type === "git" && <div className="mb-3"><Notice>{tr("This stack comes from a Git repository: a change there replaces this compose file at the next pull (the .env is kept).")}</Notice></div>}
      <ComposeEditor stack={name} compose={compose} env={env} dockerfile={dockerfile} onCompose={setCompose} onEnv={setEnv} onDockerfile={advanced ? setDockerfile : undefined} issue={issue} onIssue={setIssue} />
      <div className="mt-4 flex flex-wrap justify-end gap-2">
        <Button icon={<Save size={14} />} disabled={!dirty} loading={save.isPending} onClick={() => save.mutate(false)}>{tr("Save")}</Button>
        <Button variant="primary" loading={save.isPending} onClick={() => save.mutate(true)}>{tr("Save and deploy")}</Button>
      </div>
    </Card>
  );
}

/** Masks the values of secret variables in .env lines shown in a diff. */
const maskEnv = (t: string) => t.split("\n").map((l) => { const i = l.indexOf("="); return i > 0 && secretName(l.slice(0, i)) && l.slice(i + 1) ? `${l.slice(0, i)}=••••••` : l; }).join("\n");

function Diff({ a, b }: { a: string; b: string }) {
  const d = lineDiff(a, b);
  if (d.every((l) => l.op === "same")) return <div className="text-muted text-[12.5px]">{tr("No difference.")}</div>;
  return (
    <pre className="mono max-h-[45vh] overflow-auto rounded-xl border border-line text-[12px]">
      {d.map((l, i) => (
        <div key={i} className={cx("px-2 whitespace-pre-wrap", l.op === "add" && "bg-ok/15 text-ok", l.op === "del" && "bg-danger/15 text-danger")}>
          {l.op === "add" ? "+ " : l.op === "del" ? "- " : "  "}{l.text}
        </div>
      ))}
    </pre>
  );
}

function HistoryTab({ name, detail }: { name: string; detail: StackDetail }) {
  const { confirm } = useUI();
  const { data, isLoading } = useQuery({ queryKey: ["stack-history", name], queryFn: () => api.get<HistoryEntry[]>(`/api/docker/stacks/${name}/history`) });
  const [sel, setSel] = useState<string | null>(null);
  const version = useQuery({ queryKey: ["stack-history", name, sel], queryFn: () => api.get<HistoryVersion>(`/api/docker/stacks/${name}/history/${sel}`), enabled: !!sel });
  const restore = useAction((p: { id: string; deploy: boolean }) => api.post(`/api/docker/stacks/${name}/history/${p.id}/restore`, { deploy: p.deploy }), { success: tr("Earlier version restored") });
  if (isLoading) return <Spinner />;
  return (
    <div className="grid gap-4 lg:grid-cols-[280px_1fr]">
      <Card pad={false} title={tr("Earlier versions")}>
        {!data?.length ? <div className="p-4"><Empty icon={<History />} title={tr("No earlier version")} text={tr("Each saved change keeps the previous compose file and .env here (the last 30).")} /></div> : (
          <div className="divide-y divide-line">
            {data.map((h) => (
              <button key={h.id} className={cx("block w-full px-4 py-2.5 text-left text-[13px] hover:bg-panel-2", sel === h.id && "bg-accent-soft")} onClick={() => setSel(h.id)}>
                <div>{dateTime(h.at)}</div>
                <div className="text-muted text-[11.5px]">{ago(h.at)} · {bytes(h.size)}</div>
              </button>
            ))}
          </div>
        )}
      </Card>
      <Card title={sel ? tr("Changes since this version") : tr("Choose a version")} actions={sel && version.data && (
        <div className="flex gap-2">
          <Button size="sm" loading={restore.isPending} onClick={async () => { if (await confirm({ title: tr("Go back to this version?"), text: tr("The current compose file is kept in the history.") })) restore.mutate({ id: sel, deploy: false }); }}>{tr("Restore")}</Button>
          <Button size="sm" variant="primary" loading={restore.isPending} onClick={async () => { if (await confirm({ title: tr("Go back to this version?"), text: tr("The current compose file is kept in the history.") })) restore.mutate({ id: sel, deploy: true }); }}>{tr("Restore and deploy")}</Button>
        </div>
      )}>
        {!sel ? <div className="text-muted text-[12.5px]">{tr("Pick a version to see what changed since then (red: removed since, green: added since).")}</div> : version.isLoading ? <Spinner /> : version.data && (
          <div className="space-y-4">
            <div><div className="mb-1 text-[12.5px] font-medium">compose.yaml</div><Diff a={version.data.compose} b={detail.compose} /></div>
            <div><div className="mb-1 text-[12.5px] font-medium">.env</div><Diff a={maskEnv(version.data.env)} b={maskEnv(detail.env)} /></div>
          </div>
        )}
      </Card>
    </div>
  );
}

function SettingsTab({ name, detail }: { name: string; detail: StackDetail }) {
  const { confirm, toast } = useUI();
  const qc = useQueryClient();
  const svcs = useQuery({ queryKey: ["stack-services", name], queryFn: () => api.get<StackServices>(`/api/docker/stacks/${name}/services`) });
  const [opts, setOpts] = useState({ pull: false, recreate: false, build: false });
  const deploy = useAction(() => api.post(`/api/docker/stacks/${name}/deploy`, opts));
  const down = useAction((volumes: boolean) => api.post(`/api/docker/stacks/${name}/down`, { volumes }));
  const [profiles, setProfiles] = useState<string[]>(detail.profiles);
  const saveProfiles = useAction(() => api.put(`/api/docker/stacks/${name}/profiles`, { profiles }), { success: tr("Profiles saved") });
  const [au, setAu] = useState({ enabled: !!detail.autoUpdate, notifyOnly: !!detail.autoUpdate?.notifyOnly, plan: fromCron(detail.autoUpdate?.cron || "0 4 * * *") as Plan });
  const saveAu = useAction(() => api.put(`/api/docker/stacks/${name}/autoupdate`, { enabled: au.enabled, notifyOnly: au.notifyOnly, cron: toCron(au.plan) }), { success: tr("Automatic updates saved") });
  const src = detail.source;
  const [pull, setPull] = useState({ on: !!src?.autoPull, plan: fromCron(src?.autoPull || "*/15 * * * *") as Plan });
  const [secret, setSecret] = useState("");
  const saveSource = useAction((webhook: "keep" | "new" | "off") => api.put<{ secret: string }>(`/api/docker/stacks/${name}/source`, { autoPull: pull.on ? toCron(pull.plan) : "", webhook }), {
    success: tr("Saved"),
    onDone: (r) => { if (r.secret) setSecret(r.secret); },
  });
  const pullNow = useAction(() => api.post(`/api/docker/stacks/${name}/pull-source`));
  const [backupTo, setBackupTo] = useState("");
  const [live, setLive] = useState(false);
  const backup = useAction(() => api.post(`/api/docker/stacks/${name}/backup`, { path: backupTo, live }));
  const [clone, setClone] = useState({ name: `${name}-copy`.slice(0, 63), data: true });
  const doClone = useAction(() => api.post(`/api/docker/stacks/${name}/clone`, clone), { onDone: () => qc.invalidateQueries({ queryKey: ["stacks"] }) });
  const hookURL = `${location.origin}/api/docker/hooks/${name}`;
  return (
    <div className="grid gap-4 xl:grid-cols-2">
      <Card title={tr("Deploy")}>
        <div className="space-y-2">
          <Checkbox checked={opts.pull} onChange={(v) => setOpts({ ...opts, pull: v })} label={tr("Pull the images again first")} />
          <Checkbox checked={opts.recreate} onChange={(v) => setOpts({ ...opts, recreate: v })} label={tr("Recreate the containers even when nothing changed")} />
          <Checkbox checked={opts.build} onChange={(v) => setOpts({ ...opts, build: v })} label={tr("Build the images that have a Dockerfile")} />
        </div>
        <div className="mt-4 flex flex-wrap gap-2">
          <Button variant="primary" icon={<Play size={14} />} loading={deploy.isPending} onClick={() => deploy.mutate()}>{tr("Deploy")}</Button>
          <Button loading={down.isPending} onClick={async () => { if (await confirm({ title: tr("Take the stack down?"), text: tr("Its containers and networks are removed; named volumes and folders are kept. Deploy brings it back.") })) down.mutate(false); }}>{tr("Down (keep volumes)")}</Button>
          <Button variant="danger" loading={down.isPending} onClick={async () => { if (await confirm({ title: tr("Take the stack down and delete its volumes?"), text: tr("The data kept in its named Docker volumes is lost. Folders of the NAS are kept."), danger: true, typeToConfirm: name })) down.mutate(true); }}>{tr("Down and remove volumes")}</Button>
        </div>
      </Card>

      <Card title={tr("Profiles")}>
        {!svcs.data?.profiles.length ? <div className="text-muted text-[12.5px]">{tr("This compose file has no profiles (services with \"profiles:\" start only when their profile is on).")}</div> : (
          <>
            <div className="grid gap-2 sm:grid-cols-2">
              {svcs.data.profiles.map((p) => <Checkbox key={p} checked={profiles.includes(p)} onChange={(v) => setProfiles(v ? [...profiles, p] : profiles.filter((x) => x !== p))} label={p} />)}
            </div>
            <div className="mt-3 flex justify-end"><Button size="sm" loading={saveProfiles.isPending} onClick={() => saveProfiles.mutate()}>{tr("Save")}</Button></div>
          </>
        )}
      </Card>

      <Card title={tr("Automatic updates")}>
        <Switch checked={au.enabled} onChange={(v) => setAu({ ...au, enabled: v })} label={tr("Check the images of this stack on a schedule")} hint={tr("When the app does not come back running and healthy after an update, the previous images are put back automatically.")} />
        {au.enabled && (
          <div className="mt-3 space-y-3">
            <ScheduleEditor plan={au.plan} onChange={(p) => setAu({ ...au, plan: p })} />
            <Switch checked={au.notifyOnly} onChange={(v) => setAu({ ...au, notifyOnly: v })} label={tr("Only notify me (do not update)")} />
          </div>
        )}
        {detail.autoUpdate?.last && <div className="text-muted mt-2 text-[12px]">{tr("Last check {0}: {1}", ago(detail.autoUpdate.last), autoResult(detail.autoUpdate.result))}</div>}
        <div className="mt-3 flex justify-end"><Button size="sm" loading={saveAu.isPending} onClick={() => saveAu.mutate()}>{tr("Save")}</Button></div>
      </Card>

      <Card title={tr("Source and webhook")}>
        <div className="space-y-3 text-[13px]">
          {src?.type === "git" || src?.type === "url" ? (
            <>
              <div className="flex items-center gap-2"><GitBranch size={14} className="text-muted" /><span className="mono break-all">{src.url}</span>{src.branch && <Badge>{src.branch}</Badge>}</div>
              {src.path && <div className="text-muted text-[12px]">{tr("File: {0}", src.path)}</div>}
              {src.pulled && <div className="text-muted text-[12px]">{tr("Fetched {0}", ago(src.pulled))}{src.commit && <> · <span className="mono">{src.commit.slice(0, 10)}</span></>}</div>}
              {src.error && <Notice tone="warn">{src.error}</Notice>}
              <Switch checked={pull.on} onChange={(v) => setPull({ ...pull, on: v })} label={tr("Fetch it again on a schedule (a change is deployed)")} />
              {pull.on && <ScheduleEditor plan={pull.plan} onChange={(p) => setPull({ ...pull, plan: p })} />}
              <div className="flex gap-2">
                <Button size="sm" loading={saveSource.isPending} onClick={() => saveSource.mutate("keep")}>{tr("Save")}</Button>
                <Button size="sm" icon={<RefreshCw size={13} />} loading={pullNow.isPending} onClick={() => pullNow.mutate()}>{tr("Fetch and deploy now")}</Button>
              </div>
            </>
          ) : <div className="text-muted text-[12.5px]">{tr("This stack was written on the NAS. A webhook can still redeploy it (pulling its images again).")}</div>}
          <div className="border-t border-line pt-3">
            <div className="mb-2 font-medium">{tr("Deploy webhook")}</div>
            <div className="text-muted mb-2 text-[12.5px]">{tr("A Git host or a CI job calls this address after a change: the stack is fetched again and redeployed. Keep the secret private.")}</div>
            {detail.webhook || secret ? (
              <>
                <div className="flex items-center gap-2">
                  <Input readOnly className="mono" value={secret ? `${hookURL}?token=${secret}` : `${hookURL}?token=••••••`} />
                  {secret && <IconButton title={tr("Copy")} onClick={() => { void copyText(`${hookURL}?token=${secret}`); toast(tr("Copied")); }}><Copy size={15} /></IconButton>}
                </div>
                {secret && <div className="text-warn mt-1 text-[12px]">{tr("The secret is shown only now. For GitHub or Gitea, put it in the webhook's \"Secret\" field and use the address without ?token=.")}</div>}
                <div className="mt-2 flex gap-2">
                  <Button size="sm" onClick={() => saveSource.mutate("new")}>{tr("New secret")}</Button>
                  <Button size="sm" variant="ghost" className="text-danger" onClick={() => { setSecret(""); saveSource.mutate("off"); }}>{tr("Turn off")}</Button>
                </div>
              </>
            ) : <Button size="sm" onClick={() => saveSource.mutate("new")}>{tr("Turn on the webhook")}</Button>}
          </div>
        </div>
      </Card>

      <Card title={tr("Backup and copy")}>
        <div className="space-y-3">
          <div className="text-muted text-[12.5px]">{tr("For regular backups, add the stack to a backup task (Backup page). Here: a one-off copy into a folder of the NAS, restorable with New stack → Restore a backup.")}</div>
          <Field label={tr("Folder")}><FolderPicker value={backupTo} onChange={setBackupTo} /></Field>
          <Switch checked={live} onChange={setLive} label={tr("Copy it running (otherwise the stack stops during the copy)")} />
          <Button size="sm" disabled={!backupTo} loading={backup.isPending} onClick={() => backup.mutate()}>{tr("Back up now")}</Button>
        </div>
        <div className="mt-4 space-y-3 border-t border-line pt-4">
          <Field label={tr("Copy as a new stack")} hint={tr("The copy is not started: change its ports and container names first (the job log lists them).")}>
            <Input value={clone.name} onChange={(e) => setClone({ ...clone, name: e.target.value.toLowerCase() })} />
          </Field>
          <Switch checked={clone.data} onChange={(v) => setClone({ ...clone, data: v })} label={tr("Copy the data too (volumes and app folders)")} hint={tr("Otherwise the copy uses the same folders as this stack.")} />
          <Button size="sm" icon={<Copy size={13} />} disabled={!stackNameOK(clone.name) || clone.name === name} loading={doClone.isPending} onClick={() => doClone.mutate()}>{tr("Copy")}</Button>
        </div>
      </Card>
    </div>
  );
}

function autoResult(r?: string) {
  if (!r || r === "current") return tr("up to date");
  if (r === "updated") return tr("updated");
  if (r === "failed") return tr("failed, previous images restored");
  return tr("update available");
}

export default function StackPage() {
  const { name = "" } = useParams();
  const nav = useNavigate();
  const { confirm } = useUI();
  const ui = useUILevel();
  const advanced = !simpleMode(ui);
  const [tab, setTab] = useState<Tab>("services");
  const { data, isLoading, error } = useQuery({ queryKey: ["stack", name], queryFn: () => api.get<StackDetail>(`/api/docker/stacks/${name}`), refetchInterval: 10000 });
  const act = useAction((action: string) => api.post(`/api/docker/stacks/${name}/${action}`));
  const del = useAction(() => api.del(`/api/docker/stacks/${name}?volumes=1`), { success: tr("Stack deleted"), onDone: () => nav("/docker/stacks") });
  const tabs: { id: Tab; label: string }[] = [{ id: "services", label: tr("Services") }, { id: "logs", label: tr("Logs") }, { id: "compose", label: tr("Compose file") }];
  if (advanced) tabs.push({ id: "history", label: tr("History") }, { id: "settings", label: tr("Deploy and settings") });
  return (
    <div>
      <PageHeader title={name} subtitle={tr("Compose stack")} icon={<Package size={20} />} actions={<>
        <Button variant="ghost" icon={<ArrowLeft size={14} />} onClick={() => nav("/docker/stacks")}>{tr("All stacks")}</Button>
        {data?.status === "stopped" ? <Button icon={<Play size={14} />} onClick={() => act.mutate("up")}>{tr("Start")}</Button> : <>
          <Button icon={<Square size={14} />} onClick={() => act.mutate("stop")}>{tr("Stop")}</Button>
          <Button icon={<RotateCw size={14} />} onClick={() => act.mutate("restart")}>{tr("Restart")}</Button>
        </>}
        <Button icon={<ArrowDownToLine size={14} />} onClick={() => act.mutate("update")}>{tr("Update images")}</Button>
        <IconButton title={tr("Delete")} className="hover:!text-danger" onClick={async () => { if (await confirm({ title: tr("Delete stack {0}?", name), text: tr("Containers and networks will be deleted. Named Docker volumes too; folders mounted from /srv/strata are kept."), danger: true, typeToConfirm: name })) del.mutate(); }}><Trash2 size={16} /></IconButton>
      </>} />
      <DockerGuard>
        <ErrorBox error={error} />
        {isLoading ? <Spinner /> : data && (
          <>
            <div className="mb-4 flex flex-wrap items-center gap-2 text-[12.5px] text-muted">
              <Health value={data.status} />
              <span>{tr("modified {0}", ago(data.modifiedAt))}</span>
              {data.source?.type === "git" && <Badge tone="accent"><GitBranch size={11} /> Git</Badge>}
              {data.autoUpdate && <Badge tone="accent">{tr("Auto-update: {0}", describeCron(data.autoUpdate.cron))}</Badge>}
              {data.profiles.length > 0 && <Badge>{tr("Profiles: {0}", data.profiles.join(", "))}</Badge>}
              {data.projectDir?.startsWith("/") && <Badge title={data.projectDir}>{tr("Adopted")}</Badge>}
            </div>
            <Tabs value={tab} onChange={setTab} tabs={tabs} />
            <div className="mt-4">
              {tab === "services" && <ServicesTab name={name} />}
              {tab === "logs" && <LogsTab name={name} />}
              {tab === "compose" && <ComposeTab key={data.compose + data.env} name={name} detail={data} advanced={advanced} />}
              {tab === "history" && <HistoryTab name={name} detail={data} />}
              {tab === "settings" && <SettingsTab name={name} detail={data} />}
            </div>
          </>
        )}
      </DockerGuard>
    </div>
  );
}
