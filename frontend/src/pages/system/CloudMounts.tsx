import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudCog, Play, Plus, Square, Trash2, Edit3 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import { Badge, Button, Card, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, useUI } from "../../components/ui";

export type CloudMount = {
  name: string; type: "s3" | "webdav" | "custom"; path: string;
  endpoint?: string; region?: string; accessKey?: string; secretKey?: string;
  url?: string; user?: string; pass?: string; config?: string;
  readOnly?: boolean; autoStart?: boolean;
};
type MountView = { mount: CloudMount; active: boolean; mounted: boolean };
type Data = { rclone: boolean; mounts: MountView[] };

const blank = (): CloudMount => ({ name: "", type: "s3", path: "", endpoint: "", region: "", accessKey: "", secretKey: "", url: "", user: "", pass: "", config: "", readOnly: false, autoStart: true });

export default function CloudMounts() {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const info = useQuery({ queryKey: ["cloudmounts"], queryFn: () => api.get<Data>("/api/system/cloudmounts") });
  const [edit, setEdit] = useState<CloudMount | null>(null);
  const [adding, setAdding] = useState(false);
  const done = () => qc.invalidateQueries({ queryKey: ["cloudmounts"] });
  const save = useAction((m: CloudMount) => edit ? api.put(`/api/system/cloudmounts/${edit.name}`, m) : api.post("/api/system/cloudmounts", m), { success: tr("Saved"), onDone: () => { done(); setAdding(false); setEdit(null); } });
  const del = useAction((name: string) => api.del(`/api/system/cloudmounts/${name}`), { onDone: done });
  const start = useAction((name: string) => api.post(`/api/system/cloudmounts/${name}/start`), { onDone: done });
  const stop = useAction((name: string) => api.post(`/api/system/cloudmounts/${name}/stop`), { onDone: done });
  const d = info.data;
  return (
    <>
      <PageHeader title={tr("Cloud folders")} icon={<CloudCog size={20} />} subtitle={tr("Mount a cloud folder (S3, WebDAV, or any rclone remote) as a local folder of the NAS: /srv/strata/<name>, usable in Files and shareable like any folder.")}
        actions={<Button variant="primary" icon={<Plus size={15} />} onClick={() => { setEdit(blank()); setAdding(true); }}>{tr("Add a cloud folder")}</Button>} />
      {!d && <Spinner />}
      {d && !d.rclone && <Notice tone="warn">{tr("rclone is not installed: install the “Cloud folders” component in Settings → Components first.")}</Notice>}
      <Card>
        {info.error && <ErrorBox error={info.error} />}
        {!d || d.mounts.length === 0 ? (
          <Empty icon={<CloudCog size={22} />} title={tr("No cloud folder mounted")} text={tr("Add one above: it appears under /srv/strata/<name> and can be shared (SMB, NFS…) or used by the apps.")} />
        ) : (
          <div className="space-y-2">
            {d.mounts.map(({ mount: m, active, mounted }) => (
              <div key={m.name} className="flex flex-wrap items-center gap-3 rounded-lg bg-panel-2 px-3 py-2.5">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-[13px] font-medium">/srv/strata/{m.name}</span>
                    <Badge>{m.type}</Badge>
                    {m.readOnly && <Badge>{tr("read-only")}</Badge>}
                    {mounted ? <Badge tone="ok" dot>{tr("mounted")}</Badge> : active ? <Badge tone="warn" dot>{tr("starting…")}</Badge> : <Badge tone="neutral">{tr("stopped")}</Badge>}
                    {m.autoStart && <Badge>{tr("at boot")}</Badge>}
                  </div>
                  <div className="truncate text-[12px] text-muted">{m.type === "s3" ? `${m.endpoint} · ${m.path}` : m.type === "webdav" ? `${m.url}${m.path}` : m.path}</div>
                </div>
                {mounted
                  ? <Button size="sm" variant="ghost" icon={<Square size={13} />} loading={stop.isPending} onClick={() => stop.mutate(m.name)}>{tr("Stop")}</Button>
                  : <Button size="sm" variant="ghost" icon={<Play size={13} />} loading={start.isPending} onClick={() => start.mutate(m.name)}>{tr("Start")}</Button>}
                <IconButton title={tr("Edit")} onClick={() => { setEdit({ ...m }); setAdding(true); }}><Edit3 size={14} /></IconButton>
                <IconButton title={tr("Remove")} className="text-danger" onClick={async () => (await confirm({ title: tr("Remove this cloud folder?"), text: tr("The mount stops and its configuration is deleted; the files stay in the cloud. Remove any share using /srv/strata/{0} first.", m.name), danger: true })) && del.mutate(m.name)}><Trash2 size={14} /></IconButton>
              </div>
            ))}
          </div>
        )}
        <p className="mt-3 text-[12px] text-muted">{tr("A mounted folder is a live view of the cloud, not a copy: changes go to the cloud. To share it, add a share whose path is /srv/strata/<name> (Shares). Secrets are stored root-only and never shown back.")}</p>
      </Card>
      {adding && edit && (
        <MountEditor mount={edit} onClose={() => { setAdding(false); setEdit(null); }}
          onSave={(m) => save.mutate(m)} saving={save.isPending} error={save.error} />
      )}
      <ErrorBox error={del.error ?? start.error ?? stop.error} />
    </>
  );
}

