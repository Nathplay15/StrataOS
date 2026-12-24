import { createPortal } from "react-dom";
import { useContext, useEffect, useRef, useState, type DragEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArchiveRestore, ChevronRight, Download, Eye, EyeOff, File, FileArchive, FileAudio, FileImage, FileSpreadsheet, FileText, FilePlus, FileVideo, Folder, FolderOpen, FolderPlus, FolderUp, HardDrive, History, Info, Link2, Lock, Monitor, PackageOpen, Pencil, Share2, Tag, Trash2, Upload } from "lucide-react";
import { api, q } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { FileEntry, Me, Share, UserQuota } from "../lib/types";
import { bytes, cx, dateTime, pct } from "../lib/format";
import { ShareLinkModal } from "../components/ShareLinkModal";
import { PropertiesModal } from "../components/PropertiesModal";
import { RecycleBinModal } from "../components/RecycleBinModal";
import { VersionsModal } from "../components/VersionsModal";
import { SnapshotsBrowser } from "../components/SnapshotsBrowser";
import { RestoreWizard } from "../components/RestoreWizard";
import { CastButton } from "../components/Cast";
import { Button, Card, Checkbox, Empty, ErrorBox, Field, Input, Modal, Notice, PageHeader, Progress, Spinner, useUI } from "../components/ui";
import { Workspace, tabFor, type OpenTab } from "../components/files/Workspace";
import { OpenWith } from "../components/files/common";
import { fileKind, officeType, type OfficeStatus } from "../lib/filetypes";
import { InWindow } from "../desktop/context";
import { tr, trn } from "../lib/i18n";
import { modeWords } from "../lib/shares";
import { useIntent } from "../lib/intent";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { ConnectShare } from "../components/ConnectShare";
import { LabelChips, LabelFilter, LabelsModal, LockBadge, LockModal, OpenBadge } from "../components/files/LockLabels";
import type { FileLabel, FileLock } from "../lib/filelock";

const ROOT = "/srv/strata";

function icon(e: FileEntry) {
  if (e.dir && e.encrypted) return <Lock size={18} className="text-ok" />;
  if (e.dir) return <Folder size={18} className="text-accent" fill="currentColor" fillOpacity={0.15} />;
  switch (fileKind(e.name)) {
    case "image": return <FileImage size={18} className="text-ok" />;
    case "video": return <FileVideo size={18} className="text-warn" />;
    case "audio": return <FileAudio size={18} className="text-warn" />;
    case "sheet": return <FileSpreadsheet size={18} className="text-ok" />;
    case "archive": return <FileArchive size={18} className="text-muted" />;
    case "pdf": case "docx": case "document": return <FileText size={18} className="text-accent" />;
    case "text": case "markdown": return <FileText size={18} className="text-muted" />;
  }
  return <File size={18} className="text-muted" />;
}

