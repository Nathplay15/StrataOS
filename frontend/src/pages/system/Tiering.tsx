import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudUpload, Download, Edit3, HardDrive, Play, Plus, Square, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import { bytes, dateTime, num } from "../../lib/format";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { FolderPicker } from "../../components/FolderPicker";
import { Badge, Button, Card, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Stat, Switch, useUI } from "../../components/ui";

// Cloud tiering (0.21): cold files of chosen folders move to an S3
// bucket, encrypted, and come back by themselves when opened.

type Target = { source?: string; endpoint?: string; region?: string; bucket: string; prefix?: string; accessKey?: string; secretKey?: string };
type Rule = { id: string; folder: string; days: number; minSize: number; basis: "opened" | "changed"; since: string; enabled: boolean };
type Totals = { files: number; bytes: number; freed: number };
type Run = { at: string; moved: number; bytes: number; error?: string };
type Job = { kind: "pass" | "recall"; rule?: string; started: string };
type JobResult = Job & { ended: string; count: number; bytes: number; error?: string };
type Event = { at: string; kind: "recall-failed" | "refused" | "conflict" | "offload-failed"; path: string; msg: string; seq: number };
type Status = {
  running: boolean; protected: number; totals?: Record<string, Totals>; runs?: Record<string, Run>;
  job?: Job; lastJob?: JobResult; reachable?: boolean; checkedAt?: string; checkError?: string;
  pendingDeletes: number; events?: Event[];
};
type Source = { id: string; label: string; kind: string; bucket: string; endpoint: string };
type Data = {
  config: { target: Target; rules: Rule[]; runHour: number; paused?: boolean };
  sources: Source[]; configured: boolean; status?: Status; serviceError?: string;
};

const eventText: Record<Event["kind"], string> = {
  "recall-failed": tr("Could not come back from the cloud"),
  refused: tr("Refused to a program reading whole folders"),
  conflict: tr("Changed while the service was stopped: both versions kept"),
  "offload-failed": tr("Could not move to the cloud"),
};