function MountEditor({ mount, onClose, onSave, saving, error }: { mount: CloudMount; onClose: () => void; onSave: (m: CloudMount) => void; saving: boolean; error: unknown }) {
  const [m, setM] = useState(mount);
  useEffect(() => setM(mount), [mount]);
  const set = (k: keyof CloudMount, v: string | boolean) => setM({ ...m, [k]: v });
  return (
    <Modal open onClose={onClose} title={mount.name ? tr("Cloud folder {0}", mount.name) : tr("Add a cloud folder")}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={saving} onClick={() => onSave(m)}>{tr("Save and mount")}</Button></>}>
      <div className="space-y-3">
        <ErrorBox error={error} />
        <Field label={tr("Name (the folder /srv/strata/<name>)")} hint={tr("Lower-case letters, digits and dashes, max 32.")}>
          <Input className="mono w-64" value={m.name} disabled={!!mount.name} onChange={(e) => set("name", e.target.value)} placeholder="backup" />
        </Field>
        <Field label={tr("Type")}>
          <Select value={m.type} onChange={(e) => set("type", e.target.value)} disabled={!!mount.name}>
            <option value="s3">S3 / compatible (MinIO, Wasabi, Cloudflare R2, OVH…)</option>
            <option value="webdav">WebDAV (Nextcloud, ownCloud, another NAS…)</option>
            <option value="custom">{tr("Other (my own rclone configuration)")}</option>
          </Select>
        </Field>
        {m.type === "s3" && (<>
          <Field label={tr("Endpoint")} hint={tr("e.g. https://s3.example.com (plain http only to a private address)")}>
            <Input className="mono w-full" value={m.endpoint ?? ""} onChange={(e) => set("endpoint", e.target.value)} placeholder="https://s3.example.com" />
          </Field>
          <div className="flex gap-3">
            <Field label={tr("Path (bucket or bucket/prefix)")} className="flex-1"><Input className="mono" value={m.path} onChange={(e) => set("path", e.target.value)} placeholder="mybucket/backups" /></Field>
            <Field label={tr("Region (optional)")}><Input className="mono w-40" value={m.region ?? ""} onChange={(e) => set("region", e.target.value)} placeholder="eu-west-1" /></Field>
          </div>
          <div className="flex gap-3">
            <Field label={tr("Access key")} className="flex-1"><Input className="mono" value={m.accessKey ?? ""} onChange={(e) => set("accessKey", e.target.value)} /></Field>
            <Field label={tr("Secret key")} className="flex-1"><Input type="password" className="mono" value={m.secretKey ?? ""} onChange={(e) => set("secretKey", e.target.value)} /></Field>
          </div>
        </>)}
        {m.type === "webdav" && (<>
          <Field label={tr("Address")} hint={tr("e.g. https://cloud.example.com/remote.php/dav/files/alice (plain http only to a private address)")}>
            <Input className="mono w-full" value={m.url ?? ""} onChange={(e) => set("url", e.target.value)} placeholder="https://…" />
          </Field>
          <Field label={tr("Folder on the server (optional path)")}><Input className="mono" value={m.path} onChange={(e) => set("path", e.target.value)} placeholder="/Documents" /></Field>
          <div className="flex gap-3">
            <Field label={tr("User")} className="flex-1"><Input className="mono" value={m.user ?? ""} onChange={(e) => set("user", e.target.value)} /></Field>
            <Field label={tr("Password")} className="flex-1"><Input type="password" className="mono" value={m.pass ?? ""} onChange={(e) => set("pass", e.target.value)} /></Field>
          </div>
        </>)}
        {m.type === "custom" && (<>
          <Field label={tr("Remote (the rclone section name) and path")} hint={tr("remote:path, e.g. gdrive:Photos")}>
            <Input className="mono" value={m.path} onChange={(e) => set("path", e.target.value)} placeholder="gdrive:Photos" />
          </Field>
          <Field label={tr("rclone configuration of the remote")} hint={tr("The [remote] section of your rclone.conf, e.g. type = drive, token = {…}. Stored root-only.")}>
            <textarea className="input mono h-40 w-full text-[12px]" value={m.config ?? ""} onChange={(e) => set("config", e.target.value)} placeholder={"[gdrive]\ntype = drive\ntoken = …"} />
          </Field>
        </>)}
        <div className="flex flex-wrap gap-4">
          <Switch checked={!!m.readOnly} onChange={(v) => set("readOnly", v)} label={tr("Read-only mount")} />
          <Switch checked={!!m.autoStart} onChange={(v) => set("autoStart", v)} label={tr("Mount at boot")} />
        </div>
      </div>
    </Modal>
  );
}
