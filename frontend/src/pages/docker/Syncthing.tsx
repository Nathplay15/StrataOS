import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import QRCode from "qrcode";
import { ArrowDownToLine, ArrowRightLeft, Copy, ExternalLink, FolderLock, FolderSync, Laptop, Plus, RefreshCw, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import { copyText } from "../../lib/clipboard";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { Badge, Button, Card, Checkbox, ErrorBox, Field, Input, Modal, Notice, PageHeader, Spinner, Switch, useUI } from "../../components/ui";
import { ComponentUninstallModal, AppUninstallModal } from "../../components/Uninstall";
import { AppLink } from "../../components/AppLink";
import type { AppStoreData } from "../../lib/types";
import { KindBadge, LicenseBadge } from "./appKinds";
import { folderTypeLabel, normalizeDeviceID, shortID, syncFolderChanges, type SyncthingPending, type SyncthingState } from "./syncthing";

// Syncthing for the NAS: installed from Syncthing's own repository (one
// instance, in a sandbox that only sees the shared folders chosen), each
// share chosen made a Syncthing folder, devices added here, its web
// interface opened through StrataOS, and the move from an App Center
// container keeping its device ID. Simple mode keeps paths and IDs short.

function Install({ st }: { st: SyncthingState }) {
  const simple = simpleMode(useUILevel());
  const native = useAction(() => api.post("/api/system/components/syncthing/install"));
  const apps = useQuery({ queryKey: ["apps"], queryFn: () => api.get<AppStoreData>("/api/apps") });
  const container = useAction(() => {
    const app = apps.data?.apps.find((a) => a.id === "syncthing");
    if (!app) throw new Error(tr("The app list is not loaded yet"));
    const values = Object.fromEntries(app.vars.map((v) => [v.key, v.default ?? ""]));
    return api.post("/api/apps/syncthing/install", { name: "syncthing", values });
  });
  return (
    <div className="space-y-3">
      <p className="text-[13px]">{st.supported
        ? tr("Advised here: the package from Syncthing's own repository, signed and checked by StrataOS. It runs on the NAS in a sandbox that only sees the shared folders you choose, starts with the NAS and is updated with the system.")
        : tr("Syncthing publishes no package for this processor: it is installed as an app (container).")}</p>
      <div className="flex flex-wrap gap-2">
        {st.supported && <Button variant="primary" loading={native.isPending} onClick={() => native.mutate()}>{simple ? tr("Install") : tr("Install as a package")}</Button>}
        {(!st.supported || !simple) && <Button variant={st.supported ? undefined : "primary"} loading={container.isPending} onClick={() => container.mutate()}>{tr("Install as an app (container)")}</Button>}
      </div>
    </div>
  );
}

function InContainer({ st }: { st: SyncthingState }) {
  const simple = simpleMode(useUILevel());
  const migrate = useAction(() => api.post("/api/syncthing/migrate"));
  const [removing, setRemoving] = useState(false);
  return (
    <div className="space-y-4">
      <p className="text-muted text-[12.5px]">{tr("Installed as an app (Docker container): updated from the App Center.")}</p>
      {st.canMigrate && (
        <Notice>
          <div className="space-y-2">
            <div>{tr("Syncthing can run from its own package instead of the container: in a sandbox that only sees the shared folders it syncs, started with the NAS. Its device ID, folders and paired devices are kept: phones and computers keep syncing without doing anything.")}</div>
            <Button size="sm" icon={<ArrowRightLeft size={13} />} loading={migrate.isPending} onClick={() => migrate.mutate()}>{tr("Move to the package")}</Button>
          </div>
        </Notice>
      )}
      <div className="flex flex-wrap items-center gap-2 border-t border-line pt-3">
        {!simple && <AppLink to="/docker/stacks"><Button variant="ghost">{tr("Manage")}</Button></AppLink>}
        <Button variant="ghost" className="ml-auto text-danger" icon={<Trash2 size={14} />} onClick={() => setRemoving(true)}>{tr("Uninstall")}</Button>
      </div>
      {removing && <AppUninstallModal stack={st.container!} name="Syncthing" onClose={() => setRemoving(false)} />}
    </div>
  );
}

function DeviceID({ id }: { id: string }) {
  const { toast } = useUI();
  const [qr, setQR] = useState("");
  useEffect(() => { void QRCode.toDataURL(id, { margin: 1, width: 180 }).then(setQR); }, [id]);
  return (
    <div className="flex flex-wrap items-start gap-4">
      {qr && <img src={qr} alt={tr("QR code of the device ID")} className="h-[120px] w-[120px] rounded bg-white p-1" data-syncthing-qr />}
      <div className="min-w-0 flex-1 space-y-2">
        <p className="text-[12.5px] text-muted">{tr("In the Syncthing app of a phone or a computer, add the NAS with this ID (or scan the code), then accept the device here.")}</p>
        <div className="flex items-center gap-2">
          <span className="mono break-all rounded bg-panel-2 px-1.5 py-0.5 text-[12px]" data-syncthing-id>{id}</span>
          <Button size="sm" variant="ghost" title={tr("Copy")} icon={<Copy size={14} />} onClick={() => void copyText(id).then((ok) => toast(ok ? tr("Copied") : tr("Copy failed"), ok ? undefined : "error"))} />
        </div>
      </div>
    </div>
  );
}

function Folders({ st }: { st: SyncthingState }) {
  const simple = simpleMode(useUILevel());
  const [chosen, setChosen] = useState(() => new Map(st.binds.map((b) => [b.src, !!b.rw])));
  const save = useAction(() => api.put("/api/syncthing/folders", { folders: [...chosen].map(([src, rw]) => ({ src, rw })) }));
  // Shares, plus the folders of a moved container that are not shares.
  const rows = [...st.shares.map((s) => ({ src: s.path, name: s.name })), ...st.binds.filter((b) => !st.shares.some((s) => s.path === b.src)).map((b) => ({ src: b.src, name: b.share || b.src }))];
  const changed = syncFolderChanges(st.binds, chosen);
  return (
    <div>
      <h3 className="mb-1 flex items-center gap-2 text-[13px] font-semibold"><FolderLock size={15} className="text-accent" />{tr("Shared folders it syncs")}</h3>
      <p className="text-muted mb-2 text-[12.5px]">{tr("Only these folders are visible to Syncthing. Each one becomes a Syncthing folder you can share with your devices. Without \"May change files\", the NAS only sends it and never takes changes from the devices.")}</p>
      <div className="space-y-1.5">
        {rows.map((r) => {
          const on = chosen.has(r.src);
          return (
            <div key={r.src} className="flex flex-wrap items-center gap-x-4 gap-y-1" data-syncthing-share={r.name}>
              <Checkbox checked={on} onChange={(v) => { const n = new Map(chosen); if (v) n.set(r.src, true); else n.delete(r.src); setChosen(n); }}
                label={<span className="text-[13px]">{r.name}{!simple && <span className="mono text-muted text-[11.5px]"> {r.src}</span>}</span>} />
              {on && <Switch checked={!!chosen.get(r.src)} onChange={(v) => setChosen(new Map(chosen).set(r.src, v))} label={<span className="text-[12.5px]">{tr("May change files")}</span>} />}
            </div>
          );
        })}
        {rows.length === 0 && <p className="text-muted text-[12.5px]">{tr("No shared folder yet: create one first (Shared folders).")}</p>}
      </div>
      {changed && <Button className="mt-2" size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Apply (restarts it)")}</Button>}
    </div>
  );
}

function AddDevice({ st, pending, onClose }: { st: SyncthingState; pending?: SyncthingPending; onClose: () => void }) {
  const [id, setID] = useState(pending?.deviceID ?? "");
  const [name, setName] = useState(pending?.name ?? "");
  const [folders, setFolders] = useState<string[]>([]);
  const norm = normalizeDeviceID(id);
  const add = useAction(() => api.post("/api/syncthing/devices", { id: norm, name: name.trim(), folders }), { success: tr("Device added"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={pending ? tr("Accept a device") : tr("Add a device")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!norm} loading={add.isPending} onClick={() => add.mutate()}>{pending ? tr("Accept") : tr("Add")}</Button>
    </>}>
      <div className="space-y-3">
        <Field label={tr("Device ID")} hint={tr("In the Syncthing app of the device: Settings → Show device ID (or \"This device\").")}>
          <Input className="mono" value={id} disabled={!!pending} onChange={(e) => setID(e.target.value)} placeholder="XXXXXXX-XXXXXXX-…" />
        </Field>
        {id.trim() !== "" && !norm && <p className="text-danger text-[12.5px]">{tr("A device ID has 56 letters and digits (eight groups of seven)")}</p>}
        <Field label={tr("Name")}><Input value={name} maxLength={100} onChange={(e) => setName(e.target.value)} placeholder={tr("Phone, laptop…")} /></Field>
        <div>
          <div className="mb-1 text-[12.5px] font-medium text-muted">{tr("Folders to share with it")}</div>
          {st.folders.length === 0 ? <p className="text-muted text-[12.5px]">{tr("No folder yet: choose shared folders first.")}</p> : st.folders.map((f) => (
            <div key={f.id}><Checkbox checked={folders.includes(f.id)} onChange={(v) => setFolders(v ? [...folders, f.id] : folders.filter((x) => x !== f.id))} label={<span className="text-[13px]">{f.label || f.id}</span>} /></div>
          ))}
          <p className="text-muted mt-1 text-[12px]">{tr("The device is then asked to accept each folder, and chooses where to keep it.")}</p>
        </div>
        <ErrorBox error={add.error} />
      </div>
    </Modal>
  );
}

function Devices({ st }: { st: SyncthingState }) {
  const [adding, setAdding] = useState<{ pending?: SyncthingPending } | null>(null);
  return (
    <div className="space-y-2">
      <h3 className="flex items-center gap-2 text-[13px] font-semibold"><Laptop size={15} className="text-accent" />{tr("Devices")}</h3>
      {st.pending.map((p) => (
        <Notice key={p.deviceID}>
          <div className="flex flex-wrap items-center gap-2" data-syncthing-pending={p.deviceID}>
            <span className="text-[13px]">{tr("\"{0}\" wants to sync with the NAS.", p.name || shortID(p.deviceID))}</span>
            <Button size="sm" variant="primary" onClick={() => setAdding({ pending: p })}>{tr("Accept")}</Button>
          </div>
        </Notice>
      ))}
      {st.devices.length === 0 ? <p className="text-muted text-[12.5px]">{tr("No device yet.")}</p> : (
        <ul className="space-y-1 text-[13px]">
          {st.devices.map((d) => <li key={d.id} className="flex items-center gap-2">{d.name || shortID(d.id)} <Badge tone={d.connected ? "ok" : undefined} dot>{d.connected ? tr("Connected") : tr("Not connected")}</Badge></li>)}
        </ul>
      )}
      <Button size="sm" icon={<Plus size={13} />} onClick={() => setAdding({})}>{tr("Add a device")}</Button>
      {adding && <AddDevice st={st} pending={adding.pending} onClose={() => setAdding(null)} />}
    </div>
  );
}

function Installed({ st }: { st: SyncthingState }) {
  const simple = simpleMode(useUILevel());
  const setup = useAction(() => api.post("/api/syncthing/setup"));
  const update = useAction(() => api.post("/api/syncthing/update"));
  const open = useAction(async () => {
    // Opened at once (a window opened after the answer may be blocked), then sent to the one-time link.
    const w = window.open("", "_blank");
    if (w) w.opener = null;
    try {
      const r = await api.post<{ path: string; port: string }>("/api/syncthing/open");
      const url = `https://${location.hostname}:${r.port}${r.path}`;
      if (w) w.location.href = url;
      else location.href = url;
    } catch (e) {
      w?.close();
      throw e;
    }
  });
  const [removing, setRemoving] = useState(false);
  return (
    <div className="space-y-4">
      <p className="text-muted text-[12.5px]">{tr("Installed as a package from Syncthing's own repository: it runs on the NAS in a sandbox and is updated with the system updates.")}</p>
      {st.problem && <Notice tone="warn"><div>{tr("Not everything could be set up:")} <span className="text-[12.5px]">{st.problem}</span></div></Notice>}
      {st.migratedFrom && <Notice>{tr("Its settings were moved from the app \"{0}\", which is kept stopped. Once everything syncs, uninstall that app from the App Center (keep its data if Syncthing syncs folders inside it).", st.migratedFrom)}</Notice>}
      {st.deviceID && <DeviceID id={st.deviceID} />}
      <div className="grid gap-4 md:grid-cols-2">
        <Folders key={st.binds.map((b) => b.src + b.rw).join("|")} st={st} />
        <div className="space-y-4">
          <Devices st={st} />
          {st.folders.length > 0 && (
            <div>
              <h3 className="mb-1 flex items-center gap-2 text-[13px] font-semibold"><FolderSync size={15} className="text-accent" />{tr("Syncthing folders")}</h3>
              <ul className="space-y-0.5 text-[13px]">
                {st.folders.map((f) => <li key={f.id}>{f.label || f.id} <span className="text-muted text-[12px]">· {folderTypeLabel(f.type)} · {f.devices === 0 ? tr("not shared yet") : tr("shared with {0} devices", f.devices)}{!simple && ` · ${f.id}`}</span></li>)}
              </ul>
            </div>
          )}
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2 border-t border-line pt-3">
        <Button variant="primary" icon={<ExternalLink size={14} />} disabled={!st.running} loading={open.isPending} onClick={() => open.mutate()}>{tr("Open Syncthing")}</Button>
        <Button icon={<RefreshCw size={14} />} loading={setup.isPending} onClick={() => setup.mutate()}>{tr("Set up again")}</Button>
        <Button icon={<ArrowDownToLine size={14} />} loading={update.isPending} onClick={() => update.mutate()}>{tr("Update now")}</Button>
        <Button variant="ghost" className="ml-auto text-danger" icon={<Trash2 size={14} />} onClick={() => setRemoving(true)}>{tr("Uninstall")}</Button>
      </div>
      <p className="text-muted text-[12px]">{tr("Its web interface opens on port {0} of the NAS, for administrators only. The first time, the browser may warn about the NAS certificate, as for the NAS itself.", st.guiPort)}</p>
      {removing && <ComponentUninstallModal id="syncthing" label="Syncthing" onClose={() => setRemoving(false)} />}
    </div>
  );
}

export default function SyncthingPage() {
  const { data: st, isLoading, error } = useQuery({ queryKey: ["syncthing"], queryFn: () => api.get<SyncthingState>("/api/syncthing") });
  const mode = st?.installed ? "native" : st?.container ? "container" : "";
  return (
    <div>
      <PageHeader title="Syncthing" subtitle={tr("Your folders kept the same on the NAS, your phones and computers")} icon={<FolderSync size={20} />} actions={<AppLink to="/apps"><Button>{tr("App Center")}</Button></AppLink>} />
      {isLoading ? <Spinner /> : error ? <ErrorBox error={error} /> : st && (
        <Card id="syncthing">
          <div className="mb-4 flex items-start gap-4" data-syncthing={mode || "none"}>
            <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl text-white" style={{ background: "linear-gradient(145deg, #38bdf8, #0369a1)" }}><FolderSync size={22} /></div>
            <div className="min-w-0">
              <h2 className="text-[16px] font-semibold">Syncthing{st.version && <span className="text-muted ml-2 text-[12px] font-normal">{st.version}</span>}</h2>
              <span className="flex flex-wrap items-center gap-1.5">
                {mode && <KindBadge kind={mode === "native" ? "package" : "container"} />}
                <LicenseBadge license="MPL-2.0" />
                {mode === "native" ? <Badge tone={st.running ? "ok" : "warn"} dot>{st.running ? tr("Running") : tr("Stopped")}</Badge> : !mode && <Badge>{tr("Not installed")}</Badge>}
              </span>
            </div>
          </div>
          {mode === "native" ? <Installed st={st} /> : mode === "container" ? <InContainer st={st} /> : <Install st={st} />}
        </Card>
      )}
    </div>
  );
}
