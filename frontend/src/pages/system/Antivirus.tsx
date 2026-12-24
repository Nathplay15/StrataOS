import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Bug, CalendarClock, ExternalLink, LayoutGrid, Play, Plug, Plus, RotateCcw, ShieldAlert, ShieldCheck, Trash2, Unlock } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { ago, bytes, dateTime } from "../../lib/format";
import type { Schedule } from "../../lib/types";
import { AppLink } from "../../components/AppLink";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, useUI } from "../../components/ui";
import { srv, tr } from "../../lib/i18n";
import { describeCron, fromCron, ScheduleEditor, toCron, type Plan } from "./Schedules";
import { SideMenuApp, Tile } from "./module";

type Item = { id: string; path: string; virus: string; size: number; date: string };
type Data = { status: { installed: boolean; version: string }; quarantine: Item[] };

const useAV = () => useQuery({ queryKey: ["antivirus"], queryFn: () => api.get<Data>("/api/antivirus"), refetchInterval: 15000 });
const useScans = () => useQuery({ queryKey: ["schedules"], queryFn: () => api.get<Schedule[]>("/api/schedules"), refetchInterval: 10000, select: (l) => l.filter((s) => s.type === "antivirus") });

/** Antivirus app: overview, scheduled scans, quarantine, ransomware protection.
 *  Also the Control Panel's antivirus entry (route /system/antivirus). */
export default function Antivirus() {
  const { data, isLoading, error } = useAV();
  const install = useAction(() => api.post("/api/system/components/antivirus/install"));
  const head = { title: tr("Antivirus"), subtitle: tr("Scan shared folders with ClamAV and protect them from ransomware"), icon: <ShieldCheck size={20} /> };
  if (isLoading || !data) return <div><PageHeader {...head} /><ErrorBox error={error} /><Spinner /></div>;
  if (!data.status.installed) {
    return (
      <div>
        <PageHeader {...head} />
        <Card><Empty icon={<Plug />} title={tr("ClamAV is not installed")} text={tr("Virus signatures are then updated automatically several times a day.")} action={<Button variant="primary" loading={install.isPending} onClick={() => install.mutate()}>{tr("Install")}</Button>} /></Card>
        <div className="mt-5"><RansomwareCard /></div>
      </div>
    );
  }
  return (
    <SideMenuApp label={tr("Antivirus")} {...head} items={[
      { id: "overview", label: tr("Overview"), icon: <LayoutGrid size={16} />, render: (go) => <AVOverview data={data} go={go} /> },
      { id: "scans", label: tr("Scheduled scans"), icon: <CalendarClock size={16} />, render: () => <Scans /> },
      { id: "quarantine", label: tr("Quarantine"), icon: <Bug size={16} />, render: () => <Quarantine data={data} /> },
      { id: "ransomware", label: tr("Ransomware protection"), icon: <ShieldAlert size={16} />, render: () => <RansomwareCard /> },
    ]} />
  );
}

function lastRun(scans: Schedule[]) {
  return scans.flatMap((s) => s.history.map((h) => ({ ...h, name: s.name }))).sort((x, y) => y.started.localeCompare(x.started))[0];
}

