import { useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, FileArchive, Link2, Pause, Play, Plus, Settings as Cog, Trash2, X } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { DlFeed, DlItem, DlSettings, DlSettingsInfo, DlState, Me } from "../lib/types";
import { bytes } from "../lib/format";
import { Badge, Button, Card, Empty, ErrorBox, Field, Input, Modal, PageHeader, Progress, Spinner, Switch, useUI } from "../components/ui";
import { FolderPicker } from "../components/FolderPicker";
import { tr, trn } from "../lib/i18n";

const REFRESH = 5000;

const dlName = (d: DlItem) => d.bittorrent?.info?.name || (d.files?.[0]?.path ? d.files[0].path.split("/").pop() : "") || d.gid;

const statusBadge = (d: DlItem) => ({
  active: <Badge tone="accent">{tr("Downloading")}</Badge>,
  waiting: <Badge>{tr("Waiting")}</Badge>,
  paused: <Badge tone="warn">{tr("Paused")}</Badge>,
  error: <Badge tone="danger" title={d.errorMessage}>{tr("Error")}</Badge>,
  complete: <Badge tone="ok">{tr("Finished")}</Badge>,
  removed: <Badge>{tr("Removed")}</Badge>,
})[d.status];

const pct = (d: DlItem) => (d.totalLength > 0 ? Math.min(100, (d.completedLength / d.totalLength) * 100) : 0);

const eta = (d: DlItem) => {
  if (d.downloadSpeed <= 0 || d.totalLength <= 0) return "";
  const s = Math.max(1, Math.round((d.totalLength - d.completedLength) / d.downloadSpeed));
  return s > 3600 ? tr("about {0} h", (s / 3600).toFixed(1)) : s > 60 ? tr("about {0} min", Math.round(s / 60)) : tr("{0} s", s);
};

/** The "Add a download" dialog: addresses (one per line, magnet links too),
 * a .torrent file, and an optional folder and file name. */
function AddDownload({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const [uris, setUris] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [dir, setDir] = useState("");
  const [out, setOut] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);
  const add = useAction(async () => {
    const list = uris.split("\n").map((s) => s.trim()).filter(Boolean);
    if (file) {
      const buf = await file.arrayBuffer();
      const b64 = btoa(String.fromCharCode(...new Uint8Array(buf)));
      return api.post("/api/downloads", { torrent: b64, dir: dir || undefined, out: out || undefined });
    }
    return api.post("/api/downloads", { uris: list, dir: dir || undefined, out: out || undefined });
  }, {
    success: (r) => trn((r as { added?: number }).added ?? 1, "Download added", "{0} downloads added"),
    onDone: () => { qc.invalidateQueries({ queryKey: ["downloads"] }); onClose(); },
  });
  const canAdd = (uris.split("\n").some((s) => s.trim()) || file) && !add.isPending;
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><Plus size={16} />{tr("Add a download")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={add.isPending} disabled={!canAdd} onClick={() => add.mutate()}>{tr("Add")}</Button>
    </>}>
      <div className="space-y-4">
        <Field label={tr("Addresses (one per line; http, ftp, magnet…)")} hint={tr("Each line becomes its own download in the queue.")}>
          <textarea className="input h-28 w-full mono text-[12.5px]" value={uris} onChange={(e) => { setUris(e.target.value); setFile(null); }} placeholder={"https://…\nmagnet:?xt=urn:btih:…"} />
        </Field>
        <Field label={tr("Or a .torrent file")}>
          <input ref={inputRef} type="file" accept=".torrent,application/x-bittorrent" className="text-[12.5px]" onChange={(e) => { setFile(e.target.files?.[0] ?? null); if (e.target.files?.length) setUris(""); }} />
          {file && <div className="mt-1 flex items-center gap-2 text-[12.5px] text-muted"><FileArchive size={14} />{file.name}<Button size="sm" variant="ghost" icon={<X size={13} />} onClick={() => { setFile(null); if (inputRef.current) inputRef.current.value = ""; }} /></div>}
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("Folder (optional)")} hint={tr("Default: the folder set in the settings")}>
            <FolderPicker value={dir} onChange={setDir} placeholder={tr("Default folder")} allowShare={false} />
          </Field>
          <Field label={tr("File name (optional)")}>
            <Input value={out} onChange={(e) => setOut(e.target.value)} placeholder={tr("Rename the download")} />
          </Field>
        </div>
        <ErrorBox error={add.error} />
      </div>
    </Modal>
  );
}