export default function Tiering() {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const ui = useUILevel();
  const simple = simpleMode(ui);
  const info = useQuery({
    queryKey: ["tiering"],
    queryFn: () => api.get<Data>("/api/tiering"),
    refetchInterval: (q) => (q.state.data?.status?.job ? 4000 : 30000),
  });
  const [target, setTarget] = useState<Target | null>(null);
  const [rule, setRule] = useState<Partial<Rule> | null>(null);
  const done = () => qc.invalidateQueries({ queryKey: ["tiering"] });
  const runRule = useAction((id: string) => api.post(`/api/tiering/rules/${id}/run`), { success: tr("Started"), onDone: done });
  const recallRule = useAction((id: string) => api.post(`/api/tiering/rules/${id}/recall`), { success: tr("Started"), onDone: done });
  const recallAll = useAction(() => api.post("/api/tiering/recall"), { success: tr("Started"), onDone: done });
  const stop = useAction(() => api.post("/api/tiering/stop"), { onDone: done });
  const check = useAction(() => api.post("/api/tiering/check"), { onDone: done });
  const toggle = useAction((r: Rule) => api.put(`/api/tiering/rules/${r.id}`, { days: r.days, minSize: r.minSize, enabled: !r.enabled }), { onDone: done });
  const del = useAction((id: string) => api.del(`/api/tiering/rules/${id}`), { onDone: done });
  const settings = useAction((v: { runHour: number; paused: boolean }) => api.put("/api/tiering/settings", v), { success: tr("Saved"), onDone: done });

  const d = info.data;
  const st = d?.status;
  const totals = Object.values(st?.totals ?? {});
  const files = totals.reduce((a, t) => a + t.files, 0);
  const inCloud = totals.reduce((a, t) => a + t.bytes, 0);
  const freed = totals.reduce((a, t) => a + t.freed, 0);
  const busy = !!st?.job;
  const ruleName = (id?: string) => d?.config.rules.find((r) => r.id === id)?.folder ?? "";

  return (
    <>
      <PageHeader title={tr("Cloud tiering")} icon={<CloudUpload size={20} />}
        subtitle={tr("Files nobody has opened for a while move to your cloud storage, encrypted, and free space on the NAS. They stay in their folder and come back by themselves when someone opens them.")}
        actions={d?.configured && <Button variant="primary" icon={<Plus size={15} />} onClick={() => setRule({ folder: "", days: 180, minSize: 1 << 20 })}>{tr("Add a folder")}</Button>} />
      {!d && !info.error && <Spinner />}
      <ErrorBox error={info.error} />
      {d && !d.configured && (
        <Card>
          <Empty icon={<CloudUpload size={22} />} title={tr("Cloud tiering is not set up")}
            text={tr("Choose a bucket of an S3-compatible cloud storage (Amazon S3, Backblaze B2, Wasabi, MinIO…), then the folders whose old files may move there.")} />
          <div className="mt-3 flex justify-center"><Button variant="primary" onClick={() => setTarget({ bucket: "", source: d.sources[0]?.id ?? "" })}>{tr("Choose the cloud storage")}</Button></div>
        </Card>
      )}
      {d?.configured && (
        <div className="space-y-4">
          {d.serviceError && <Notice tone="warn">{tr("The cloud tiering service is not running: files in the cloud cannot come back until it runs again (Settings → Services, strata-tierd).")}</Notice>}
          {st?.reachable === false && (
            <Notice tone="warn">{tr("The cloud storage cannot be reached: files kept in the cloud cannot be opened for now (programs get “permission denied”). Nothing is lost: they come back as soon as it can be reached.")}{st.checkError && <div className="mt-1 mono text-[12px]">{st.checkError}</div>}</Notice>
          )}
          <div className="grid gap-3 sm:grid-cols-3">
            <Stat label={tr("Space freed on the NAS")} value={bytes(freed)} icon={<HardDrive size={20} />} tone="ok" />
            <Stat label={tr("Files in the cloud")} value={num(files)} sub={bytes(inCloud)} icon={<CloudUpload size={20} />} />
            <Stat label={tr("Cloud storage")} value={d.config.target.bucket}
              sub={st?.reachable === undefined ? tr("not checked yet") : st.reachable ? tr("reachable") : tr("unreachable")}
              icon={<CloudUpload size={20} />} tone={st?.reachable === false ? "danger" : "accent"} />
          </div>
          {busy && st?.job && (
            <Notice>
              <div className="flex flex-wrap items-center gap-3">
                <Spinner />
                <span>{st.job.kind === "recall" ? tr("Bringing files back from the cloud…") : tr("Looking for files to move to the cloud…")} {st.job.rule && <span className="mono text-[12px]">{ruleName(st.job.rule)}</span>}</span>
                <Button size="sm" variant="ghost" icon={<Square size={13} />} loading={stop.isPending} onClick={() => stop.mutate()}>{tr("Stop")}</Button>
              </div>
            </Notice>
          )}
          {!busy && st?.lastJob && (
            <p className="text-[12px] text-muted">
              {st.lastJob.kind === "recall" ? tr("Last return from the cloud: {0} file(s), {1}.", num(st.lastJob.count), dateTime(st.lastJob.ended)) : tr("Last pass: {0} file(s) moved, {1} freed, {2}.", num(st.lastJob.count), bytes(st.lastJob.bytes), dateTime(st.lastJob.ended))}
              {st.lastJob.error && <span className="text-danger"> {st.lastJob.error}</span>}
            </p>
          )}

          <Card title={tr("Folders")}>
            {d.config.rules.length === 0 ? (
              <Empty icon={<CloudUpload size={22} />} title={tr("No folder yet")} text={tr("Add a folder: its files not opened for the number of days you choose move to the cloud during the night.")} />
            ) : (
              <div className="space-y-2">
                {d.config.rules.map((r) => {
                  const t = st?.totals?.[r.id];
                  const run = st?.runs?.[r.id];
                  return (
                    <div key={r.id} className="flex flex-wrap items-center gap-3 rounded-lg bg-panel-2 px-3 py-2.5">
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="mono text-[13px] font-medium">{r.folder}</span>
                          {!r.enabled && <Badge>{tr("paused")}</Badge>}
                        </div>
                        <div className="text-[12px] text-muted">
                          {r.basis === "opened" ? tr("Files not opened for {0} days", r.days) : tr("Files not changed for {0} days", r.days)}
                          {r.minSize > 0 && <> · {tr("from {0}", bytes(r.minSize))}</>}
                          {" · "}{tr("{0} file(s) in the cloud, {1} freed", num(t?.files ?? 0), bytes(t?.freed ?? 0))}
                        </div>
                        {run && !simple && <div className="text-[12px] text-muted">{tr("Last pass {0}: {1} file(s) moved", dateTime(run.at), num(run.moved))}{run.error && <span className="text-danger"> · {run.error}</span>}</div>}
                        {run?.error && simple && <div className="text-[12px] text-danger">{run.error}</div>}
                      </div>
                      <Switch checked={r.enabled} onChange={() => toggle.mutate(r)} label={tr("Active")} />
                      <Button size="sm" variant="ghost" icon={<Play size={13} />} disabled={busy} loading={runRule.isPending} onClick={() => runRule.mutate(r.id)}>{tr("Run now")}</Button>
                      <Button size="sm" variant="ghost" icon={<Download size={13} />} disabled={busy || !t?.files} onClick={async () => (await confirm({ title: tr("Bring the files of this folder back?"), text: tr("Every file of {0} kept in the cloud is downloaded back to the NAS. Check there is enough free space ({1}).", r.folder, bytes(t?.bytes ?? 0)) })) && recallRule.mutate(r.id)}>{tr("Bring back")}</Button>
                      <IconButton title={tr("Edit")} onClick={() => setRule({ ...r })}><Edit3 size={14} /></IconButton>
                      <IconButton title={tr("Remove")} className="text-danger" disabled={!!t?.files} onClick={async () => (await confirm({ title: tr("Remove this folder from cloud tiering?"), text: tr("Its files stay on the NAS; no more files of this folder move to the cloud."), danger: true })) && del.mutate(r.id)}><Trash2 size={14} /></IconButton>
                    </div>
                  );
                })}
              </div>
            )}
            <p className="mt-3 text-[12px] text-muted">{tr("To remove a folder whose files are in the cloud, bring them back first.")}</p>
          </Card>

          <Card title={tr("Cloud storage")}>
            <div className="flex flex-wrap items-center gap-3">
              <div className="min-w-0 flex-1 text-[13px]">
                <div><span className="mono">{d.config.target.bucket}{d.config.target.prefix ? `/${d.config.target.prefix}` : ""}</span>{!simple && d.config.target.endpoint && <span className="text-muted"> · {d.config.target.endpoint}</span>}</div>
                {!simple && st?.checkedAt && !st.checkedAt.startsWith("0001") && <div className="text-[12px] text-muted">{tr("Checked {0}", dateTime(st.checkedAt))}</div>}
              </div>
              <Button size="sm" variant="ghost" loading={check.isPending} onClick={() => check.mutate()}>{tr("Check now")}</Button>
              <Button size="sm" icon={<Edit3 size={13} />} onClick={() => setTarget({ ...d.config.target })}>{tr("Change")}</Button>
            </div>
            <Notice>{tr("Files are encrypted on the NAS before they leave: the cloud sees neither their names nor their content. The encryption key is kept in the configuration backup (with its secrets): keep one, without it the files in the cloud cannot be read.")}</Notice>
          </Card>

          {!simple && (
            <Card title={tr("Settings")}>
              <div className="flex flex-wrap items-end gap-4">
                <Field label={tr("Nightly pass at")}>
                  <Select value={d.config.runHour} onChange={(e) => settings.mutate({ runHour: Number(e.target.value), paused: !!d.config.paused })}>
                    {Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{`${String(h).padStart(2, "0")}:00`}</option>)}
                  </Select>
                </Field>
                <Switch checked={!!d.config.paused} onChange={(v) => settings.mutate({ runHour: d.config.runHour, paused: v })} label={tr("Pause moves to the cloud (files still come back)")} />
                <Button variant="ghost" icon={<Download size={14} />} disabled={busy || files === 0} onClick={async () => (await confirm({ title: tr("Bring every file back?"), text: tr("Every file kept in the cloud is downloaded back to the NAS ({0}). Check there is enough free space.", bytes(inCloud)) })) && recallAll.mutate()}>{tr("Bring everything back")}</Button>
              </div>
              {st && <p className="mt-2 text-[12px] text-muted">{tr("{0} placeholder(s) protected at start; {1} cloud cop(ies) of files brought back wait 30 days before deletion.", num(st.protected), num(st.pendingDeletes))}</p>}
            </Card>
          )}

          {(st?.events?.length ?? 0) > 0 && (
            <Card title={tr("Recent events")}>
              <div className="space-y-1 text-[12px]">
                {st!.events!.slice(-10).reverse().map((e) => (
                  <div key={e.seq} className="flex flex-wrap gap-2">
                    <span className="text-muted">{dateTime(e.at)}</span>
                    <Badge tone={e.kind === "conflict" || e.kind === "refused" ? "warn" : "danger"}>{eventText[e.kind] ?? e.kind}</Badge>
                    <span className="mono break-all">{e.path}</span>
                    {e.msg && <span className="text-muted">{e.msg}</span>}
                  </div>
                ))}
              </div>
            </Card>
          )}
          <p className="text-[12px] text-muted">{tr("Backups made by the NAS leave the files kept in the cloud out (the copies they made before stay). Programs that read whole folders (rsync, restic, rclone, antivirus) get “permission denied” on them instead of downloading everything.")}</p>
        </div>
      )}
      {target && d && <TargetEditor init={target} sources={d.sources} simple={simple} onClose={() => setTarget(null)} onSaved={() => { setTarget(null); done(); }} />}
      {rule && <RuleEditor init={rule} onClose={() => setRule(null)} onSaved={() => { setRule(null); done(); }} />}
      <ErrorBox error={runRule.error ?? recallRule.error ?? recallAll.error ?? stop.error ?? toggle.error ?? del.error ?? settings.error ?? check.error} />
    </>
  );
}