function AVOverview({ data, go }: { data: Data; go: (id: string) => void }) {
  const scans = useScans().data ?? [];
  const rw = useQuery({ queryKey: ["ransomware"], queryFn: () => api.get<Ransom>("/api/ransomware"), refetchInterval: 10000 }).data;
  const [version, db, dbDate] = data.status.version.split("/");
  const run = lastRun(scans);
  const q = data.quarantine.length;
  return (
    <div className="space-y-5">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Tile label={tr("Ransomware protection")} icon={<ShieldAlert size={13} />} value={rw ? (rw.enabled ? tr("On") : tr("Off")) : "—"} tone={rw ? (rw.enabled ? "ok" : "warn") : undefined} />
        <Tile label={tr("Scheduled scans")} icon={<CalendarClock size={13} />} value={scans.filter((s) => s.enabled).length} tone={scans.some((s) => s.enabled) ? "ok" : "warn"} />
        <Tile label={tr("Last scan")} value={run ? ago(run.started) : tr("Never")} sub={run ? (run.status === "success" ? tr("Completed") : srv(run.message)) : undefined} tone={run && run.status !== "success" ? "warn" : undefined} />
        <Tile label={tr("Files in quarantine")} icon={<Bug size={13} />} value={q} tone={q ? "danger" : "ok"} />
      </div>
      {!scans.some((s) => s.enabled) && <Notice tone="warn">{tr("No scan is scheduled: files are only checked when you run a scan. Schedule one at night.")}</Notice>}
      <Card title={tr("Quick access")}>
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" icon={<CalendarClock size={15} />} onClick={() => go("scans")}>{tr("Scheduled scans")}</Button>
          <Button icon={<Bug size={15} />} onClick={() => go("quarantine")}>{tr("Quarantine")}</Button>
          <Button icon={<ShieldAlert size={15} />} onClick={() => go("ransomware")}>{tr("Ransomware protection")}</Button>
        </div>
      </Card>
      <Card title={tr("Engine")}>
        <div className="grid gap-4 text-[13px] sm:grid-cols-3">
          <div><div className="text-muted text-[12px]">{tr("Version")}</div><div>{version}</div></div>
          <div><div className="text-muted text-[12px]">{tr("Signature database")}</div><div>{db ?? "—"}</div></div>
          <div><div className="text-muted text-[12px]">{tr("Updated")}</div><div>{dbDate ?? "—"}</div></div>
        </div>
        <p className="mt-3 text-[12px] text-muted">{tr("Virus signatures are then updated automatically several times a day.")}</p>
      </Card>
    </div>
  );
}

