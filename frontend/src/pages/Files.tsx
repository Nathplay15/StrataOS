import { createPortal } from "react-dom";
import { Suspense, lazy, useContext, useEffect, useLayoutEffect, useRef, useState, type DragEvent, type MouseEvent as ReactMouseEvent, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArchiveRestore, ArrowLeft, ArrowRight, ArrowUp, BarChart3, Camera, Check, ChevronRight, ClipboardPaste, Cloud, Copy, Download, Eye, EyeOff, File, FileArchive, FileAudio,
  FileImage, FilePlus, FileSpreadsheet, FileText, FileVideo, Files as FilesIcon, Folder, FolderCog, FolderOpen, FolderPlus, FolderUp, HardDrive, History, Info, LayoutGrid, Link2, List,
  Lock, Monitor, MoreHorizontal, PackageOpen, PanelLeft, Pencil, Plus, RefreshCw, Scissors, Search, Settings, Share2, Star, Tag, Trash2, Upload, X,
} from "lucide-react";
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
import { Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, MenuItem, Modal, Notice, PageHeader, Popover, Progress, Select, SideNav, Spinner, Switch, useUI, type SideNavItem } from "../components/ui";
import { Workspace, tabFor, type OpenTab } from "../components/files/Workspace";
import { OpenWith } from "../components/files/common";
import { MenuButton, MenuSep } from "../components/files/MenuButton";
import { ROOT, back, canBack, canForward, forward, loadFavorites, loadPrefs, parentOf, placeOf, saveFavorites, savePrefs, startHistory, toggleFavorite, visit, type Favorite, type FilesPrefs } from "../components/files/places";
import { fileKind, officeType, type OfficeStatus } from "../lib/filetypes";
import { InWindow } from "../desktop/context";
import { useOpenPage } from "../components/AppLink";
import { tr, trn } from "../lib/i18n";
import { modeWords } from "../lib/shares";
import { useIntent } from "../lib/intent";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { ConnectShare } from "../components/ConnectShare";
import { LabelChips, LabelFilter, LabelsModal, LockBadge, LockModal, OpenBadge } from "../components/files/LockLabels";
import type { FileLabel, FileLock } from "../lib/filelock";
import { startUpload } from "../lib/uploads";

// Shared folders are managed from Files (Manage ▾, Create ▾): the list and
// the creation dialog of the Control Panel's Shared folders page.
const SharedFoldersDialog = lazy(() => import("../components/SharedFolders").then((m) => ({ default: m.SharedFoldersDialog })));
const ShareModal = lazy(() => import("../components/ShareModal").then((m) => ({ default: m.ShareModal })));

function icon(e: FileEntry, size = 18) {
  if (e.dir && e.encrypted) return <Lock size={size} className="shrink-0 text-ok" />;
  if (e.dir) return <Folder size={size} className="shrink-0 text-accent" fill="currentColor" fillOpacity={0.15} />;
  switch (fileKind(e.name)) {
    case "image": return <FileImage size={size} className="shrink-0 text-ok" />;
    case "video": return <FileVideo size={size} className="shrink-0 text-warn" />;
    case "audio": return <FileAudio size={size} className="shrink-0 text-warn" />;
    case "sheet": return <FileSpreadsheet size={size} className="shrink-0 text-ok" />;
    case "archive": return <FileArchive size={size} className="shrink-0 text-muted" />;
    case "pdf": case "docx": case "document": return <FileText size={size} className="shrink-0 text-accent" />;
    case "text": case "markdown": return <FileText size={size} className="shrink-0 text-muted" />;
  }
  return <File size={size} className="shrink-0 text-muted" />;
}

type Listing = { path: string; entries: FileEntry[]; writable: boolean; encrypted?: boolean; labels?: FileLabel[]; labelShare?: string; canLabel?: boolean; lock?: FileLock };
type CloudMountView = { mount: { name: string }; mounted: boolean };
type Menu = { x: number; y: number; e: FileEntry | null };