function TargetEditor({ init, sources, simple, onClose, onSaved }: { init: Target; sources: Source[]; simple: boolean; onClose: () => void; onSaved: () => void }) {
  const [t, setT] = useState<Target>(init);
  const [tested, setTested] = useState(false);
  const set = (k: keyof Target, v: string) => { setT({ ...t, [k]: v }); setTested(false); };
  const src = sources.find((s) => s.id === t.source);
  const save = useAction(() => api.put("/api/tiering/target", t), { success: tr("Saved"), onDone: onSaved });
  const test = useAction(() => api.post("/api/tiering/test", t), { success: tr("The cloud storage answers"), onDone: () => setTested(true) });
  return (
    <Modal open onClose={onClose} title={tr("Cloud storage")}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button loading={test.isPending} onClick={() => test.mutate()}>{tr("Test")}</Button><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button></>}>
      <div className="space-y-3">
        <ErrorBox error={save.error ?? test.error} />
        {tested && <Badge tone="ok" dot>{tr("The cloud storage answers")}</Badge>}
        <Field label={tr("Credentials")} hint={tr("Use the keys of a cloud sync task or cloud folder already set up, or give others.")}>
          <Select value={t.source ?? ""} onChange={(e) => {
            const s = sources.find((x) => x.id === e.target.value);
            setT({ ...t, source: e.target.value, bucket: t.bucket || s?.bucket || "", endpoint: s?.kind === "b2" ? t.endpoint : "" });
            setTested(false);
          }}>
            <option value="">{tr("Other keys (enter them below)")}</option>
            {sources.map((s) => <option key={s.id} value={s.id}>{s.label} ({s.kind === "cloudmount" ? tr("cloud folder") : s.kind === "b2" ? "Backblaze B2" : "S3"})</option>)}
          </Select>
        </Field>
        {(!t.source || src?.kind === "b2") && (
          <Field label={tr("Address of the storage (S3)")} hint={src?.kind === "b2" ? tr("The S3 address of your Backblaze bucket, e.g. https://s3.eu-central-003.backblazeb2.com") : tr("e.g. https://s3.eu-central-003.backblazeb2.com, https://s3.wasabisys.com; empty for Amazon S3 (give the region)")}>
            <Input className="mono w-full" value={t.endpoint ?? ""} onChange={(e) => set("endpoint", e.target.value)} placeholder="https://s3.example.com" />
          </Field>
        )}
        <div className="flex flex-wrap gap-3">
          <Field label={tr("Bucket")} className="flex-1"><Input className="mono" value={t.bucket} onChange={(e) => set("bucket", e.target.value)} placeholder="my-nas-tier" /></Field>
          {!simple && <Field label={tr("Folder in the bucket (optional)")} className="flex-1"><Input className="mono" value={t.prefix ?? ""} onChange={(e) => set("prefix", e.target.value)} placeholder="nas" /></Field>}
          {!simple && !t.source && <Field label={tr("Region (optional)")}><Input className="mono w-36" value={t.region ?? ""} onChange={(e) => set("region", e.target.value)} placeholder="eu-west-3" /></Field>}
        </div>
        {!t.source && (
          <div className="flex flex-wrap gap-3">
            <Field label={tr("Access key")} className="flex-1"><Input className="mono" value={t.accessKey ?? ""} onChange={(e) => set("accessKey", e.target.value)} /></Field>
            <Field label={tr("Secret key")} className="flex-1"><Input type="password" className="mono" value={t.secretKey ?? ""} onChange={(e) => set("secretKey", e.target.value)} /></Field>
          </div>
        )}
        <p className="text-[12px] text-muted">{tr("Use a bucket for the NAS alone. The bucket and its folder cannot change while files are in it.")}</p>
      </div>
    </Modal>
  );
}