/** Scheduled antivirus scans (scheduled tasks of type "Antivirus scan"). */
function Scans() {
  const { confirm } = useUI();
  const { data, isLoading, error } = useScans();
  const [create, setCreate] = useState(false);
  const runNow = useAction((id: string) => api.post(`/api/schedules/${id}/run`), { success: tr("Scan started") });
  const toggle = useAction((s: Schedule) => api.put(`/api/schedules/${s.id}`, { ...s, enabled: !s.enabled }));
  const del = useAction((id: string) => api.del(`/api/schedules/${id}`), { success: tr("Deleted") });
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-[12.5px] text-muted">{tr("Scans run at low priority so the NAS stays responsive. Avoid running them during big backups.")}</p>
        <div className="flex flex-wrap gap-2">
          <AppLink to="/system/schedules"><Button icon={<ExternalLink size={14} />}>{tr("Scheduled tasks")}</Button></AppLink>
          <Button variant="primary" icon={<Plus size={15} />} onClick={() => setCreate(true)}>{tr("Create")}</Button>
        </div>
      </div>
      <ErrorBox error={error || runNow.error || toggle.error || del.error} />
      <Card pad={false}>
        {isLoading ? <Spinner /> : !data?.length ? <Empty icon={<CalendarClock />} title={tr("No scheduled scan")} text={tr("Create a scan to check your files regularly, for example every night.")} action={<Button variant="primary" icon={<Plus size={15} />} onClick={() => setCreate(true)}>{tr("Create")}</Button>} /> : (
          <div className="overflow-x-auto">
            <table className="table">
              <thead><tr><th>{tr("Name")}</th><th>{tr("What")}</th><th>{tr("When")}</th><th>{tr("Last scan")}</th><th>{tr("Enabled")}</th><th /></tr></thead>
              <tbody>
                {data.map((s) => {
                  const h = s.history[s.history.length - 1];
                  return (
                    <tr key={s.id}>
                      <td className="font-medium">{s.name}</td>
                      <td>{s.target === "all" ? tr("All storage") : <span className="mono text-[12px]">{s.target}</span>}</td>
                      <td className="text-[12.5px]">{describeCron(s.cron)}</td>
                      <td>{h ? <Badge tone={h.status === "success" ? "ok" : "danger"} title={srv(h.message)}>{ago(h.started)}</Badge> : <span className="text-muted">—</span>}</td>
                      <td><Switch aria-label={tr("Enabled")} checked={s.enabled} onChange={() => toggle.mutate(s)} /></td>
                      <td className="whitespace-nowrap text-right">
                        <IconButton title={tr("Scan now")} onClick={() => runNow.mutate(s.id)}><Play size={15} /></IconButton>
                        <IconButton title={tr("Delete")} className="hover:!text-danger" onClick={async () => { if (await confirm({ title: tr("Delete this scan?"), text: s.name, danger: true })) del.mutate(s.id); }}><Trash2 size={15} /></IconButton>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      {create && <ScanModal onClose={() => setCreate(false)} />}
    </div>
  );
}

function ScanModal({ onClose }: { onClose: () => void }) {
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<{ name: string; path: string }[]>("/api/shares") });
  const [name, setName] = useState(tr("Nightly virus scan"));
  const [target, setTarget] = useState("all");
  const [avAction, setAction] = useState<"quarantine" | "report">("quarantine");
  const [plan, setPlan] = useState<Plan>(fromCron("0 3 * * *"));
  const [now, setNow] = useState(false);
  const save = useAction(async () => {
    const s = await api.post<Schedule>("/api/schedules", { name, type: "antivirus", cron: toCron(plan), enabled: true, targetKind: "path", target, avAction, history: [] });
    if (now && s?.id) await api.post(`/api/schedules/${s.id}/run`);
  }, { success: tr("Scan scheduled"), onDone: onClose });
  return (
    <Modal open onClose={onClose} wide title={tr("Create a scheduled scan")} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" disabled={!name.trim()} loading={save.isPending} onClick={() => save.mutate()}>{tr("Create")}</Button></>}>
      <div className="space-y-4">
        <ErrorBox error={save.error} />
        <Field label={tr("Name")}><Input value={name} onChange={(e) => setName(e.target.value)} /></Field>
        <Field label={tr("What to scan")}>
          <Select value={target} onChange={(e) => setTarget(e.target.value)}>
            <option value="all">{tr("All storage")}</option>
            {(shares.data ?? []).map((x) => <option key={x.path} value={x.path}>{tr("Share {0}", x.name)}</option>)}
          </Select>
        </Field>
        <Field label={tr("Infected files")}>
          <Select value={avAction} onChange={(e) => setAction(e.target.value as "report" | "quarantine")}>
            <option value="quarantine">{tr("Move to quarantine (recommended)")}</option>
            <option value="report">{tr("Report only")}</option>
          </Select>
        </Field>
        <ScheduleEditor plan={plan} onChange={setPlan} />
        <Checkbox checked={now} onChange={setNow} label={tr("Run a first scan right after creating it")} />
      </div>
    </Modal>
  );
}

function Quarantine({ data }: { data: Data }) {
  const { confirm } = useUI();
  const restore = useAction((id: string) => api.post<{ path: string }>(`/api/antivirus/quarantine/${id}/restore`), { success: (r) => tr("File restored: {0}", r.path) });
  const del = useAction((id: string) => api.del(`/api/antivirus/quarantine/${id}`), { success: tr("File deleted permanently") });
  return (
    <div className="space-y-4">
      <p className="text-[12.5px] text-muted">{tr("Files found infected are moved here, out of reach. Restore a file only if you are sure it is safe (a false positive).")}</p>
      <ErrorBox error={restore.error || del.error} />
      <Card pad={false}>
        {data.quarantine.length === 0 ? <Empty icon={<Bug />} title={tr("No file in quarantine")} /> : (
          <div className="overflow-x-auto">
            <table className="table">
              <thead><tr><th>{tr("File")}</th><th>{tr("Threat")}</th><th>{tr("Size")}</th><th>{tr("Date")}</th><th /></tr></thead>
              <tbody>
                {data.quarantine.map((it) => (
                  <tr key={it.id}>
                    <td className="mono max-w-[340px] truncate" title={it.path}>{it.path}</td>
                    <td className="text-danger">{it.virus}</td>
                    <td className="whitespace-nowrap">{bytes(it.size)}</td>
                    <td className="whitespace-nowrap">{dateTime(it.date)}</td>
                    <td className="whitespace-nowrap text-right">
                      <IconButton title={tr("Restore")} onClick={async () => { if (await confirm({ title: tr("Restore this file?"), text: tr("It was detected as {0}. Only restore it if this is a false positive.", it.virus), confirm: tr("Restore") })) restore.mutate(it.id); }}><RotateCcw size={15} /></IconButton>
                      <IconButton title={tr("Delete")} className="hover:!text-danger" onClick={async () => { if (await confirm({ title: tr("Delete permanently?"), text: it.path, danger: true })) del.mutate(it.id); }}><Trash2 size={15} /></IconButton>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </div>
  );
}

type Ransom = { enabled: boolean; threshold: number; block: boolean; blocked: string[]; traps?: boolean; nfsPaused?: boolean; frozen?: string[] };

function RansomwareCard() {
  const { data } = useQuery({ queryKey: ["ransomware"], queryFn: () => api.get<Ransom>("/api/ransomware"), refetchInterval: 10000 });
  const [c, setC] = useState<Ransom | null>(null);
  useEffect(() => { if (data && !c) setC(data); }, [data, c]);
  const save = useAction(() => api.put("/api/ransomware", c), { success: tr("Ransomware protection saved") });
  const unblock = useAction((user: string) => api.post("/api/ransomware/unblock", { user }), { success: tr("Account unblocked") });
  const unfreeze = useAction((share: string) => api.post("/api/ransomware/unfreeze", { share }), { success: tr("Share restored") });
  const resumeNFS = useAction(() => api.post("/api/ransomware/nfs-resume"), { success: tr("NFS shares restored") });
  if (!c || !data) return null;
  const clean = (x: Ransom) => JSON.stringify({ enabled: x.enabled, threshold: x.threshold, block: x.block, traps: !!x.traps });
  const dirty = clean(c) !== clean(data);
  return (
    <Card title={<span className="flex items-center gap-2"><ShieldAlert size={16} className="text-accent" />{tr("Ransomware protection")}</span>} actions={<Button size="sm" variant="primary" disabled={!dirty} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>}>
      <div className="space-y-4">
        <Switch checked={c.enabled} onChange={(v) => setC({ ...c, enabled: v })} label={tr("Monitor shares (SMB, WebDAV, SFTP, FTP)")} hint={tr("Detects mass renames and deletions and typical ransomware extensions (.locked, .encrypted, .wncry…); the account is blocked on all these protocols")} />
        {c.enabled && (
          <>
            <Field label={tr("Threshold (files renamed or deleted per minute and per account)")} className="max-w-sm"><Input type="number" min={5} value={c.threshold} onChange={(e) => setC({ ...c, threshold: Math.max(5, +e.target.value) })} /></Field>
            <Switch checked={c.block} onChange={(v) => setC({ ...c, block: v })} label={tr("Block the account and cut its connections")} hint={tr("Recommended: stops the encryption in progress. The account remains usable in the web interface.")} />
            <Switch checked={!!c.traps} onChange={(v) => setC({ ...c, traps: v })} label={tr("Trap files")} hint={tr("Two \"DO NOT MODIFY\" files in each share: if they are modified, renamed or deleted, the share becomes read-only on all protocols, including NFS. Mass renames over NFS also suspend NFS shares.")} />
            <div className="text-muted text-[12.5px]">{tr("To recover your files, schedule locked snapshots in scheduled tasks: even ransomware with an administrator account cannot delete them.")}</div>
          </>
        )}
        {!!data.frozen?.length && (
          <Notice tone="warn">
            <div className="space-y-2">
              <div>{tr("Shares set to read-only after a trap file was modified:")}</div>
              <div className="flex flex-wrap gap-2">{data.frozen.map((s) => <Button key={s} size="sm" icon={<Unlock size={14} />} loading={unfreeze.isPending} onClick={() => unfreeze.mutate(s)}>{tr("Restore {0}", s)}</Button>)}</div>
            </div>
          </Notice>
        )}
        {data.nfsPaused && (
          <Notice tone="warn">
            <div className="flex flex-wrap items-center gap-3"><span>{tr("NFS shares are suspended after mass renames over NFS.")}</span><Button size="sm" icon={<Unlock size={14} />} loading={resumeNFS.isPending} onClick={() => resumeNFS.mutate()}>{tr("Restore NFS")}</Button></div>
          </Notice>
        )}
        {data.blocked.length > 0 && (
          <Notice tone="warn">
            <div className="space-y-2">
              <div>{tr("Accounts blocked by protection:")}</div>
              <div className="flex flex-wrap gap-2">{data.blocked.map((u) => <Button key={u} size="sm" icon={<Unlock size={14} />} loading={unblock.isPending} onClick={() => unblock.mutate(u)}>{tr("Unblock {0}", u)}</Button>)}</div>
            </div>
          </Notice>
        )}
      </div>
    </Card>
  );
}