export default function Files() {
  const { confirm, toast } = useUI();
  const qc = useQueryClient();
  const openPage = useOpenPage();
  const [hist, setHist] = useState(() => startHistory(ROOT));
  const path = hist.stack[hist.at];
  const [prefs, setPrefsState] = useState<FilesPrefs>(loadPrefs);
  const setPrefs = (p: Partial<FilesPrefs>) => setPrefsState((cur) => { const next = { ...cur, ...p }; savePrefs(next); return next; });
  const hidden = prefs.hidden;
  const [sel, setSel] = useState<string[]>([]);
  const [mkdir, setMkdir] = useState<string | null>(null);
  const [rename, setRename] = useState<{ from: string; name: string } | null>(null);
  const [share, setShare] = useState<{ path: string; name: string; dir: boolean } | null>(null);
  const [props, setProps] = useState<FileEntry | null>(null);
  const [zip, setZip] = useState<{ name: string; paths: string[] } | null>(null);
  const [versions, setVersions] = useState<{ path: string; name: string } | null>(null);
  const [snapshots, setSnapshots] = useState<{ path: string; name: string } | null>(null);
  const [restoreAt, setRestoreAt] = useState<string | null>(null);
  const [menu, setMenu] = useState<Menu | null>(null);
  const [settings, setSettings] = useState(false);
  const [placesOpen, setPlacesOpen] = useState(false);
  const placesBtn = useRef<HTMLDivElement>(null);
  // Copy / cut, then paste in another folder (a background job on the NAS).
  const [clip, setClip] = useState<{ paths: string[]; move: boolean } | null>(null);
  // Search in the current folder and its subfolders.
  const [find, setFind] = useState("");
  const [needle, setNeedle] = useState("");
  useEffect(() => { const t = setTimeout(() => setNeedle(find.trim()), 300); return () => clearTimeout(t); }, [find]);
  // File locking and shared labels (components/files/LockLabels.tsx).
  const [lockFor, setLockFor] = useState<{ path: string; name: string } | null>(null);
  const [labelsFor, setLabelsFor] = useState<string[] | null>(null);
  const [labelFilter, setLabelFilter] = useState("");
  const [everywhere, setEverywhere] = useState(false);
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me"), staleTime: 60000 });
  const admin = me.data?.role === "admin";
  const user = me.data?.username ?? "";
  const [favs, setFavs] = useState<Favorite[]>([]);
  useEffect(() => { if (user) setFavs(loadFavorites(user)); }, [user]);
  const toggleFav = (f: Favorite) => { const next = toggleFavorite(favs, f); setFavs(next); saveFavorites(user, next); };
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
  const simple = simpleMode(ui);
  // Simple mode and plain users: the root is the shared folders one can
  // open. Administrators in advanced mode also get the volumes, their
  // starting place as before (the side menu switches between both).
  const sharesRoot = !admin || simple;
  const [rootPick, setRootPick] = useState<"shares" | "volumes" | null>(null);
  const viewShares = sharesRoot || rootPick === "shares";
  const cloud = useQuery({ queryKey: ["cloudmounts"], queryFn: () => api.get<{ mounts: CloudMountView[] }>("/api/system/cloudmounts"), enabled: admin && !simple, staleTime: 60000, retry: false });
  // The shared folder holding the current folder (its recycle bin, its
  // address for a computer, the start of the path shown).
  const here = (shares.data ?? []).filter((s) => path === s.path || path.startsWith(s.path + "/")).sort((a, b) => b.path.length - a.path.length)[0];
  const bin = here?.recycleBin && !path.slice(here.path.length).startsWith("/.recycle") ? here : undefined;
  const [recycle, setRecycle] = useState(false);
  const [shareDlg, setShareDlg] = useState<"list" | "new" | null>(null);
  const [connect, setConnect] = useState<string | null>(null);
  const atShares = viewShares && path === ROOT;
  const searching = needle.length >= 2;
  const listing = useQuery({
    queryKey: ["files", path, hidden],
    queryFn: () => api.get<Listing>(`/api/files${q({ path, hidden: hidden ? 1 : undefined })}`),
    enabled: !atShares,
  });
  const sharesList = (shares.data ?? []).filter((s) => !s.locked || admin);
  const data = atShares
    ? { path: ROOT, writable: false, encrypted: false, entries: sharesList.map((s): FileEntry => ({ name: s.name, path: s.path, dir: true, size: 0, mode: "", modTime: "", link: false })) }
    : listing.data;
  const results = useQuery({
    queryKey: ["files-search", path, needle],
    queryFn: () => api.get<{ entries: FileEntry[]; truncated: boolean }>(`/api/files/search${q({ path, q: needle })}`),
    enabled: searching,
  });
  const office = useQuery({ queryKey: ["office-status"], queryFn: () => api.get<OfficeStatus>("/api/office/status"), staleTime: 60000 });
  const labelList = atShares ? [] : listing.data?.labels ?? [];
  // A label filter applies to one shared folder: dropped when leaving it.
  const labelShare = atShares ? undefined : listing.data?.labelShare;
  const [filterShare, setFilterShare] = useState<string | undefined>(undefined);
  const activeFilter = !searching && labelFilter && filterShare === labelShare && labelList.some((l) => l.id === labelFilter) ? labelFilter : "";
  const found = useQuery({
    queryKey: ["files-labeled", path, activeFilter],
    queryFn: () => api.get<{ entries: FileEntry[]; truncated: boolean }>(`/api/files/labels/find${q({ path, label: activeFilter })}`),
    enabled: !!activeFilter && everywhere,
  });
  const isLoading = searching ? results.isLoading : atShares ? shares.isLoading : listing.isLoading;
  const error = searching ? results.error : atShares ? shares.error : listing.error;
  const writable = !!data?.writable && !searching;
  const go = (p: string) => { setHist((h) => visit(h, p)); setSel([]); setActive(null); setFind(""); setNeedle(""); };
  const move = (h: typeof hist) => { setHist(h); setSel([]); setFind(""); setNeedle(""); };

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
  const paste = useAction((p: { paths: string[]; to: string; move: boolean }) => api.post("/api/files/copy", p), { onDone: (_r) => setClip((c) => (c?.move ? null : c)) });
  const zipName = (paths: string[]) => `${(entries.find((e) => e.path === paths[0])?.name ?? "Archive").replace(/\.[^.]+$/, "")}.zip`;
  const pasteInto = (to: string) => clip && paste.mutate({ paths: clip.paths, to, move: clip.move });
  const canPaste = !!clip && writable;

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
    // Also listed in the Uploads tab of the Task Center.
    const task = startUpload(list.length === 1 ? list[0].rel : tr("{0} files", list.length));
    xhr.upload.onprogress = (e) => { if (e.lengthComputable) { setUpload({ pct: (e.loaded / e.total) * 100, name: list.length === 1 ? list[0].rel : tr("{0} files", list.length) }); task.progress((e.loaded / e.total) * 100); } };
    xhr.onload = () => {
      setUpload(null);
      if (xhr.status >= 300) { const err = JSON.parse(xhr.responseText || "{}").error ?? tr("Send failed"); task.fail(err); toast(err, "error"); }
      else { task.done(); toast(trn(list.length, "{0} file uploaded", "{0} files uploaded")); }
      qc.invalidateQueries({ queryKey: ["files"] });
    };
    xhr.onerror = () => { setUpload(null); task.fail(tr("Send failed")); toast(tr("Send failed"), "error"); };
    setUpload({ pct: 0, name: list[0].rel });
    xhr.send(fd);
  };

  // Dropped folders are walked recursively so their structure is kept.
  const onDrop = async (e: DragEvent) => {
    e.preventDefault();
    setDrag(false);
    if (!writable) return;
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

  // The path shown: from the shared folder (shared-folders view), else from the volumes.
  const fromShare = viewShares && !!here;
  const crumbBase = fromShare ? here.path.slice(0, here.path.length - here.name.length - 1) : ROOT;
  const crumbs = path === ROOT ? [] : fromShare ? [here.name, ...path.slice(here.path.length + 1).split("/").filter(Boolean)] : path.slice(ROOT.length + 1).split("/");
  const crumbPath = (i: number) => (fromShare ? [here.path, ...crumbs.slice(1, i + 1)].join("/") : `${crumbBase}/${crumbs.slice(0, i + 1).join("/")}`);
  const entries = searching
    ? results.data?.entries ?? []
    : activeFilter
      ? everywhere ? found.data?.entries ?? [] : (data?.entries ?? []).filter((e) => e.labels?.includes(activeFilter))
      : data?.entries ?? [];
  // Search results sit in subfolders: their path from here.
  const shownName = (e: FileEntry) => ((searching || (activeFilter && everywhere)) && e.path.startsWith(path + "/") ? e.path.slice(path.length + 1) : e.name);
  const lockedByOther = (e: FileEntry) => !!e.lock && !e.lock.mine;
  const allSel = entries.length > 0 && sel.length === entries.length;
  const download = (p: string) => { window.location.href = `/api/files/download${q({ path: p })}`; };
  const selected = entries.filter((e) => sel.includes(e.path));
  const one = selected.length === 1 ? selected[0] : undefined;
  const editable = writable && !data?.encrypted;
  const atRoot = path === ROOT;
  const canRemove = (list: FileEntry[]) => writable && !atRoot && list.length > 0 && !list.some(lockedByOther);
  const toggleSel = (p: string, on: boolean) => setSel((s) => (on ? [...s, p] : s.filter((x) => x !== p)));
  const contextMenu = (ev: ReactMouseEvent, e: FileEntry | null) => {
    ev.preventDefault();
    ev.stopPropagation();
    if (e && !sel.includes(e.path)) setSel([e.path]);
    setMenu({ x: ev.clientX, y: ev.clientY, e });
  };

  // The side menu: favourites, shared folders, then (administrators in advanced mode) volumes and cloud folders.
  const clouds = (cloud.data?.mounts ?? []).filter((m) => m.mounted).map((m) => ({ name: m.mount.name, path: `${ROOT}/${m.mount.name}` }));
  const label = (s: string) => <span className="min-w-0 truncate">{s}</span>;
  const navItems: SideNavItem[] = [
    ...favs.map((f) => ({ id: "fav:" + f.path, group: tr("Favorites"), icon: <Star size={16} className="shrink-0" />, label: label(f.name) })),
    { id: "shares", group: tr("Shared folders"), icon: <Share2 size={16} className="shrink-0" />, label: label(tr("All shared folders")) },
    ...sharesList.map((s) => ({ id: "share:" + s.path, group: tr("Shared folders"), icon: s.encrypted ? <Lock size={16} className="shrink-0" /> : <Folder size={16} className="shrink-0" />, label: label(s.name) })),
    ...(!sharesRoot ? [{ id: "volumes", group: tr("Storage"), icon: <HardDrive size={16} className="shrink-0" />, label: label(tr("Volumes")) }] : []),
    ...(!sharesRoot ? clouds.map((c) => ({ id: "cloud:" + c.path, group: tr("Cloud folders"), icon: <Cloud size={16} className="shrink-0" />, label: label(c.name) })) : []),
  ];
  const navPlaces = [
    ...favs.map((f) => ({ id: "fav:" + f.path, path: f.path })),
    ...sharesList.map((s) => ({ id: "share:" + s.path, path: s.path })),
    ...clouds.map((c) => ({ id: "cloud:" + c.path, path: c.path })),
  ];
  const navValue = atRoot ? (viewShares ? "shares" : "volumes") : placeOf(path, navPlaces) ?? (viewShares ? "shares" : "volumes");
  const pick = (id: string) => {
    setPlacesOpen(false);
    if (id === "shares") { setRootPick("shares"); return go(ROOT); }
    if (id === "volumes") { setRootPick("volumes"); return go(ROOT); }
    const p = id.slice(id.indexOf(":") + 1);
    if (id.startsWith("share:")) setRootPick("shares");
    if (id.startsWith("cloud:")) setRootPick("volumes");
    go(p);
  };
  const openRecycle = () => { setPlacesOpen(false); if (bin) setRecycle(true); else openPage("/files/recycle"); };
  const navFooter = (
    <>
      <button type="button" className="side-item flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-left text-[13px] text-muted transition hover:bg-panel-2 hover:text-fg" onClick={openRecycle}><Trash2 size={16} />{tr("Recycle bin")}</button>
      <button type="button" className="side-item flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-left text-[13px] text-muted transition hover:bg-panel-2 hover:text-fg" onClick={() => { setPlacesOpen(false); setSettings(true); }}><Settings size={16} />{tr("Settings")}</button>
    </>
  );
  const sideNav = (cls: string) => <SideNav label={tr("Places")} items={navItems} value={navValue} onChange={pick} footer={navFooter} className={cls} />;

  // What can be done with one item (right-click, and "More" in the toolbar).
  const itemMenu = (e: FileEntry, close: () => void) => {
    const run = (f: () => void) => () => { close(); f(); };
    const fav = favs.some((f) => f.path === e.path);
    const inShares = atShares && !searching;
    return (
      <>
        <MenuItem icon={e.dir ? <FolderOpen size={15} /> : <Eye size={15} />} onClick={run(() => open(e))}>{tr("Open")}</MenuItem>
        {!inShares && <MenuItem icon={<Download size={15} />} onClick={run(() => download(e.path))}>{tr("Download")}</MenuItem>}
        {!inShares && <MenuSep />}
        {!inShares && <MenuItem icon={<Copy size={15} />} onClick={run(() => { setClip({ paths: [e.path], move: false }); toast(tr("Copied: choose a folder, then Paste")); })}>{tr("Copy")}</MenuItem>}
        {!inShares && editable && !lockedByOther(e) && <MenuItem icon={<Scissors size={15} />} onClick={run(() => { setClip({ paths: [e.path], move: true }); toast(tr("Cut: choose a folder, then Paste")); })}>{tr("Cut")}</MenuItem>}
        {!inShares && e.dir && clip && <MenuItem icon={<ClipboardPaste size={15} />} onClick={run(() => pasteInto(e.path))}>{tr("Paste into this folder")}</MenuItem>}
        {!inShares && editable && !lockedByOther(e) && <MenuItem icon={<Pencil size={15} />} onClick={run(() => setRename({ from: e.path, name: e.name }))}>{tr("Rename")}</MenuItem>}
        {!inShares && <MenuItem icon={<Link2 size={15} />} onClick={run(() => setShare({ path: e.path, name: e.name, dir: e.dir }))}>{tr("Share a link")}</MenuItem>}
        {e.dir && <MenuItem icon={<Star size={15} />} onClick={run(() => toggleFav({ path: e.path, name: e.name }))}>{fav ? tr("Remove from favorites") : tr("Add to favorites")}</MenuItem>}
        <MenuSep />
        <MenuItem icon={<History size={15} />} onClick={run(() => { const v = { path: e.path, name: e.name }; if (e.dir) setSnapshots(v); else setVersions(v); })}>{tr("Previous versions")}</MenuItem>
        {admin && !inShares && <MenuItem icon={<ArchiveRestore size={15} />} onClick={run(() => setRestoreAt(e.path))}>{tr("Previous versions / Restore…")}</MenuItem>}
        {!e.dir && fileKind(e.name) === "archive" && editable && <MenuItem icon={<PackageOpen size={15} />} onClick={run(() => extract.mutate(e.path))}>{tr("Extract here")}</MenuItem>}
        {!inShares && editable && <MenuItem icon={<FileArchive size={15} />} onClick={run(() => setZip({ name: zipName([e.path]), paths: [e.path] }))}>{tr("Compress to ZIP")}</MenuItem>}
        {!inShares && !data?.encrypted && (e.lock || writable) && <MenuItem icon={<Lock size={15} />} onClick={run(() => setLockFor({ path: e.path, name: e.name }))}>{e.lock ? (e.lock.mine ? tr("Unlock…") : tr("Who has locked it?")) : tr("Lock…")}</MenuItem>}
        {labelShare && !data?.encrypted && <MenuItem icon={<Tag size={15} />} onClick={run(() => setLabelsFor(sel.includes(e.path) && sel.length > 1 ? sel : [e.path]))}>{tr("Labels…")}</MenuItem>}
        {!inShares && <MenuItem icon={<Info size={15} />} onClick={run(() => setProps(e))}>{tr("Properties")}</MenuItem>}
        {canRemove([e]) && <><MenuSep /><MenuItem danger icon={<Trash2 size={15} />} onClick={run(() => askDelete(sel.includes(e.path) && sel.length > 1 ? sel : [e.path]))}>{tr("Delete")}</MenuItem></>}
      </>
    );
  };
  // Right-click on the empty part of the list.
  const blankMenu = (close: () => void) => (
    <>
      <MenuItem icon={<FolderPlus size={15} />} disabled={!writable} onClick={() => { close(); setMkdir(""); }}>{tr("New folder")}</MenuItem>
      <MenuItem icon={<Upload size={15} />} disabled={!writable} onClick={() => { close(); fileInput.current?.click(); }}>{tr("Upload files")}</MenuItem>
      <MenuItem icon={<ClipboardPaste size={15} />} disabled={!canPaste} onClick={() => { close(); pasteInto(path); }}>{tr("Paste")}</MenuItem>
      {!atRoot && <MenuItem icon={<History size={15} />} onClick={() => { close(); setSnapshots({ path, name: crumbs[crumbs.length - 1] ?? "" }); }}>{tr("Previous versions")}</MenuItem>}
      <MenuSep />
      <MenuItem icon={<RefreshCw size={15} />} onClick={() => { close(); qc.invalidateQueries({ queryKey: ["files"] }); }}>{tr("Refresh")}</MenuItem>
    </>
  );

  const editing = active !== null;
  const row = "flex flex-wrap items-center gap-1.5";
  return (
    <div className={cx(editing && "flex flex-col", inWindow ? "h-full" : editing && "h-[calc(100vh-7rem)]")}>
    {tabs.length > 0 && (
      <div className={cx("flex min-h-0 flex-col", editing && "flex-1 max-md:fixed max-md:inset-0 max-md:z-[60] max-md:bg-bg max-md:p-1", !editing && "mb-3")}>
        <Workspace tabs={tabs} active={active} dirty={dirty} office={office.data}
          setDirty={(id, v) => setDirtyMap((d) => ({ ...d, [id]: v }))}
          onActivate={setActive} onClose={closeTab} onOpen={openTab}
          onReplace={(id, t) => setTabs((l) => l.map((x) => (x.id === id ? { ...t, id } : x)))} />
      </div>
    )}
    {!inWindow && !editing && <PageHeader title={tr("Files")} subtitle={viewShares ? tr("Your shared folders and their files") : tr("Browse and manage the files on your volumes")} icon={<FolderOpen size={20} />} />}
    <div data-files-app className={cx("flex", editing && "hidden", inWindow ? "-m-5 h-[calc(100%+2.5rem)]" : "gap-4")}>
      {sideNav(cx("hidden shrink-0 md:flex", inWindow ? "w-52 overflow-y-auto border-r border-line bg-panel p-2" : "card sticky top-4 max-h-[calc(100vh-8rem)] w-52 self-start overflow-y-auto p-2"))}
      <div className={cx("flex min-w-0 flex-1 flex-col", inWindow && "overflow-y-auto px-4 py-3")} onDragOver={(e) => { e.preventDefault(); if (writable) setDrag(true); }} onDragLeave={() => setDrag(false)} onDrop={onDrop}>

        {/* Row 1: moving around, where we are, search. */}
        <div className="mb-2 flex flex-wrap items-center gap-1.5">
          <div ref={placesBtn} className="md:hidden">
            <IconButton title={tr("Places")} onClick={() => setPlacesOpen((v) => !v)}><PanelLeft size={17} /></IconButton>
            {placesOpen && <Popover anchor={placesBtn} onClose={() => setPlacesOpen(false)} align="left" role="dialog" label={tr("Places")} className="w-64 p-2">{sideNav("max-h-[70vh]")}</Popover>}
          </div>
          <IconButton title={tr("Back")} disabled={!canBack(hist)} onClick={() => move(back(hist))}><ArrowLeft size={17} /></IconButton>
          <IconButton title={tr("Forward")} disabled={!canForward(hist)} onClick={() => move(forward(hist))}><ArrowRight size={17} /></IconButton>
          <IconButton title={tr("Parent folder")} disabled={atRoot} onClick={() => go(viewShares && here && path === here.path ? ROOT : parentOf(path))}><ArrowUp size={17} /></IconButton>
          <IconButton title={tr("Refresh")} onClick={() => { qc.invalidateQueries({ queryKey: ["files"] }); qc.invalidateQueries({ queryKey: ["shares"] }); qc.invalidateQueries({ queryKey: ["files-search"] }); }}><RefreshCw size={16} /></IconButton>
          <nav aria-label={tr("Path")} className="flex min-w-0 flex-1 basis-56 items-center gap-0.5 overflow-x-auto rounded-[var(--radius-input)] bg-[var(--input-bg)] px-1 py-0.5 text-[13px] whitespace-nowrap">
            <button onClick={() => go(ROOT)} className="flex shrink-0 items-center gap-1.5 rounded-md px-2 py-1 hover:bg-field-hover">{viewShares ? <Share2 size={15} /> : <HardDrive size={15} />} {" "}{viewShares ? tr("Shared folders") : tr("Storage")}</button>
            {crumbs.map((c, i) => (
              <span key={i} className="flex shrink-0 items-center gap-0.5">
                <ChevronRight size={14} className="text-muted" />
                <button onClick={() => go(crumbPath(i))} className="rounded-md px-2 py-1 hover:bg-field-hover">{c}</button>
              </span>
            ))}
          </nav>
          <div className="relative w-full sm:w-56">
            <Search size={14} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
            <Input type="search" aria-label={tr("Search in this folder")} placeholder={tr("Search in this folder")} className="pl-8" value={find} onChange={(e) => { setFind(e.target.value); setSel([]); }} />
          </div>
        </div>

        {/* Row 2: actions. Labels stay visible on wide screens only. */}
        <div className="mb-3 flex flex-wrap items-center gap-1.5">
          <div className={row}>
            <MenuButton label={tr("Create")} icon={<Plus size={15} />} disabled={!writable && !admin}>
              {(close) => <>
                <MenuItem icon={<FolderPlus size={15} />} disabled={!writable} onClick={() => { close(); setMkdir(""); }}>{tr("New folder")}</MenuItem>
                <MenuItem icon={<FilePlus size={15} />} disabled={!writable || atRoot} onClick={() => { close(); setNewFile(""); }}>{tr("New file")}</MenuItem>
                {admin && <><MenuSep /><MenuItem icon={<Share2 size={15} />} onClick={() => { close(); setShareDlg("new"); }}>{tr("Shared folder")}</MenuItem></>}
                {admin && !simple && <MenuItem icon={<Cloud size={15} />} onClick={() => { close(); openPage("/cloudmounts"); }}>{tr("Cloud folders")}</MenuItem>}
              </>}
            </MenuButton>
            <MenuButton label={tr("Upload")} variant="primary" icon={<Upload size={15} />} disabled={!writable}>
              {(close) => <>
                <MenuItem icon={<Upload size={15} />} onClick={() => { close(); fileInput.current?.click(); }}>{tr("Upload files")}</MenuItem>
                <MenuItem icon={<FolderUp size={15} />} onClick={() => { close(); folderInput.current?.click(); }}>{tr("Upload a folder")}</MenuItem>
              </>}
            </MenuButton>
            <input ref={fileInput} type="file" multiple hidden onChange={(e) => { if (e.target.files) doUpload(e.target.files); e.target.value = ""; }} />
            <input ref={folderInput} type="file" multiple hidden {...{ webkitdirectory: "" }} onChange={(e) => { if (e.target.files) doUpload(e.target.files); e.target.value = ""; }} />
          </div>
          <div className="mx-1 hidden h-5 w-px bg-line sm:block" />
          <div className={row}>
            <ToolButton label={tr("Copy")} icon={<Copy size={15} />} disabled={!selected.length || atShares} onClick={() => { setClip({ paths: sel, move: false }); toast(tr("Copied: choose a folder, then Paste")); }} />
            <ToolButton label={tr("Cut")} icon={<Scissors size={15} />} disabled={!canRemove(selected) || !!data?.encrypted} onClick={() => { setClip({ paths: sel, move: true }); toast(tr("Cut: choose a folder, then Paste")); }} />
            <ToolButton label={tr("Paste")} icon={<ClipboardPaste size={15} />} disabled={!canPaste} loading={paste.isPending} onClick={() => pasteInto(path)} />
            <ToolButton label={tr("Rename")} icon={<Pencil size={15} />} disabled={!one || !editable || atRoot || lockedByOther(one)} onClick={() => one && setRename({ from: one.path, name: one.name })} />
            <ToolButton label={tr("Delete")} icon={<Trash2 size={15} />} disabled={!canRemove(selected)} onClick={() => askDelete(sel)} />
            <MenuButton label={tr("More")} icon={<MoreHorizontal size={15} />} compact disabled={!selected.length}>
              {(close) => one ? itemMenu(one, close) : <>
                {labelShare && !data?.encrypted && <MenuItem icon={<Tag size={15} />} onClick={() => { close(); setLabelsFor(sel); }}>{tr("Labels…")}</MenuItem>}
                {editable && <MenuItem icon={<FileArchive size={15} />} onClick={() => { close(); setZip({ name: zipName(sel), paths: sel }); }}>{tr("Compress to ZIP")}</MenuItem>}
                <MenuItem icon={<X size={15} />} onClick={() => { close(); setSel([]); }}>{tr("Clear")}</MenuItem>
              </>}
            </MenuButton>
          </div>
          <div className="flex-1" />
          <div className={row}>
            {labelList.length > 0 && !searching && <LabelFilter labels={labelList} value={activeFilter} onChange={(id) => { setLabelFilter(id); setFilterShare(labelShare); setSel([]); }} />}
            <MenuButton label={tr("Manage")} icon={<FolderCog size={15} />} align="right">
              {(close) => <>
                {admin && <MenuItem icon={<Share2 size={15} />} onClick={() => { close(); setShareDlg("list"); }}>{tr("Shared folders")}</MenuItem>}
                <MenuItem icon={<Link2 size={15} />} onClick={() => { close(); openPage("/links"); }}>{tr("Shared links")}</MenuItem>
                <MenuItem icon={<Trash2 size={15} />} onClick={() => { close(); openPage("/files/recycle"); }}>{tr("Recycle bin")}</MenuItem>
                <MenuItem icon={<Camera size={15} />} onClick={() => { close(); openPage("/files/snapshots"); }}>{tr("Snapshots")}</MenuItem>
                {admin && <><MenuSep />
                  <MenuItem icon={<BarChart3 size={15} />} onClick={() => { close(); openPage("/storage/analyzer"); }}>{tr("Space analyzer")}</MenuItem>
                  <MenuItem icon={<FilesIcon size={15} />} onClick={() => { close(); openPage("/storage/duplicates"); }}>{tr("Duplicates")}</MenuItem>
                </>}
                {here?.smb && <><MenuSep /><MenuItem icon={<Monitor size={15} />} onClick={() => { close(); setConnect(here.name); }}>{tr("Open on my computer")}</MenuItem></>}
              </>}
            </MenuButton>
            <MenuButton label={tr("Display")} icon={prefs.view === "grid" ? <LayoutGrid size={15} /> : <List size={15} />} align="right" compact>
              {(close) => <>
                <MenuItem icon={<List size={15} />} aria-checked={prefs.view === "list"} role="menuitemradio" onClick={() => { close(); setPrefs({ view: "list" }); }}>
                  <span className="flex items-center justify-between gap-3">{tr("List")}{prefs.view === "list" && <Check size={14} className="text-accent" />}</span>
                </MenuItem>
                <MenuItem icon={<LayoutGrid size={15} />} aria-checked={prefs.view === "grid"} role="menuitemradio" onClick={() => { close(); setPrefs({ view: "grid" }); }}>
                  <span className="flex items-center justify-between gap-3">{tr("Icons")}{prefs.view === "grid" && <Check size={14} className="text-accent" />}</span>
                </MenuItem>
                <MenuSep />
                <MenuItem icon={hidden ? <EyeOff size={15} /> : <Eye size={15} />} onClick={() => { close(); setPrefs({ hidden: !hidden }); }}>{hidden ? tr("Hide hidden") : tr("Hidden files")}</MenuItem>
              </>}
            </MenuButton>
          </div>
        </div>

        {!!myQuotas.data?.length && (
          <div className="mb-3 flex flex-wrap gap-3">
            {myQuotas.data.map((q) => (
              <div key={q.kind + q.target} className="card min-w-[220px] flex-1 px-4 py-2.5 text-[12.5px]">
                <div className="mb-1.5 flex justify-between"><span>{tr("My space on")}{" "}{q.name}</span><span className="text-muted">{bytes(q.used)} / {bytes(q.limit)}</span></div>
                <Progress value={pct(q.used, q.limit)} />
              </div>
            ))}
          </div>
        )}
        {activeFilter && (
          <div className="mb-3 flex flex-wrap items-center gap-3 text-[13px]">
            <Checkbox checked={everywhere} onChange={setEverywhere} label={tr("Also in the subfolders")} />
            {everywhere && found.data?.truncated && <span className="text-muted">{tr("Only the first 500 are shown.")}</span>}
          </div>
        )}
        {searching && results.data?.truncated && <div className="mb-3 text-[13px] text-muted">{tr("Only the first results are shown: type more of the name.")}</div>}
        {data?.encrypted && (
          <div className="mb-3"><Notice>{tr("End-to-end encrypted folder: names and contents are encrypted by the StrataOS Sync desktop app and can only be read there, with the folder's passphrase. It is read-only here and has no previews.")}</Notice></div>
        )}
        {upload && (
          <div className="card mb-3 p-4">
            <div className="mb-2 flex justify-between text-[13px]"><span>{tr("Uploading")}{" "}{upload.name}</span><span>{upload.pct.toFixed(0)} %</span></div>
            <Progress value={upload.pct} />
          </div>
        )}
        {clip && (
          <div className="mb-3 flex flex-wrap items-center gap-2 rounded-[var(--radius-ctl)] bg-accent-soft px-3 py-2 text-[13px]">
            {clip.move ? <Scissors size={14} className="text-accent" /> : <Copy size={14} className="text-accent" />}
            <span className="min-w-0 flex-1">{clip.move ? trn(clip.paths.length, "{0} item to move: open the destination folder, then Paste.", "{0} items to move: open the destination folder, then Paste.") : trn(clip.paths.length, "{0} item to copy: open the destination folder, then Paste.", "{0} items to copy: open the destination folder, then Paste.")}</span>
            <Button size="sm" variant="primary" icon={<ClipboardPaste size={14} />} disabled={!canPaste} loading={paste.isPending} onClick={() => pasteInto(path)}>{tr("Paste here")}</Button>
            <IconButton title={tr("Cancel")} onClick={() => setClip(null)}><X size={15} /></IconButton>
          </div>
        )}

        {recycle && bin && <RecycleBinModal share={bin.path} onClose={() => setRecycle(false)} />}
        {shareDlg && (
          <Suspense fallback={null}>
            {shareDlg === "list" ? <SharedFoldersDialog onClose={() => { setShareDlg(null); qc.invalidateQueries({ queryKey: ["shares"] }); }} />
              : <ShareModal initial={null} onClose={() => setShareDlg(null)} onSaved={() => { setShareDlg(null); qc.invalidateQueries({ queryKey: ["shares"] }); }} />}
          </Suspense>
        )}
        {connect && <ConnectShare name={connect} onClose={() => setConnect(null)} />}
        <ErrorBox error={error} />
        <div className={cx("card min-h-[12rem] flex-1 overflow-hidden", drag && "ring-2 ring-accent")} onContextMenu={(ev) => { if (!atShares && !searching) contextMenu(ev, null); }}>
          {isLoading ? <Spinner /> : entries.length === 0 ? (
            searching ? <Empty icon={<Search />} title={tr("Nothing found")} /> :
            activeFilter ? <Empty icon={<Tag />} title={tr("Nothing with this label here")} text={everywhere ? undefined : tr("Tick « Also in the subfolders » to look further.")} /> :
            <Empty icon={<Folder />} title={atShares ? tr("No shared folder for you yet") : atRoot ? tr("No volumes") : tr("Empty folder")}
              text={writable ? tr("Drag and drop files here to upload them.") : atShares && admin ? tr("Create a shared folder to keep and share your files.") : undefined}
              action={atShares && admin ? <Button icon={<Share2 size={15} />} onClick={() => setShareDlg("list")}>{tr("Shared folders")}</Button> : undefined} />
          ) : prefs.view === "grid" ? (
            <div className="grid grid-cols-[repeat(auto-fill,minmax(7.5rem,1fr))] gap-2 p-3">
              {entries.map((e) => {
                const on = sel.includes(e.path);
                const thumb = !e.dir && !data?.encrypted && fileKind(e.name) === "image" && e.size > 0;
                return (
                  <div key={e.path} data-file={e.name} onContextMenu={(ev) => contextMenu(ev, e)} onDoubleClick={() => open(e)}
                    className={cx("group relative flex flex-col items-center gap-1.5 rounded-[var(--radius-ctl)] p-2 text-center", on ? "bg-accent-soft" : "hover:bg-panel-2")}>
                    <div className={cx("absolute left-1.5 top-1.5", on ? "" : "opacity-0 group-hover:opacity-100 max-md:opacity-100")}><Checkbox checked={on} onChange={(v) => toggleSel(e.path, v)} /></div>
                    <button className="flex w-full flex-col items-center gap-1.5" onClick={() => open(e)} title={shownName(e)}>
                      <span className="flex h-16 w-full items-center justify-center overflow-hidden rounded-md">
                        {thumb ? <img src={`/api/files/image${q({ path: e.path, size: 256, v: e.modTime })}`} alt="" loading="lazy" className="max-h-16 max-w-full rounded object-contain" /> : icon(e, 40)}
                      </span>
                      <span className={cx("line-clamp-2 w-full break-all text-[12.5px]", data?.encrypted && "mono text-muted")}>{shownName(e)}</span>
                    </button>
                    {(e.lock || e.labels?.length) && <div className="flex flex-wrap justify-center gap-1">{e.lock && <LockBadge lock={e.lock} onClick={() => setLockFor({ path: e.path, name: e.name })} />}<LabelChips ids={e.labels} labels={labelList} /></div>}
                  </div>
                );
              })}
            </div>
          ) : (
            <div className="overflow-x-auto">
              <table className="table">
                <thead>
                  <tr>
                    <th className="w-10"><Checkbox checked={allSel} onChange={(v) => setSel(v ? entries.map((e) => e.path) : [])} /></th>
                    <th>{tr("Name")}</th><th>{tr("Size")}</th><th className="hidden sm:table-cell">{tr("Modified")}</th><th className="hidden 2xl:table-cell">{tr("Permissions")}</th><th />
                  </tr>
                </thead>
                <tbody>
                  {entries.map((e) => (
                    <tr key={e.path} data-file={e.name} className={cx(sel.includes(e.path) && "bg-accent-soft/60")} onDoubleClick={() => open(e)} onContextMenu={(ev) => contextMenu(ev, e)}>
                      <td><Checkbox checked={sel.includes(e.path)} onChange={(v) => toggleSel(e.path, v)} /></td>
                      <td>
                        <button className="flex items-center gap-2.5 text-left" onClick={() => open(e)}>
                          {icon(e)}<span className={cx("hover:text-accent", data?.encrypted && "mono text-[12px] text-muted")}>{shownName(e)}</span>
                          {atShares && sharesList.find((x) => x.path === e.path)?.description && <span className="text-muted text-[12px]">{sharesList.find((x) => x.path === e.path)!.description}</span>}
                          {favs.some((f) => f.path === e.path) && <Star size={13} className="shrink-0 text-warn" fill="currentColor" aria-label={tr("Favorites")} />}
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
                      <td className="text-muted whitespace-nowrap">{e.dir ? "—" : bytes(e.size)}</td>
                      <td className="hidden whitespace-nowrap text-muted text-[12.5px] sm:table-cell">{e.modTime ? dateTime(e.modTime) : ""}</td>
                      <td className="hidden text-muted 2xl:table-cell" title={e.mode}>{modeWords(e.mode)}</td>
                      <td className="text-right whitespace-nowrap">
                        {!e.dir && !data?.encrypted && <OpenWith entry={e} office={office.data} onOpen={openTab} />}
                        {!atShares && <Button size="sm" variant="ghost" icon={<Download size={14} />} onClick={() => download(e.path)} title={tr("Download")} />}
                        {!e.dir && !data?.encrypted && <CastButton path={e.path} name={e.name} />}
                        <Button size="sm" variant="ghost" icon={<MoreHorizontal size={14} />} title={tr("More")} aria-label={tr("More")} onClick={(ev) => { const r = (ev.currentTarget as HTMLElement).getBoundingClientRect(); if (!sel.includes(e.path)) setSel([e.path]); setMenu({ x: r.right - 224, y: r.bottom + 4, e }); }} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
        <div className="mt-2 flex items-center gap-3 px-1 text-[12px] text-muted" aria-live="polite">
          <span>{sel.length ? trn(sel.length, "{0} item selected", "{0} items selected") : trn(entries.length, "{0} item", "{0} items")}</span>
          {sel.length > 0 && <button className="hover:text-fg" onClick={() => setSel([])}>{tr("Clear")}</button>}
        </div>
      </div>
    </div>

      {versions && <VersionsModal path={versions.path} name={versions.name} onClose={() => setVersions(null)} />}
      {snapshots && <SnapshotsBrowser path={snapshots.path} name={snapshots.name} admin={admin} onClose={() => setSnapshots(null)} />}
      {restoreAt && <RestoreWizard initialPath={restoreAt} onClose={() => setRestoreAt(null)} />}
      {menu && <ContextMenu x={menu.x} y={menu.y} onClose={() => setMenu(null)}>{menu.e ? itemMenu(menu.e, () => setMenu(null)) : blankMenu(() => setMenu(null))}</ContextMenu>}
      {lockFor && <LockModal path={lockFor.path} name={lockFor.name} admin={admin} onClose={() => setLockFor(null)} />}
      {labelsFor && labelShare && <LabelsModal folder={path} labels={labelList} canEdit={!!listing.data?.canLabel}
        items={labelsFor.map((p) => entries.find((e) => e.path === p) ?? { path: p })} onClose={() => setLabelsFor(null)} />}
      {share && <ShareLinkModal path={share.path} name={share.name} dir={share.dir} onClose={() => setShare(null)} />}
      {props && <PropertiesModal path={props.path} writable={!!data?.writable && !data?.encrypted} onClose={() => setProps(null)} />}
      {settings && <FilesSettings prefs={prefs} onChange={setPrefs} favorites={favs} onClearFavorites={() => { setFavs([]); saveFavorites(user, []); }} onClose={() => setSettings(false)} />}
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
        <Button variant="primary" disabled={!rename?.name} loading={mv.isPending} onClick={() => mv.mutate({ from: rename!.from, to: `${rename!.from.slice(0, rename!.from.lastIndexOf("/"))}/${rename!.name}` })}>{tr("Rename")}</Button>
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
  );
}

/** A right-click menu at the pointer, kept inside the screen once its size is known. */
function ContextMenu({ x, y, onClose, children }: { x: number; y: number; onClose: () => void; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null);
  useLayoutEffect(() => {
    const r = box.current?.getBoundingClientRect();
    if (!r) return;
    setPos({ left: Math.max(8, Math.min(x, window.innerWidth - r.width - 8)), top: Math.max(8, Math.min(y, window.innerHeight - r.height - 8)) });
  }, [x, y]);
  useEffect(() => {
    const key = (e: KeyboardEvent) => { if (e.key === "Escape") onClose(); };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [onClose]);
  return createPortal(
    <div className="fixed inset-0 z-[1000]" onClick={onClose} onContextMenu={(ev) => { ev.preventDefault(); onClose(); }}>
      <div ref={box} role="menu" className="card card-raised absolute max-h-[calc(100vh-1rem)] min-w-56 overflow-y-auto p-1" style={pos ?? { left: x, top: y, visibility: "hidden" }} onClick={(ev) => ev.stopPropagation()}>
        {children}
      </div>
    </div>, document.body,
  );
}

/** A small toolbar button: the icon, its name as a tooltip. */
function ToolButton({ label, icon, disabled, loading, onClick }: { label: string; icon: ReactNode; disabled?: boolean; loading?: boolean; onClick: () => void }) {
  return (
    <Button size="sm" icon={icon} disabled={disabled} loading={loading} onClick={onClick} title={label} aria-label={label}>
          </Button>
  );
}

/** Files › Settings: how the list looks, hidden files, favourites. Kept in this browser. */
function FilesSettings({ prefs, onChange, favorites, onClearFavorites, onClose }: { prefs: FilesPrefs; onChange: (p: Partial<FilesPrefs>) => void; favorites: Favorite[]; onClearFavorites: () => void; onClose: () => void }) {
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={17} />{tr("Files settings")}</span>} footer={<Button variant="primary" onClick={onClose}>{tr("Done")}</Button>}>
      <div className="space-y-4">
        <Field label={tr("Display")}>
          <Select value={prefs.view} onChange={(e) => onChange({ view: e.target.value === "grid" ? "grid" : "list" })}>
            <option value="list">{tr("List")}</option>
            <option value="grid">{tr("Icons")}</option>
          </Select>
        </Field>
        <Switch checked={prefs.hidden} onChange={(v) => onChange({ hidden: v })} label={tr("Show hidden files")} hint={tr("Files whose name starts with a dot, usually settings of apps.")} />
        <div className="flex items-center justify-between gap-3 text-[13px]">
          <span>{trn(favorites.length, "{0} favorite folder", "{0} favorite folders")}</span>
          <Button size="sm" disabled={!favorites.length} onClick={onClearFavorites}>{tr("Clear")}</Button>
        </div>
        <p className="text-[12px] text-muted">{tr("These choices are kept in this browser.")}</p>
      </div>
    </Modal>
  );
}