function RuleEditor({ init, onClose, onSaved }: { init: Partial<Rule>; onClose: () => void; onSaved: () => void }) {
  const [folder, setFolder] = useState(init.folder ?? "");
  const [days, setDays] = useState(String(init.days ?? 180));
  const [minMB, setMinMB] = useState(String(Math.round((init.minSize ?? 1 << 20) / (1 << 20))));
  const body = () => ({ folder, days: Number(days), minSize: Math.max(0, Number(minMB) || 0) * (1 << 20), enabled: init.enabled ?? true });
  const save = useAction(() => (init.id ? api.put(`/api/tiering/rules/${init.id}`, body()) : api.post("/api/tiering/rules", body())), { success: tr("Saved"), onDone: onSaved });
  return (
    <Modal open onClose={onClose} title={init.id ? tr("Folder settings") : tr("Add a folder")}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button></>}>
      <div className="space-y-3">
        <ErrorBox error={save.error} />
        <Field label={tr("Folder")}>
          {init.id ? <div className="mono text-[13px]">{folder}</div> : <FolderPicker value={folder} onChange={setFolder} allowShare={false} placeholder="/srv/strata/…" />}
        </Field>
        <div className="flex flex-wrap gap-3">
          <Field label={tr("Move files not used for (days)")}><Input type="number" min={1} max={3650} className="w-32" value={days} onChange={(e) => setDays(e.target.value)} /></Field>
          <Field label={tr("Only files of at least (MB)")}><Input type="number" min={0} className="w-32" value={minMB} onChange={(e) => setMinMB(e.target.value)} /></Field>
        </div>
        <p className="text-[12px] text-muted">{tr("Files move during the night. When the volume does not record when files are opened, the date of their last change counts instead (shown on the folder).")}</p>
      </div>
    </Modal>
  );
}