/** The settings dialog (administrators): folder, limits, night window,
 * yt-dlp, watched feeds, enable. */
function DlSettingsModal({ info, onClose }: { info: DlSettingsInfo; onClose: () => void }) {
  const qc = useQueryClient();
  const [s, setS] = useState<DlSettings>({ ...info.settings });
  const set = (k: keyof DlSettings, v: DlSettings[keyof DlSettings]) => setS({ ...s, [k]: v });
  const save = useAction(() => api.put("/api/downloads/settings", s), {
    success: tr("Settings saved"),
    onDone: () => { qc.invalidateQueries({ queryKey: ["downloads"] }); qc.invalidateQueries({ queryKey: ["downloads-settings"] }); onClose(); },
  });
  const feed = (i: number, f: DlFeed) => set("feeds", (s.feeds ?? []).map((x, j) => (j === i ? f : x)));
  return (
    <Modal open wide="xl" onClose={onClose} title={<span className="flex items-center gap-2"><Cog size={16} />{tr("Download manager settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-5">
        <Switch checked={!!s.enabled} onChange={(v) => set("enabled", v)} label={tr("Enable the download manager")} hint={tr("aria2 runs on this NAS under its own account. Each download appears in the chosen folder once complete (a torrent then stops sharing). Installed as a component if needed.")} />
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("Download folder")} hint={tr("A folder of a shared folder; created if needed")} className="sm:col-span-2">
            <FolderPicker value={s.dir ?? ""} onChange={(v) => set("dir", v)} allowShare={false} />
          </Field>
          <Field label={tr("Downloads at once")} hint={tr("1 to 20")}>
            <Input type="number" min={1} max={20} value={s.maxConcurrent ?? 5} onChange={(e) => set("maxConcurrent", Math.max(1, Math.min(20, parseInt(e.target.value, 10) || 5)))} />
          </Field>
          <Field label={tr("Download speed limit (KiB/s)")} hint={tr("0 = unlimited")}>
            <Input type="number" min={0} value={s.downloadLimit ?? 0} onChange={(e) => set("downloadLimit", Math.max(0, parseInt(e.target.value, 10) || 0))} />
          </Field>
          <Field label={tr("Upload speed limit (KiB/s)")} hint={tr("0 = unlimited; BitTorrent shares while downloading")}>
            <Input type="number" min={0} value={s.uploadLimit ?? 0} onChange={(e) => set("uploadLimit", Math.max(0, parseInt(e.target.value, 10) || 0))} />
          </Field>
          <Field label={tr("Night download limit (KiB/s)")} hint={tr("0 = same limit all day")}>
            <Input type="number" min={0} value={s.nightLimit ?? 0} onChange={(e) => set("nightLimit", Math.max(0, parseInt(e.target.value, 10) || 0))} />
          </Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label={tr("Night from")}><Input type="time" value={s.nightStart ?? "22:00"} onChange={(e) => set("nightStart", e.target.value)} /></Field>
            <Field label={tr("Night until")}><Input type="time" value={s.nightEnd ?? "08:00"} onChange={(e) => set("nightEnd", e.target.value)} /></Field>
          </div>
        </div>
        <Switch checked={!!s.useYtdlp} onChange={(v) => set("useYtdlp", v)} disabled={!info.ytdlpInstalled}
          label={tr("Resolve video pages with yt-dlp")}
          hint={info.ytdlpInstalled ? tr("A YouTube, PeerTube… page address is turned into the direct media address before downloading.") : tr("Install the yt-dlp component to enable this (Settings, components).")} />
        <div>
          <div className="text-[13px] font-medium">{tr("Watched RSS/Atom feeds")}</div>
          <p className="mt-1 text-[12.5px] text-muted">{tr("New items are downloaded automatically; the filter is a regular expression on the title (empty = everything).")}</p>
          <div className="mt-2 space-y-2">
            {(s.feeds ?? []).map((f, i) => (
              <div key={i} className="grid gap-2 rounded-xl border border-line p-3 sm:grid-cols-[1fr_140px_80px]">
                <Input value={f.url} placeholder="https://…/rss.xml" aria-label={tr("Feed address")} onChange={(e) => feed(i, { ...f, url: e.target.value })} />
                <Input value={f.filter ?? ""} placeholder={tr("Filter (regex)")} aria-label={tr("Filter")} onChange={(e) => feed(i, { ...f, filter: e.target.value })} />
                <div className="flex items-center gap-2">
                  <Switch checked={!!f.enabled} onChange={(v) => feed(i, { ...f, enabled: v })} label={tr("On")} aria-label={tr("Feed enabled")} />
                  <Button size="sm" variant="ghost" icon={<Trash2 size={14} />} title={tr("Remove this feed")} onClick={() => set("feeds", (s.feeds ?? []).filter((_, j) => j !== i))} />
                </div>
              </div>
            ))}
            <Button size="sm" icon={<Plus size={14} />} onClick={() => set("feeds", [...(s.feeds ?? []), { url: "", enabled: true }])}>{tr("Add a feed")}</Button>
          </div>
        </div>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function Row({ d, onChanged }: { d: DlItem; onChanged: () => void }) {
  const { confirm } = useUI();
  const act = useAction((a: { url: string; body?: unknown }) => a.body ? api.post(a.url, a.body) : api.post(a.url), {
    onDone: onChanged,
  });
  const remove = async () => {
    if (await confirm({ title: tr("Remove this download?"), text: d.status === "active" || d.status === "waiting" ? tr("The partial file is deleted.") : tr("The entry is removed from the list; the downloaded files stay."), danger: true })) {
      act.mutate({ url: `/api/downloads/${d.gid}/remove?force=${d.status === "active" || d.status === "waiting" ? "1" : "0"}` });
    }
  };
  return (
    <tr>
      <td className="min-w-0 max-w-[320px]">
        <div className="flex items-center gap-2">
          {d.bittorrent ? <FileArchive size={15} className="shrink-0 text-accent" /> : <Link2 size={15} className="shrink-0 text-muted" />}
          <div className="min-w-0">
            <div className="truncate text-[13px] font-medium" title={dlName(d)}>{dlName(d)}</div>
            <div className="mono truncate text-[11px] text-muted" title={d.dir}>{d.dir}</div>
          </div>
        </div>
      </td>
      <td className="w-40">
        <Progress value={pct(d)} tone={d.status === "error" ? "danger" : d.status === "complete" ? "ok" : "accent"} />
        <div className="mt-1 text-[11.5px] text-muted">{d.totalLength > 0 ? tr("{0} of {1}", bytes(d.completedLength), bytes(d.totalLength)) : bytes(d.completedLength)}{d.uploadLength > 0 ? ` · ↑ ${bytes(d.uploadLength)}` : ""}</div>
      </td>
      <td className="whitespace-nowrap text-[12px] text-muted">
        {d.status === "active" && <>↓ {bytes(d.downloadSpeed)}/s{eta(d) ? ` · ${eta(d)}` : ""}</>}
        {d.status === "paused" && tr("Paused")}
        {d.status === "waiting" && tr("In queue")}
      </td>
      <td>{statusBadge(d)}</td>
      <td className="whitespace-nowrap text-right">
        {(d.status === "active" || d.status === "waiting") && <Button size="sm" variant="ghost" icon={<Pause size={14} />} title={tr("Pause")} onClick={() => act.mutate({ url: `/api/downloads/${d.gid}/pause` })} />}
        {d.status === "paused" && <Button size="sm" variant="ghost" icon={<Play size={14} />} title={tr("Resume")} onClick={() => act.mutate({ url: `/api/downloads/${d.gid}/unpause` })} />}
        <Button size="sm" variant="ghost" icon={<Trash2 size={14} />} title={tr("Remove")} onClick={remove} />
      </td>
    </tr>
  );
}

export default function Downloads({ me }: { me: Me }) {
  const { confirm } = useUI();
  const qc = useQueryClient();
  const { data, isLoading, error } = useQuery({ queryKey: ["downloads"], queryFn: () => api.get<DlState>("/api/downloads"), refetchInterval: REFRESH });
  const settings = useQuery({ queryKey: ["downloads-settings"], queryFn: () => api.get<DlSettingsInfo>("/api/downloads/settings"), enabled: me.role === "admin", staleTime: 30000 });
  const install = useAction(() => api.post("/api/system/components/dl/install"), { success: tr("Installation started: watch the jobs"), onDone: () => qc.invalidateQueries({ queryKey: ["downloads"] }) });
  const purge = useAction(() => api.post("/api/downloads/purge"), { success: tr("Finished list cleared"), onDone: () => qc.invalidateQueries({ queryKey: ["downloads"] }) });
  const [add, setAdd] = useState(false);
  const [cfg, setCfg] = useState(false);
  const refresh = () => qc.invalidateQueries({ queryKey: ["downloads"] });

  const header = <PageHeader title={tr("Downloads")} subtitle={tr("HTTP, FTP, BitTorrent and magnet links, queued on the NAS")} icon={<Download size={20} />}
    actions={<>
      <Button size="sm" icon={<Plus size={14} />} variant="primary" disabled={!data?.installed || !data?.running} onClick={() => setAdd(true)}>{tr("Add")}</Button>
      {me.role === "admin" && <Button size="sm" icon={<Cog size={14} />} onClick={() => setCfg(true)}>{tr("Settings")}</Button>}
    </>} />;

  if (isLoading || !data) return <div>{header}<ErrorBox error={error} /><Spinner /></div>;
  if (!data.installed) {
    return <div>{header}<Card><Empty icon={<Download />} title={tr("The download manager is not installed")} text={me.role === "admin" ? tr("aria2 is a small component installed from the interface; it runs on the NAS itself and never exposes its control API outside the loopback interface.") : tr("Ask an administrator of the NAS to install it.")} action={me.role === "admin" && <Button variant="primary" loading={install.isPending} onClick={() => install.mutate()}>{tr("Install")}</Button>} /></Card></div>;
  }
  if (me.role === "admin" && !data.running && data.settings.enabled) {
    return <div>{header}<Card><Empty icon={<Download />} title={tr("The download manager is not running")} text={tr("It is enabled but its service is off: check the services (systemd) or restart it from the settings.")} action={<Button variant="primary" onClick={() => setCfg(true)}>{tr("Settings")}</Button>} /></Card></div>;
  }
  const all = [...(data.active ?? []), ...(data.waiting ?? []), ...(data.stopped ?? [])];
  const st = data.stats;
  const n = (x?: string) => parseInt(x ?? "0", 10) || 0;
  return (
    <div>
      {header}
      <ErrorBox error={error} />
      <div className="mb-4 grid grid-cols-2 gap-3 sm:grid-cols-5">
        <Card><div className="text-[12px] text-muted">{tr("Active")}</div><div className="text-[20px] font-semibold">{st ? n(st.numActive) : "—"}</div></Card>
        <Card><div className="text-[12px] text-muted">{tr("Waiting")}</div><div className="text-[20px] font-semibold">{st ? n(st.numWaiting) : "—"}</div></Card>
        <Card><div className="text-[12px] text-muted">{tr("Finished / errors")}</div><div className="text-[20px] font-semibold">{st ? n(st.numStopped) : "—"}</div></Card>
        <Card><div className="text-[12px] text-muted">{tr("Download speed")}</div><div className="text-[20px] font-semibold">{st ? `${bytes(n(st.downloadSpeed))}/s` : "—"}</div></Card>
        <Card><div className="text-[12px] text-muted">{tr("Upload speed")}</div><div className="text-[20px] font-semibold">{st ? `${bytes(n(st.uploadSpeed))}/s` : "—"}</div></Card>
      </div>
      <Card pad={false}
        actions={data.stopped?.length ? <Button size="sm" variant="ghost" icon={<Trash2 size={14} />} loading={purge.isPending} onClick={async () => { if (await confirm({ title: tr("Clear the finished list?"), text: tr("Only the list entries are removed; the downloaded files stay in the folder."), danger: true })) purge.mutate(); }}>{tr("Purge the list")}</Button> : undefined}>
        {!all.length ? (
          <Empty icon={<Download />} title={tr("No download")} text={tr("Add an address, a magnet link or a .torrent file: it lands in the download folder of the NAS, ready to share.")} action={<Button variant="primary" icon={<Plus size={14} />} onClick={() => setAdd(true)}>{tr("Add a download")}</Button>} />
        ) : (
          <div className="overflow-x-auto">
            <table className="table">
              <thead><tr><th>{tr("Download")}</th><th className="w-40">{tr("Progress")}</th><th>{tr("Speed")}</th><th>{tr("State")}</th><th /></tr></thead>
              <tbody>{all.map((d) => <Row key={d.gid} d={d} onChanged={refresh} />)}</tbody>
            </table>
          </div>
        )}
      </Card>
      {add && <AddDownload onClose={() => setAdd(false)} />}
      {cfg && settings.data && <DlSettingsModal info={settings.data} onClose={() => setCfg(false)} />}
    </div>
  );
}