export default function Files() {
  const { confirm, toast } = useUI();
  const qc = useQueryClient();
  const [path, setPath] = useState(ROOT);
  const [hidden, setHidden] = useState(false);
  const [sel, setSel] = useState<string[]>([]);
  const [mkdir, setMkdir] = useState<string | null>(null);
  const [rename, setRename] = useState<{ from: string; name: string } | null>(null);
  const [share, setShare] = useState<{ path: string; name: string; dir: boolean } | null>(null);
  const [props, setProps] = useState<FileEntry | null>(null);
  const [zip, setZip] = useState<{ name: string; paths: string[] } | null>(null);
  const [versions, setVersions] = useState<{ path: string; name: string } | null>(null);
  const [snapshots, setSnapshots] = useState<{ path: string; name: string } | null>(null);
  const [restoreAt, setRestoreAt] = useState<string | null>(null);
  const [menu, setMenu] = useState<{ x: number; y: number; e: FileEntry } | null>(null);
  // File locking and shared labels (components/files/LockLabels.tsx).
  const [lockFor, setLockFor] = useState<{ path: string; name: string } | null>(null);
  const [labelsFor, setLabelsFor] = useState<string[] | null>(null);
  const [labelFilter, setLabelFilter] = useState("");
  const [everywhere, setEverywhere] = useState(false);
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me"), staleTime: 60000 });
  const admin = me.data?.role === "admin";
  const [tabs, setTabs] = useState<OpenTab[]>([]);
  const [active, setActive] = useState<string | null>(null);
  const [dirty, setDirtyMap] = useState<Record<string, boolean>>({});
  const [newFile, setNewFile] = useState<string | null>(null);
  const inWindow = useContext(InWindow);
  const [upload, setUpload] = useState<{ pct: number; name: string } | null>(null);
  const [drag, setDrag] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);

  const myQuotas = useQuery({ queryKey: ["my-quotas"], queryFn: () => api.get<UserQuota[]>("/api/me/quotas"), staleTime: 60000 });
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares"), staleTime: 60000 });
  const ui = useUILevel(me.data);
  // Simple mode and plain users: the root is the shared folders one can
  // open, not the volumes they live on (advanced mode for administrators).
  const sharesRoot = !admin || simpleMode(ui);
  // The shared folder holding the current folder (its recycle bin, its
  // address for a computer, the start of the path shown).
  const here = (shares.data ?? []).filter((s) => path === s.path || path.startsWith(s.path + "/")).sort((a, b) => b.path.length - a.path.length)[0];
  const bin = here?.recycleBin && !path.slice(here.path.length).startsWith("/.recycle") ? here : undefined;
  const [recycle, setRecycle] = useState(false);
  const [connect, setConnect] = useState<string | null>(null);
  const atShares = sharesRoot && path === ROOT;
  const listing = useQuery({
    queryKey: ["files", path, hidden],
    queryFn: () => api.get<{ path: string; entries: FileEntry[]; writable: boolean; encrypted?: boolean; labels?: FileLabel[]; labelShare?: string; canLabel?: boolean; lock?: FileLock }>(`/api/files${q({ path, hidden: hidden ? 1 : undefined })}`),
    enabled: !atShares,
  });
  const sharesList = (shares.data ?? []).filter((s) => !s.locked || admin);
  const data = atShares
    ? { path: ROOT, writable: false, encrypted: false, entries: sharesList.map((s): FileEntry => ({ name: s.name, path: s.path, dir: true, size: 0, mode: "", modTime: "", link: false })) }
    : listing.data;
  const isLoading = atShares ? shares.isLoading : listing.isLoading;
  const error = atShares ? shares.error : listing.error;
  const office = useQuery({ queryKey: ["office-status"], queryFn: () => api.get<OfficeStatus>("/api/office/status"), staleTime: 60000 });
  const labelList = atShares ? [] : listing.data?.labels ?? [];
  // A label filter applies to one shared folder: dropped when leaving it.
  const labelShare = atShares ? undefined : listing.data?.labelShare;
  const [filterShare, setFilterShare] = useState<string | undefined>(undefined);
  const activeFilter = labelFilter && filterShare === labelShare && labelList.some((l) => l.id === labelFilter) ? labelFilter : "";
  const found = useQuery({
    queryKey: ["files-labeled", path, activeFilter],
    queryFn: () => api.get<{ entries: FileEntry[]; truncated: boolean }>(`/api/files/labels/find${q({ path, label: activeFilter })}`),
    enabled: !!activeFilter && everywhere,
  });
  const go = (p: string) => { setPath(p); setSel([]); setActive(null); };

  // Tabs: one per open file; reopening a file shows its tab.
  const openTab = (t: OpenTab) => {
    setTabs((l) => (l.some((x) => x.id === t.id) ? l : [...l, t]));
    setActive(t.id);
  };
  const open = (e: FileEntry) => {
    if (e.dir) return go(e.path);
    // Ciphertext: nothing to preview, only the raw (encrypted) file.
    if (data?.encrypted) return void (window.location.href = `/api/files/download${q({ path: e.path })}`);
    const kind = fileKind(e.name);
    // OnlyOffice, when set up, stays the default for the documents it edits;
    // "Open with" offers the built-in previews.
    const oo = officeType(office.data, e.name) && (kind === "other" || kind === "docx" || kind === "document" || (kind === "sheet" && !/\.(csv|tsv)$/i.test(e.name)));
    openTab(tabFor(e, oo ? "office" : kind));
  };
  // Opened from the global search: show the folder, and the file in a tab.
  useIntent("files", (i) => {
    go(i.dir);
    if (i.file) open(i.file);
  });
  const closeTab = async (id: string) => {
    if (dirty[id] && !(await confirm({ title: tr("Close without saving?"), text: tr("Your changes to this file will be lost."), confirm: tr("Close"), danger: true }))) return;
    setTabs((l) => {
      const i = l.findIndex((x) => x.id === id);
      const next = l.filter((x) => x.id !== id);
      if (active === id) setActive(next.length ? next[Math.min(i, next.length - 1)].id : null);
      return next;
    });
    setDirtyMap(({ [id]: _, ...rest }) => rest);
  };
  const anyDirty = Object.values(dirty).some(Boolean);
  useEffect(() => {
    if (!anyDirty) return;
    const h = (e: BeforeUnloadEvent) => { e.preventDefault(); };
    window.addEventListener("beforeunload", h);
    return () => window.removeEventListener("beforeunload", h);
  }, [anyDirty]);
  const createFile = (name: string) => {
    if (entries.some((x) => x.name === name)) return toast(tr("A file with this name already exists"), "error");
    const p = `${path}/${name}`;
    setNewFile(null);
    const kind = fileKind(name);
    openTab(tabFor({ name, path: p, dir: false, size: 0, mode: "", modTime: new Date().toISOString(), link: false }, kind === "markdown" ? "markdown" : "text", true));
  };
  // Through the recycle bin of the share when it has one (deleted for good only from the bin).
  const del = useAction((paths: string[]) => api.post<{ recycled: number; deleted: number }>("/api/files/trash", { paths }), {
    success: (r: { recycled: number; deleted: number }) => (r.recycled ? trn(r.recycled, "{0} item moved to the recycle bin", "{0} items moved to the recycle bin") : tr("Deleted")),
    onDone: () => setSel([]),
  });
  const askDelete = async (paths: string[]) => {
    const ok = bin
      ? await confirm({ title: tr("Move to the recycle bin?"), text: trn(paths.length, "{0} item goes to the recycle bin of {1}: you can get it back from there.", "{0} items go to the recycle bin of {1}: you can get them back from there.", bin.name), confirm: tr("Move to the recycle bin") })
      : await confirm({ title: tr("Delete permanently?"), text: trn(paths.length, "{0} item will be deleted for good: this folder has no recycle bin.", "{0} items will be deleted for good: this folder has no recycle bin."), danger: true });
    if (ok) del.mutate(paths);
  };
  const mk = useAction((p: string) => api.post("/api/files/mkdir", { path: p }), { success: tr("Folder created"), onDone: () => setMkdir(null) });
  const mv = useAction((p: { from: string; to: string }) => api.post("/api/files/rename", p), { success: tr("Renamed"), onDone: () => setRename(null) });
  const compress = useAction((p: { paths: string[]; name: string }) => api.post("/api/files/compress", p), { onDone: () => setZip(null) });
  const extract = useAction((p: string) => api.post("/api/files/archive/extract", { path: p }));
  const zipName = (paths: string[]) => `${(entries.find((e) => e.path === paths[0])?.name ?? "Archive").replace(/\.[^.]+$/, "")}.zip`;

  /** Uploads files; each item may carry a relative path (folder uploads). */
  const doUpload = (files: FileList | File[] | { file: File; rel: string }[]) => {
    type Item = { file: File; rel: string };
    const list: Item[] = Array.from(files as ArrayLike<File | Item>).map((x): Item => {
      if ("file" in x) return x;
      const f = x as File & { webkitRelativePath?: string };
      return { file: f, rel: f.webkitRelativePath || f.name };
    });
    if (!list.length) return;
    const fd = new FormData();
    for (const { file, rel } of list) fd.append("file", file, rel);
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `/api/files/upload${q({ path })}`);
    xhr.setRequestHeader("X-Strata", "1");
    xhr.upload.onprogress = (e) => e.lengthComputable && setUpload({ pct: (e.loaded / e.total) * 100, name: list.length === 1 ? list[0].rel : tr("{0} files", list.length) });
    xhr.onload = () => {
      setUpload(null);
      if (xhr.status >= 300) toast(JSON.parse(xhr.responseText || "{}").error ?? tr("Send failed"), "error");
      else toast(trn(list.length, "{0} file uploaded", "{0} files uploaded"));
      qc.invalidateQueries({ queryKey: ["files"] });
    };
    xhr.onerror = () => { setUpload(null); toast(tr("Send failed"), "error"); };
    setUpload({ pct: 0, name: list[0].rel });
    xhr.send(fd);
  };

  // Dropped folders are walked recursively so their structure is kept.
  const onDrop = async (e: DragEvent) => {
    e.preventDefault();
    setDrag(false);
    if (!data?.writable) return;
    const entries = Array.from(e.dataTransfer.items).map((i) => i.webkitGetAsEntry?.()).filter(Boolean) as FileSystemEntry[];
    if (!entries.some((x) => x.isDirectory)) return doUpload(e.dataTransfer.files);
    const out: { file: File; rel: string }[] = [];
    const walk = async (entry: FileSystemEntry, prefix: string): Promise<void> => {
      if (entry.isFile) {
        const file = await new Promise<File>((res, rej) => (entry as FileSystemFileEntry).file(res, rej));
        out.push({ file, rel: prefix + entry.name });
      } else if (entry.isDirectory) {
        const reader = (entry as FileSystemDirectoryEntry).createReader();
        // readEntries returns batches: call it until it returns nothing.
        for (;;) {
          const batch = await new Promise<FileSystemEntry[]>((res, rej) => reader.readEntries(res, rej));
          if (!batch.length) break;
          for (const child of batch) await walk(child, `${prefix}${entry.name}/`);
        }
      }
    };
    for (const entry of entries) await walk(entry, "");
    doUpload(out);
  };

  // The path shown: from the shared folder (simple mode, plain users), else from the volumes.
  const crumbBase = sharesRoot && here ? here.path.slice(0, here.path.length - here.name.length - 1) : ROOT;
  const crumbs = path === ROOT ? [] : sharesRoot && here ? [here.name, ...path.slice(here.path.length + 1).split("/").filter(Boolean)] : path.slice(ROOT.length + 1).split("/");
  const crumbPath = (i: number) => (sharesRoot && here ? [here.path, ...crumbs.slice(1, i + 1)].join("/") : `${crumbBase}/${crumbs.slice(0, i + 1).join("/")}`);
  const entries = activeFilter
    ? everywhere ? found.data?.entries ?? [] : (data?.entries ?? []).filter((e) => e.labels?.includes(activeFilter))
    : data?.entries ?? [];
  // Search results sit in subfolders: their path from here.
  const shownName = (e: FileEntry) => (activeFilter && everywhere && e.path.startsWith(path + "/") ? e.path.slice(path.length + 1) : e.name);
  const lockedByOther = (e: FileEntry) => !!e.lock && !e.lock.mine;
  const allSel = entries.length > 0 && sel.length === entries.length;
  const download = (p: string) => { window.location.href = `/api/files/download${q({ path: p })}`; };

  const editing = active !== null;
  return (
    <div className={cx(editing && "flex flex-col", editing && (inWindow ? "h-full" : "h-[calc(100vh-7rem)]"))}>
    {tabs.length > 0 && (
      <div className={cx("flex min-h-0 flex-col", editing && "flex-1 max-md:fixed max-md:inset-0 max-md:z-[60] max-md:bg-bg max-md:p-1", !editing && "mb-3")}>
        <Workspace tabs={tabs} active={active} dirty={dirty} office={office.data}
          setDirty={(id, v) => setDirtyMap((d) => ({ ...d, [id]: v }))}
          onActivate={setActive} onClose={closeTab} onOpen={openTab}
          onReplace={(id, t) => setTabs((l) => l.map((x) => (x.id === id ? { ...t, id } : x)))} />
      </div>
    )}
    <div className={cx(editing && "hidden")} onDragOver={(e) => { e.preventDefault(); if (data?.writable) setDrag(true); }} onDragLeave={() => setDrag(false)} onDrop={onDrop}>
      <PageHeader title={tr("Files")} subtitle={sharesRoot ? tr("Your shared folders and their files") : tr("Browse and manage the files on your volumes")} icon={<FolderOpen size={20} />} actions={<>
        {here?.smb && <Button variant="ghost" icon={<Monitor size={15} />} onClick={() => setConnect(here.name)}>{tr("Open on my computer")}</Button>}
        {bin && <Button variant="ghost" icon={<ArchiveRestore size={15} />} onClick={() => setRecycle(true)}>{tr("Recycle bin")}</Button>}
        {path !== ROOT && <Button variant="ghost" icon={<History size={15} />} onClick={() => setSnapshots({ path, name: crumbs[crumbs.length - 1] ?? "" })}>{tr("Previous versions")}</Button>}
        <Button variant="ghost" icon={hidden ? <EyeOff size={15} /> : <Eye size={15} />} onClick={() => setHidden(!hidden)}>{hidden ? tr("Hide hidden") : tr("Hidden files")}</Button>
        <Button icon={<FolderPlus size={15} />} disabled={!data?.writable} onClick={() => setMkdir("")}>{tr("Folder")}</Button>
        <Button icon={<FilePlus size={15} />} disabled={!data?.writable || path === ROOT} onClick={() => setNewFile("")}>{tr("New file")}</Button>
        <Button variant="primary" icon={<Upload size={15} />} disabled={!data?.writable} onClick={() => fileInput.current?.click()}>{tr("Send")}</Button>
        <input ref={fileInput} type="file" multiple hidden onChange={(e) => { if (e.target.files) doUpload(e.target.files); e.target.value = ""; }} />
        <Button icon={<FolderUp size={15} />} disabled={!data?.writable} onClick={() => folderInput.current?.click()}>{tr("Upload a folder")}</Button>
        <input ref={folderInput} type="file" multiple hidden {...{ webkitdirectory: "" }} onChange={(e) => { if (e.target.files) doUpload(e.target.files); e.target.value = ""; }} />
      </>} />

      {!!myQuotas.data?.length && (
        <div className="mb-4 flex flex-wrap gap-3">
          {myQuotas.data.map((q) => (
            <div key={q.kind + q.target} className="card min-w-[220px] flex-1 px-4 py-2.5 text-[12.5px]">
              <div className="mb-1.5 flex justify-between"><span>{tr("My space on")}{" "}{q.name}</span><span className="text-muted">{bytes(q.used)} / {bytes(q.limit)}</span></div>
              <Progress value={pct(q.used, q.limit)} />
            </div>
          ))}
        </div>
      )}
      <div className="mb-4 flex flex-wrap items-center gap-1 text-[13px]">
        <button onClick={() => go(ROOT)} className="flex items-center gap-1.5 rounded-lg px-2 py-1 hover:bg-panel-2">{sharesRoot ? <Share2 size={15} /> : <HardDrive size={15} />} {" "}{sharesRoot ? tr("Shared folders") : tr("Storage")}</button>
        {crumbs.map((c, i) => (
          <span key={i} className="flex items-center gap-1">
            <ChevronRight size={14} className="text-muted" />
            <button onClick={() => go(crumbPath(i))} className="rounded-lg px-2 py-1 hover:bg-panel-2">{c}</button>
          </span>
        ))}
      </div>

      {!atShares && labelList.length > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-3 text-[13px]">
          <LabelFilter labels={labelList} value={activeFilter} onChange={(id) => { setLabelFilter(id); setFilterShare(labelShare); setSel([]); }} />
          {activeFilter && <Checkbox checked={everywhere} onChange={setEverywhere} label={tr("Also in the subfolders")} />}
          {activeFilter && everywhere && found.data?.truncated && <span className="text-muted">{tr("Only the first 500 are shown.")}</span>}
        </div>
      )}
      {data?.encrypted && (
        <div className="mb-4"><Notice>{tr("End-to-end encrypted folder: names and contents are encrypted by the StrataOS Sync desktop app and can only be read there, with the folder's passphrase. It is read-only here and has no previews.")}</Notice></div>
      )}
      {upload && (
        <div className="card mb-4 p-4">
          <div className="mb-2 flex justify-between text-[13px]"><span>{tr("Uploading")}{" "}{upload.name}</span><span>{upload.pct.toFixed(0)} %</span></div>
          <Progress value={upload.pct} />
        </div>
      )}

      {sel.length > 0 && (
        <div className="card mb-4 flex items-center gap-3 px-4 py-2.5 text-[13px]">
          <span>{trn(sel.length, "{0} item selected", "{0} items selected")}</span>
          <div className="flex-1" />
          {sel.length === 1 && <Button size="sm" variant="ghost" icon={<Download size={14} />} onClick={() => download(sel[0])}>{tr("Download")}</Button>}
          {sel.length === 1 && <Button size="sm" variant="ghost" icon={<Info size={14} />} onClick={() => setProps(entries.find((e) => e.path === sel[0]) ?? null)}>{tr("Properties")}</Button>}
          {labelShare && !data?.encrypted && <Button size="sm" variant="ghost" icon={<Tag size={14} />} onClick={() => setLabelsFor(sel)}>{tr("Labels")}</Button>}
          {data?.writable && !data?.encrypted && <Button size="sm" variant="ghost" icon={<FileArchive size={14} />} onClick={() => setZip({ name: zipName(sel), paths: sel })}>{tr("Compress to ZIP")}</Button>}
          {data?.writable && !entries.some((e) => sel.includes(e.path) && lockedByOther(e)) && <Button size="sm" variant="danger" icon={<Trash2 size={14} />} onClick={() => askDelete(sel)}>{tr("Delete")}</Button>}
        </div>
      )}

      {recycle && bin && <RecycleBinModal share={bin.path} onClose={() => setRecycle(false)} />}
      {connect && <ConnectShare name={connect} onClose={() => setConnect(null)} />}
      <ErrorBox error={error} />
      <Card pad={false} className={cx(drag && "ring-2 ring-accent")}>
        {isLoading ? <Spinner /> : entries.length === 0 ? (
          activeFilter ? <Empty icon={<Tag />} title={tr("Nothing with this label here")} text={everywhere ? undefined : tr("Tick « Also in the subfolders » to look further.")} /> :
          <Empty icon={<Folder />} title={atShares ? tr("No shared folder for you yet") : path === ROOT ? tr("No volumes") : tr("Empty folder")} text={data?.writable ? tr("Drag and drop files here to upload them.") : undefined} />
        ) : (
          <div className="overflow-x-auto">
            <table className="table">
              <thead>
                <tr>
                  <th className="w-10"><Checkbox checked={allSel} onChange={(v) => setSel(v ? entries.map((e) => e.path) : [])} /></th>
                  <th>{tr("Name")}</th><th>{tr("Size")}</th><th>{tr("Modified")}</th><th className="hidden md:table-cell">{tr("Permissions")}</th><th />
                </tr>
              </thead>
              <tbody>
                {entries.map((e) => (
                  <tr key={e.path} onDoubleClick={() => open(e)} onContextMenu={(ev) => { if (path === ROOT) return; ev.preventDefault(); ev.stopPropagation(); setMenu({ x: ev.clientX, y: ev.clientY, e }); }}>
                    <td><Checkbox checked={sel.includes(e.path)} onChange={(v) => setSel(v ? [...sel, e.path] : sel.filter((x) => x !== e.path))} /></td>
                    <td>
                      <button className="flex items-center gap-2.5 text-left" onClick={() => open(e)}>
                        {icon(e)}<span className={cx("hover:text-accent", data?.encrypted && "mono text-[12px] text-muted")}>{shownName(e)}</span>
                        {atShares && sharesList.find((x) => x.path === e.path)?.description && <span className="text-muted text-[12px]">{sharesList.find((x) => x.path === e.path)!.description}</span>}
                        {e.encrypted && <span className="rounded-full bg-ok/10 px-2 py-0.5 text-[11px] text-ok">{tr("End-to-end encrypted")}</span>}
                        {e.offline && <span className="rounded-full bg-accent-soft px-2 py-0.5 text-[11px] text-accent" title={tr("Kept in the cloud (cloud tiering): opening it brings it back to the NAS first.")}>{tr("In the cloud")}</span>}
                      </button>
                      {(e.lock || e.openBy?.length || e.labels?.length) && (
                        <div className="mt-1 flex flex-wrap items-center gap-1.5 pl-7">
                          {e.lock && <LockBadge lock={e.lock} onClick={() => setLockFor({ path: e.path, name: e.name })} />}
                          {e.openBy && <OpenBadge who={e.openBy} />}
                          <LabelChips ids={e.labels} labels={labelList} />
                        </div>
                      )}
                    </td>
                    <td className="text-muted">{e.dir ? "—" : bytes(e.size)}</td>
                    <td className="text-muted text-[12.5px]">{e.modTime ? dateTime(e.modTime) : ""}</td>
                    <td className="hidden text-muted md:table-cell" title={e.mode}>{modeWords(e.mode)}</td>
                    <td className="text-right whitespace-nowrap">
                      {!e.dir && !data?.encrypted && <OpenWith entry={e} office={office.data} onOpen={openTab} />}
                      <Button size="sm" variant="ghost" icon={<Download size={14} />} onClick={() => download(e.path)} title={tr("Download")} />
                      {!e.dir && !data?.encrypted && <CastButton path={e.path} name={e.name} />}
                      {path !== ROOT && <Button size="sm" variant="ghost" icon={<History size={14} />} onClick={() => { const v = { path: e.path, name: e.name }; if (e.dir) setSnapshots(v); else setVersions(v); }} title={tr("Previous versions")} />}
                      {path !== ROOT && <Button size="sm" variant="ghost" icon={<Link2 size={14} />} onClick={() => setShare({ path: e.path, name: e.name, dir: e.dir })} title={tr("Share a link")} />}
                      {data?.writable && path !== ROOT && !lockedByOther(e) && <Button size="sm" variant="ghost" icon={<Pencil size={14} />} onClick={() => setRename({ from: e.path, name: e.name })} title={tr("Rename")} />}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {versions && <VersionsModal path={versions.path} name={versions.name} onClose={() => setVersions(null)} />}
      {snapshots && <SnapshotsBrowser path={snapshots.path} name={snapshots.name} onClose={() => setSnapshots(null)} />}
      {restoreAt && <RestoreWizard initialPath={restoreAt} onClose={() => setRestoreAt(null)} />}
      {menu && createPortal(
        <div className="fixed inset-0 z-[1000]" onClick={() => setMenu(null)} onContextMenu={(ev) => { ev.preventDefault(); setMenu(null); }}>
          <div className="card absolute min-w-52 p-1 text-[13px] shadow-lg" style={{ left: Math.min(menu.x, window.innerWidth - 230), top: Math.min(menu.y, window.innerHeight - 160) }} onClick={(ev) => ev.stopPropagation()}>
            <button className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left hover:bg-panel-2" onClick={() => { open(menu.e); setMenu(null); }}>{menu.e.dir ? <FolderOpen size={14} /> : <Eye size={14} />}{tr("Open")}</button>
            <button className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left hover:bg-panel-2" onClick={() => { download(menu.e.path); setMenu(null); }}><Download size={14} />{tr("Download")}</button>
            <button className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left hover:bg-panel-2" onClick={() => { const v = { path: menu.e.path, name: menu.e.name }; if (menu.e.dir) setSnapshots(v); else setVersions(v); setMenu(null); }}><History size={14} />{tr("Previous versions")}</button>
            {admin && <button className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left hover:bg-panel-2" onClick={() => { setRestoreAt(menu.e.path); setMenu(null); }}><ArchiveRestore size={14} />{tr("Previous versions / Restore…")}</button>}
            {!menu.e.dir && fileKind(menu.e.name) === "archive" && data?.writable && !data?.encrypted && <button className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left hover:bg-panel-2" onClick={() => { extract.mutate(menu.e.path); setMenu(null); }}><PackageOpen size={14} />{tr("Extract here")}</button>}
            {data?.writable && !data?.encrypted && <button className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left hover:bg-panel-2" onClick={() => { setZip({ name: zipName([menu.e.path]), paths: [menu.e.path] }); setMenu(null); }}><FileArchive size={14} />{tr("Compress to ZIP")}</button>}
            {!data?.encrypted && (menu.e.lock || data?.writable) && <button className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left hover:bg-panel-2" onClick={() => { setLockFor({ path: menu.e.path, name: menu.e.name }); setMenu(null); }}><Lock size={14} />{menu.e.lock ? (menu.e.lock.mine ? tr("Unlock…") : tr("Who has locked it?")) : tr("Lock…")}</button>}
            {labelShare && !data?.encrypted && <button className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left hover:bg-panel-2" onClick={() => { setLabelsFor([menu.e.path]); setMenu(null); }}><Tag size={14} />{tr("Labels…")}</button>}
            <button className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left hover:bg-panel-2" onClick={() => { setProps(menu.e); setMenu(null); }}><Info size={14} />{tr("Properties")}</button>
          </div>
        </div>, document.body,
      )}
      {lockFor && <LockModal path={lockFor.path} name={lockFor.name} admin={admin} onClose={() => setLockFor(null)} />}
      {labelsFor && labelShare && <LabelsModal folder={path} labels={labelList} canEdit={!!listing.data?.canLabel}
        items={labelsFor.map((p) => entries.find((e) => e.path === p) ?? { path: p })} onClose={() => setLabelsFor(null)} />}
      {share && <ShareLinkModal path={share.path} name={share.name} dir={share.dir} onClose={() => setShare(null)} />}
      {props && <PropertiesModal path={props.path} writable={!!data?.writable && !data?.encrypted} onClose={() => setProps(null)} />}
      <Modal open={!!zip} onClose={() => setZip(null)} title={tr("Compress to ZIP")} footer={<>
        <Button onClick={() => setZip(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!zip?.name} loading={compress.isPending} onClick={() => zip && compress.mutate({ paths: zip.paths, name: zip.name })}>{tr("Compress")}</Button>
      </>}>
        {zip && <Field label={tr("Archive name")} hint={tr("The archive is created in the current folder.")}><Input autoFocus className="mono" value={zip.name} onChange={(e) => setZip({ ...zip, name: e.target.value.replace(/\//g, "") })} onKeyDown={(e) => e.key === "Enter" && zip.name && compress.mutate({ paths: zip.paths, name: zip.name })} /></Field>}
      </Modal>
      <Modal open={mkdir !== null} onClose={() => setMkdir(null)} title={tr("New folder")} footer={<>
        <Button onClick={() => setMkdir(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!mkdir} loading={mk.isPending} onClick={() => mk.mutate(`${path}/${mkdir}`)}>{tr("Create")}</Button>
      </>}>
        <Field label={tr("Name")}><Input autoFocus value={mkdir ?? ""} onChange={(e) => setMkdir(e.target.value.replace(/\//g, ""))} onKeyDown={(e) => e.key === "Enter" && mkdir && mk.mutate(`${path}/${mkdir}`)} /></Field>
      </Modal>
      <Modal open={!!rename} onClose={() => setRename(null)} title={tr("Rename")} footer={<>
        <Button onClick={() => setRename(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!rename?.name} loading={mv.isPending} onClick={() => mv.mutate({ from: rename!.from, to: `${path}/${rename!.name}` })}>{tr("Rename")}</Button>
      </>}>
        {rename && <Field label={tr("New name")}><Input autoFocus value={rename.name} onChange={(e) => setRename({ ...rename, name: e.target.value.replace(/\//g, "") })} /></Field>}
      </Modal>
      <Modal open={newFile !== null} onClose={() => setNewFile(null)} title={tr("New file")} footer={<>
        <Button onClick={() => setNewFile(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!newFile} onClick={() => createFile(newFile!)}>{tr("Create")}</Button>
      </>}>
        <Field label={tr("Name")} hint={tr("For example notes.md, config.yaml or script.sh")}><Input autoFocus value={newFile ?? ""} onChange={(e) => setNewFile(e.target.value.replace(/\//g, ""))} onKeyDown={(e) => e.key === "Enter" && newFile && createFile(newFile)} /></Field>
      </Modal>
    </div>
    </div>
  );
}
