import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Check, MessageCircle, Sparkles, ChevronLeft, ChevronRight, Copy, Download, FolderPlus, Images, Link2, Pencil, Play, Plug, Plus, RefreshCcw, Search, Settings2, Trash2, Upload, Users, X } from "lucide-react";
import { createPortal } from "react-dom";
import { api, q } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me, Share } from "../lib/types";
import { bytes, dateTime } from "../lib/format";
import { Button, Card, Checkbox, Empty, ErrorBox, Field, Input, Modal, Notice, PageHeader, Select, Spinner, useUI } from "../components/ui";
import { ShareLinkModal } from "../components/ShareLinkModal";
import { PwaPhotoUpload } from "../components/PwaPhotoUpload";
import { CastButton } from "../components/Cast";
import { locale, tr, trn } from "../lib/i18n";
import { tagLabel, tagOf } from "../lib/photoTags";
import { Memories, PeopleView, PersonTools, PlacesView, Recaps, SmartProgress, SmartSettings, ThingsView, placeLabel, useSmart, type Filter, type Memory, type Person, type Recap } from "./photos/Smart";
import { TakeoutModal } from "./system/CloudImport";
import { AlbumSlideshow, FamilyFeed, FamilySwitch, ShareAlbumModal, SlideshowButton, SocialPanel, ViewerSocial, roleOf, useFamily, useFeed, type Album } from "./photos/Family";

type Item = { path: string; date: number; mtime: number; size: number; video?: boolean };
type ImportFolder = { path: string; name: string };
type Page = { installed: boolean; total: number; items: Item[]; running: boolean; updated: string; folders?: string[]; preparing?: boolean; importTo?: ImportFolder[] };

const PAGE = 300;
const viewable = (p: string) => /\.(jpe?g|png|gif|webp)$/i.test(p);
const playable = (p: string) => /\.(mp4|webm|m4v)$/i.test(p);
const thumb = (p: string, size = "s") => `/api/photos/thumb${q({ path: p, size })}`;
const original = (p: string, inline = true) => `/api/files/download${q({ path: p, inline: inline ? 1 : undefined })}`;

function Viewer({ items, index, onIndex, onClose, album }: { items: Item[]; index: number; onIndex: (i: number) => void; onClose: () => void; album?: string }) {
  const it = items[index];
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
      if (e.key === "ArrowRight" && index < items.length - 1) onIndex(index + 1);
      if (e.key === "ArrowLeft" && index > 0) onIndex(index - 1);
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, [index, items.length, onClose, onIndex]);
  if (!it) return null;
  const name = it.path.split("/").pop();
  return createPortal(
    <div className="fixed inset-0 z-[9600] flex flex-col bg-black/95 text-white">
      <div className="flex items-center gap-3 px-4 py-3 text-[13px]">
        <div className="min-w-0 flex-1"><div className="truncate font-medium">{name}</div><div className="text-white/60">{dateTime(it.date * 1000)} · {bytes(it.size)}</div></div>
        {album && <ViewerSocial album={album} photo={it.path} />}
        <CastButton path={it.path} name={name ?? ""} dark />
        <a href={original(it.path, false)} className="rounded-lg p-2 hover:bg-white/10" title={tr("Download")}><Download size={18} /></a>
        <button className="rounded-lg p-2 hover:bg-white/10" onClick={onClose} title={tr("Close")}><X size={20} /></button>
      </div>
      <div className="relative flex min-h-0 flex-1 items-center justify-center px-14 pb-6">
        {it.video ? (
          playable(it.path) ? <video key={it.path} src={original(it.path)} controls autoPlay className="max-h-full max-w-full" /> : <div className="text-center"><img src={thumb(it.path, "l")} alt="" className="max-h-[70vh]" /><div className="mt-3 text-white/70 text-[13px]">{tr("Video format not playable in the browser: download it.")}</div></div>
        ) : (
          <img key={it.path} src={viewable(it.path) ? original(it.path) : thumb(it.path, "l")} alt="" className="max-h-full max-w-full object-contain" />
        )}
        {index > 0 && <button className="absolute left-2 rounded-full bg-white/10 p-2 hover:bg-white/20" onClick={() => onIndex(index - 1)}><ChevronLeft size={26} /></button>}
        {index < items.length - 1 && <button className="absolute right-2 rounded-full bg-white/10 p-2 hover:bg-white/20" onClick={() => onIndex(index + 1)}><ChevronRight size={26} /></button>}
      </div>
    </div>,
    document.body,
  );
}

function FoldersModal({ current, onClose }: { current: string[]; onClose: () => void }) {
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares") });
  const [sel, setSel] = useState<string[]>(current);
  const save = useAction(() => api.put("/api/photos/settings", { folders: sel }), { onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Photo folders")} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save and index")}</Button></>}>
      <div className="space-y-3">
        <p className="text-muted text-[13px]">{tr("Photos and videos in these shared folders appear in Photos. Each user only sees those from shares they can access.")}</p>
        {shares.data?.map((s) => <Checkbox key={s.name} checked={sel.includes(s.path)} onChange={(v) => setSel(v ? [...sel, s.path] : sel.filter((x) => x !== s.path))} label={<span title={s.path}>{s.name}</span>} />)}
        {/* Folders chosen earlier that are not a whole shared folder: kept, shown by their path. */}
        {shares.data && current.filter((f) => !shares.data.some((s) => s.path === f)).map((f) => <Checkbox key={f} checked={sel.includes(f)} onChange={(v) => setSel(v ? [...sel, f] : sel.filter((x) => x !== f))} label={<span className="mono text-[12px]">{f}</span>} />)}
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

// "Import photos": pick photos and videos on this computer or phone, send
// them into a photo folder. A file already there is skipped, another file
// with the same name is renamed (never overwritten); the photos appear in
// the timeline a little later (the server indexes after the upload).
function ImportPhotos({ folders, onClose, onTakeout }: { folders: ImportFolder[]; onClose: () => void; onTakeout?: (dest: string) => void }) {
  const qc = useQueryClient();
  const [target, setTarget] = useState(folders[0]?.path ?? "");
  const [pct, setPct] = useState<number | null>(null);
  const [done, setDone] = useState<{ sent: number; skipped: number } | null>(null);
  const [err, setErr] = useState<unknown>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const send = (files: File[]) => {
    const todo = files.filter((f) => /\.(jpe?g|png|gif|webp|heic|heif|tiff?|avif|mp4|mov|m4v|mkv|webm|3gp|avi)$/i.test(f.name));
    if (!todo.length) { setErr(new Error(tr("None of these files is a photo or a video."))); return; }
    setErr(null);
    setPct(0);
    const fd = new FormData();
    for (const f of todo) fd.append("file", f, f.name);
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `/api/files/upload${q({ path: target, keep: 1 })}`);
    xhr.setRequestHeader("X-Strata", "1");
    xhr.upload.onprogress = (e) => e.lengthComputable && setPct(Math.round((e.loaded / e.total) * 100));
    xhr.onload = () => {
      setPct(null);
      if (xhr.status >= 300) { setErr(new Error(JSON.parse(xhr.responseText || "{}").error ?? tr("The upload failed."))); return; }
      const r = JSON.parse(xhr.responseText || "{}") as { uploaded?: number; skipped?: number };
      setDone({ sent: r.uploaded ?? 0, skipped: r.skipped ?? 0 });
      qc.invalidateQueries({ queryKey: ["files"] });
      setTimeout(() => qc.invalidateQueries({ queryKey: ["photos"] }), 30000);
    };
    xhr.onerror = () => { setPct(null); setErr(new Error(tr("The connection to the NAS was lost during the upload."))); };
    xhr.send(fd);
  };
  return (
    <Modal open onClose={onClose} title={tr("Import photos")} footer={<Button onClick={onClose}>{done ? tr("Close") : tr("Cancel")}</Button>}>
      <div className="space-y-4">
        <input ref={fileRef} type="file" accept="image/*,video/*" multiple className="hidden" onChange={(e) => { const f = Array.from(e.target.files ?? []); e.target.value = ""; send(f); }} />
        {folders.length > 1 && (
          <Field label={tr("Into the folder")}>
            <Select value={target} onChange={(e) => setTarget(e.target.value)} disabled={pct !== null}>
              {folders.map((f) => <option key={f.path} value={f.path}>{f.name}</option>)}
            </Select>
          </Field>
        )}
        {folders.length === 1 && <p className="text-[13px]">{tr("The photos go into the folder {0}.", folders[0].name)}</p>}
        <p className="text-[12.5px] text-muted">{tr("Photos already on the NAS are skipped; nothing is overwritten.")}</p>
        {pct !== null ? <div className="text-[13px]">{tr("Sending… {0}%", pct)}</div> : (
          <Button variant="primary" icon={<Upload size={15} />} onClick={() => fileRef.current?.click()}>{done ? tr("Import more photos") : tr("Choose photos…")}</Button>
        )}
        {onTakeout && pct === null && (
          <div className="rounded-xl border border-line p-3 text-[12.5px]">
            <div className="font-medium">{tr("Coming from Google Photos?")}</div>
            <p className="text-muted">{tr("Bring your whole library with its dates from a Google Takeout archive.")}</p>
            <Button className="mt-2" size="sm" onClick={() => onTakeout(target)}>{tr("Import from Google Photos")}</Button>
          </div>
        )}
        {done && <Notice tone="info">{trn(done.sent, "{0} new photo or video sent", "{0} new photos and videos sent")}{done.skipped ? ` · ${trn(done.skipped, "{0} was already there", "{0} were already there")}` : ""}. {tr("They appear in the timeline in a minute or so.")}</Notice>}
        <ErrorBox error={err} />
      </div>
    </Modal>
  );
}

function AddToAlbum({ items, onClose }: { items: string[]; onClose: () => void }) {
  const albums = useQuery({ queryKey: ["albums"], queryFn: () => api.get<Album[]>("/api/photos/albums") });
  const [target, setTarget] = useState<string>("new");
  const [name, setName] = useState("");
  const save = useAction(() => (target === "new" ? api.post("/api/photos/albums", { name, items }) : api.put(`/api/photos/albums/${target}`, { add: items })), { success: trn(items.length, "{0} photo added to the album", "{0} photos added to the album"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Add to album")} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={save.isPending} disabled={target === "new" && !name.trim()} onClick={() => save.mutate()}>{tr("Add")}</Button></>}>
      <div className="space-y-2">
        {albums.data?.filter((a) => roleOf(a) !== "view").map((a) => (
          <label key={a.id} className="flex cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 hover:bg-panel-2">
            <input type="radio" checked={target === a.id} onChange={() => setTarget(a.id)} />
            <span className="flex-1">{a.name}{a.from && <span className="ml-1.5 text-muted text-[12px]">· {tr("Shared by {0}", a.from)}</span>}</span><span className="text-muted text-[12px]">{a.count}</span>
          </label>
        ))}
        <label className="flex cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 hover:bg-panel-2">
          <input type="radio" checked={target === "new"} onChange={() => setTarget("new")} />
          <span>{tr("New album")}</span>
        </label>
        {target === "new" && <Input autoFocus placeholder={tr("Album name")} value={name} onChange={(e) => setName(e.target.value)} />}
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function Grid({ groups, selected, onToggle, onOpen }: { groups: { label: string; start: number; items: Item[] }[]; selected: string[] | null; onToggle: (p: string) => void; onOpen: (i: number) => void }) {
  return (
    <div className="space-y-6">
      {groups.map((g) => (
        <section key={g.label + g.start}>
          <h3 className="sticky top-0 z-10 -mx-1 mb-2 bg-bg/90 px-1 py-1.5 text-[14px] font-semibold capitalize backdrop-blur">{g.label}</h3>
          <div className="grid grid-cols-[repeat(auto-fill,minmax(120px,1fr))] gap-1">
            {g.items.map((it, k) => {
              const on = selected?.includes(it.path);
              return (
                <button key={it.path} onClick={() => (selected ? onToggle(it.path) : onOpen(g.start + k))} className={`group relative aspect-square overflow-hidden rounded-md bg-panel-2 ${on ? "ring-3 ring-accent" : ""}`}>
                  <img src={thumb(it.path)} alt="" loading="lazy" className={`h-full w-full object-cover transition ${on ? "scale-90" : "group-hover:scale-105"}`} />
                  {it.video && <span className="absolute right-1.5 bottom-1.5 rounded-full bg-black/60 p-1 text-white"><Play size={12} /></span>}
                  {selected && <span className={`absolute top-1.5 left-1.5 flex h-5 w-5 items-center justify-center rounded-full border-2 ${on ? "border-accent bg-accent text-white" : "border-white/80 bg-black/30"}`}>{on && <Check size={12} />}</span>}
                </button>
              );
            })}
          </div>
        </section>
      ))}
    </div>
  );
}

/** The photos visually similar to each other (perceptual hash), group by
 * group: select the copies to move to the trash. */
function DuplicatesView() {
  const { confirm } = useUI();
  const [selected, setSelected] = useState<string[]>([]);
  const [open, setOpen] = useState<number | null>(null);
  const dupes = useQuery({ queryKey: ["photos-duplicates"], queryFn: () => api.get<{ installed: boolean; groups: Item[][] }>("/api/photos/duplicates") });
  const trash = useAction((paths: string[]) => api.post("/api/files/trash", { paths }), { success: tr("Moved to the trash"), onDone: () => setSelected([]) });
  if (dupes.isLoading) return <Spinner />;
  const groups = dupes.data?.groups ?? [];
  const flat = groups.flat();
  let start = 0;
  const gridGroups = groups.map((g) => {
    const out = { label: tr("{0} similar photos", g.length), start, items: g };
    start += g.length;
    return out;
  });
  return (
    <div>
      {groups.length > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-2 text-[13px]">
          <span>{trn(groups.length, "{0} group of similar photos", "{0} groups of similar photos")}</span>
          <div className="flex-1" />
          {selected.length > 0 && <span>{tr("{0} selected", selected.length)}</span>}
          <Button size="sm" variant="ghost" onClick={() => setSelected(groups.flatMap((g) => g.slice(1).map((i) => i.path)))}>{tr("Select the older copies")}</Button>
          <Button size="sm" variant="danger" icon={<Trash2 size={14} />} disabled={!selected.length} loading={trash.isPending} onClick={async () => { if (await confirm({ title: tr("Move to the trash?"), text: trn(selected.length, "{0} photo will be moved to the trash of its share.", "{0} photos will be moved to the trash of their share."), danger: true })) trash.mutate(selected); }}>{tr("Move to the trash")}</Button>
        </div>
      )}
      {groups.length === 0 && (
        <Card><Empty icon={<Copy />} title={dupes.data?.installed ? tr("No duplicates") : tr("Thumbnail tools are not installed")} text={dupes.data?.installed ? tr("Similar photos (bursts, resized copies…) are detected during indexing; reindex to analyze recent photos.") : tr("libvips (with the iPhone HEIC format) and ffmpeg for videos.")} /></Card>
      )}
      {groups.length > 0 && <Grid groups={gridGroups} selected={selected} onToggle={(p) => setSelected((s) => (s.includes(p) ? s.filter((x) => x !== p) : [...s, p]))} onOpen={(i) => setOpen(i)} />}
      {open !== null && <Viewer items={flat} index={open} onIndex={setOpen} onClose={() => setOpen(null)} />}
    </div>
  );
}

function AlbumsView({ onOpen, admin }: { onOpen: (a: Album) => void; admin: boolean }) {
  const { data, isLoading } = useQuery({ queryKey: ["albums"], queryFn: () => api.get<Album[]>("/api/photos/albums") });
  const family = useFamily();
  const familyOn = family.data?.family ?? true;
  const [name, setName] = useState<string | null>(null);
  const [sharing, setSharing] = useState<Album | null>(null);
  const create = useAction(() => api.post("/api/photos/albums", { name, items: [] }), { onDone: () => setName(null) });
  if (isLoading) return <Spinner />;
  return (
    <div>
      <FamilyFeed albums={data ?? []} onOpen={onOpen} />
      <div className="grid grid-cols-[repeat(auto-fill,minmax(180px,1fr))] gap-4">
        {data?.map((a) => (
          <button key={a.id} onClick={() => onOpen(a)} className="group text-left">
            <div className="relative aspect-square overflow-hidden rounded-xl bg-panel-2">
              {a.cover ? <img src={thumb(a.cover)} alt="" loading="lazy" className="h-full w-full object-cover transition group-hover:scale-105" /> : <div className="flex h-full items-center justify-center text-muted"><Images size={36} /></div>}
              {a.shared && <span className="absolute top-2 right-2 rounded-full bg-black/60 p-1.5 text-white" title={tr("Shared by link")}><Link2 size={13} /></span>}
              {a.from && <span className="absolute top-2 left-2 rounded-full bg-black/60 px-2 py-1 text-[11px] text-white" title={tr("Shared by {0}", a.from)}><Users size={11} className="mr-1 inline" />{a.from}</span>}
              {!a.from && !!(a.members?.length || a.with?.length) && <span className="absolute top-2 left-2 rounded-full bg-black/60 p-1.5 text-white" title={tr("Shared with {0}", a.members?.length || a.with?.length || 0)}><Users size={13} /></span>}
              {!a.from && familyOn && <span role="button" tabIndex={0} className="absolute right-2 bottom-2 rounded-full bg-black/60 p-1.5 text-white opacity-0 transition group-hover:opacity-100 focus:opacity-100" title={tr("Share album")} onClick={(e) => { e.stopPropagation(); setSharing(a); }} onKeyDown={(e) => { if (e.key === "Enter") { e.stopPropagation(); setSharing(a); } }}><Users size={13} /></span>}
            </div>
            <div className="mt-2 truncate font-medium text-[13.5px]">{a.name}</div>
            <div className="text-muted text-[12px]">{trn(a.count, "{0} item", "{0} items")}{roleOf(a) === "add" && <> · {tr("you can add photos")}</>}{!!a.likes && <> · ♥ {a.likes}</>}{!!a.comments && <> · {trn(a.comments, "{0} comment", "{0} comments")}</>}</div>
          </button>
        ))}
        <button onClick={() => setName("")} className="flex aspect-square flex-col items-center justify-center gap-2 rounded-xl border-2 border-dashed border-line text-muted hover:border-accent hover:text-accent">
          <Plus size={28} /><span className="text-[13px]">{tr("New album")}</span>
        </button>
      </div>
      <Modal open={name !== null} onClose={() => setName(null)} title={tr("New album")} footer={<><Button onClick={() => setName(null)}>{tr("Cancel")}</Button><Button variant="primary" disabled={!name?.trim()} loading={create.isPending} onClick={() => create.mutate()}>{tr("Create")}</Button></>}>
        <Field label={tr("Album name")}><Input autoFocus value={name ?? ""} onChange={(e) => setName(e.target.value)} /></Field>
        <p className="mt-3 text-muted text-[12.5px]">{tr("Then add photos from the timeline with \"Select\".")}{familyOn && <> {tr("Share it with the family to let them add theirs, comment and like.")}</>}</p>
        <ErrorBox error={create.error} />
      </Modal>
      {sharing && <ShareAlbumModal album={sharing} onClose={() => setSharing(null)} />}
      {admin && <FamilySwitch />}
    </div>
  );
}

export default function Photos({ me, initialTab }: { me: Me; initialTab?: "albums" }) {
  const admin = me.role === "admin";
  const { confirm } = useUI();
  const [tab, setTab] = useState<"all" | "albums" | "dupes" | "people" | "places" | "things">(initialTab ?? "all");
  const unread = useFeed().data?.unread ?? 0;
  const [slides, setSlides] = useState(false);
  const [albumSharing, setAlbumSharing] = useState(false);
  const [talk, setTalk] = useState(false);
  const [album, setAlbum] = useState<Album | null>(null);
  // A person, a thing or a place chosen in the smart views; a memory.
  const [filter, setFilter] = useState<Filter | null>(null);
  const [person, setPerson] = useState<Person | null>(null);
  const [memory, setMemory] = useState<Memory | null>(null);
  const [recap, setRecap] = useState<Recap | null>(null);
  const smart = useSmart();
  const [smartSettings, setSmartSettings] = useState(false);
  const smartSearch = !!smart.data?.objects && !album && !filter;
  const [search, setSearch] = useState("");
  const [qText, setQText] = useState("");
  useEffect(() => { const t = setTimeout(() => setQText(search.trim()), 350); return () => clearTimeout(t); }, [search]);
  const [limit, setLimit] = useState(PAGE);
  const showGrid = tab === "all" || !!album || !!filter || !!memory || !!recap;
  const searching = smartSearch && !!qText && tab === "all" && !memory && !recap;
  const fq = filter ? { [filter.kind]: filter.id } : {};
  const timeline = useQuery({
    queryKey: ["photos", limit, album?.id ?? "", album || filter ? "" : qText, filter?.kind ?? "", filter?.id ?? ""],
    queryFn: () => api.get<Page>(`/api/photos${q({ offset: 0, limit, album: album?.id, q: album || filter ? undefined : qText, ...fq })}`),
    refetchInterval: (d) => (d.state.data?.running || d.state.data?.preparing || (d.state.data && !d.state.data.installed) ? 4000 : 60000),
    enabled: showGrid && !searching && !memory && !recap,
  });
  // Search by description, tags and names (smart features on): best first.
  const found = useQuery({
    queryKey: ["photo-search", qText],
    queryFn: () => api.get<{ items: Item[] }>(`/api/photos/search${q({ q: tagOf(qText) ?? qText })}`),
    enabled: searching,
  });
  const data: Page | undefined = memory
    ? { installed: true, total: memory.items.length, items: memory.items, running: false, updated: "" }
    : recap
      ? { installed: true, total: recap.items.length, items: recap.items, running: false, updated: "" }
      : searching
      ? found.data && { installed: true, total: found.data.items.length, items: found.data.items, running: false, updated: "", folders: timeline.data?.folders }
      : timeline.data;
  const isLoading = memory || recap ? false : searching ? found.isLoading : timeline.isLoading;
  const error = searching ? found.error : timeline.error;
  const reindex = useAction(() => api.post("/api/photos/reindex"));
  const [folders, setFolders] = useState(false);
  const [importing, setImporting] = useState(false);
  const [takeout, setTakeout] = useState<string | null>(null);
  // The picture tools are missing (an older NAS, or the first time): the
  // indexing installs them first, started once by itself.
  const tl = timeline.data;
  const needTools = !!(admin && tl && !tl.installed && tl.folders?.length);
  const prepStarted = useRef(false);
  useEffect(() => {
    if (!needTools || prepStarted.current || tl?.preparing || tl?.running) return;
    prepStarted.current = true;
    api.post("/api/photos/reindex").catch(() => {});
  }, [needTools, tl?.preparing, tl?.running]);
  const [open, setOpen] = useState<number | null>(null);
  const [selected, setSelected] = useState<string[] | null>(null);
  const [adding, setAdding] = useState(false);
  const [sharing, setSharing] = useState(false);
  const [renaming, setRenaming] = useState<string | null>(null);
  const removeItems = useAction((items: string[]) => api.put(`/api/photos/albums/${album!.id}`, { remove: items }), { onDone: () => setSelected(null) });
  const rename = useAction(() => api.put(`/api/photos/albums/${album!.id}`, { name: renaming }), { onDone: () => { setAlbum({ ...album!, name: renaming!.trim() }); setRenaming(null); } });
  const delAlbum = useAction(() => api.del(`/api/photos/albums/${album!.id}`), { success: tr("Album deleted"), onDone: () => setAlbum(null) });
  const sentinel = useRef<HTMLDivElement>(null);
  const items = useMemo(() => data?.items ?? [], [data]);
  const more = data && items.length < data.total;
  const familyOn = useFamily().data?.family ?? true;
  const albumRole = album ? roleOf(album) : undefined;
  const albumOwner = albumRole === "owner";
  // Comments and likes: in an album seen by more than its owner.
  const albumSocial = !!album && familyOn && (!albumOwner || !!album.members?.length || !!album.with?.length);

  useEffect(() => { setSelected(null); setLimit(PAGE); }, [tab, album?.id, qText, filter?.id, memory?.year, recap ? `${recap.year}-${recap.month}` : ""]);
  const back = () => { setFilter(null); setPerson(null); setMemory(null); setRecap(null); };
  useEffect(() => {
    const el = sentinel.current;
    if (!el || !more) return;
    const o = new IntersectionObserver((e) => { if (e[0].isIntersecting) setLimit((l) => l + PAGE); }, { rootMargin: "600px" });
    o.observe(el);
    return () => o.disconnect();
  }, [more, items.length]);

  const groups = useMemo(() => {
    if (searching) return items.length ? [{ label: tr("Best matches"), start: 0, items }] : [];
    const fmt = new Intl.DateTimeFormat(locale, { month: "long", year: "numeric" });
    const out: { label: string; start: number; items: Item[] }[] = [];
    items.forEach((it, i) => {
      const label = fmt.format(new Date(it.date * 1000));
      if (!out.length || out[out.length - 1].label !== label) out.push({ label, start: i, items: [] });
      out[out.length - 1].items.push(it);
    });
    return out;
  }, [items, searching]);
  const onIndex = useCallback((i: number) => setOpen(i), []);
  const toggle = (p: string) => setSelected((s) => (s ? (s.includes(p) ? s.filter((x) => x !== p) : [...s, p]) : [p]));

  const title = album ? album.name : memory ? (memory.yearsAgo === 1 ? tr("1 year ago") : tr("{0} years ago", memory.yearsAgo)) : recap ? new Intl.DateTimeFormat(locale, { month: "long", year: "numeric" }).format(new Date(recap.year, recap.month - 1, 1)) : filter ? filter.label : tr("Photos");
  const header = <PageHeader title={title} subtitle={data && showGrid ? trn(data.total, "{0} photo or video", "{0} photos and videos") : undefined} icon={<Images size={20} />} actions={<>
    {album && <>
      <Button size="sm" icon={<ArrowLeft size={14} />} onClick={() => setAlbum(null)}>{tr("Albums")}</Button>
      <SlideshowButton onClick={() => setSlides(true)} disabled={!items.length} />
      {albumSocial && <Button size="sm" icon={<MessageCircle size={14} />} onClick={() => setTalk((t) => !t)}>{tr("Comments")}</Button>}
      {albumOwner && <>
        {familyOn && <Button size="sm" icon={<Users size={14} />} onClick={() => setAlbumSharing(true)}>{tr("Share with the family")}</Button>}
        <Button size="sm" icon={<Link2 size={14} />} onClick={() => setSharing(true)}>{tr("Public link")}</Button>
        <Button size="sm" icon={<Pencil size={14} />} onClick={() => setRenaming(album.name)} title={tr("Rename")} />
        <Button size="sm" icon={<Trash2 size={14} />} title={tr("Delete album")} onClick={async () => { if (await confirm({ title: tr("Delete album?"), text: tr("Photos stay in their folders; only the album, its comments and its share links are deleted."), danger: true })) delAlbum.mutate(); }} />
      </>}
    </>}
    {(filter || memory) && <>
      <Button size="sm" icon={<ArrowLeft size={14} />} onClick={back}>{tr("Back")}</Button>
      {person && <PersonTools person={person} onGone={() => { back(); }} />}
    </>}
    {!album && !filter && !memory && !recap && tab === "all" && !!tl?.importTo?.length && <Button size="sm" variant="primary" icon={<Upload size={14} />} onClick={() => setImporting(true)}>{tr("Import photos")}</Button>}
    {!album && !filter && !memory && admin && (data || tab !== "all") && <Button size="sm" icon={<Sparkles size={14} />} onClick={() => setSmartSettings(true)}>{tr("Smart features")}</Button>}
    {!album && !filter && !memory && admin && data && tab === "all" && <>
      <Button size="sm" icon={<RefreshCcw size={14} />} loading={reindex.isPending || data.running} onClick={() => reindex.mutate()}>{data.running ? tr("Indexing…") : tr("Reindex")}</Button>
      <Button size="sm" icon={<Settings2 size={14} />} onClick={() => setFolders(true)}>{tr("Folders")}</Button>
    </>}
  </>} />;

  const tabList = (["all", "albums", ...(smart.data?.faces ? ["people" as const] : []), "places", ...(smart.data?.objects ? ["things" as const] : []), "dupes"] as const);
  const tabLabel = { all: tr("Timeline"), albums: tr("Albums"), people: tr("People"), places: tr("Places"), things: tr("Things"), dupes: tr("Duplicates") };
  const tabs = !album && !filter && !memory && (
    <div className="mb-4 flex flex-wrap items-center gap-2">
      <div className="flex flex-wrap rounded-lg border border-line p-0.5 text-[13px]">
        {tabList.map((t) => <button key={t} onClick={() => setTab(t)} className={`rounded-md px-3 py-1 ${tab === t ? "bg-panel-2 font-medium" : "text-muted"}`}>{tabLabel[t]}{t === "albums" && unread > 0 && <span className="ml-1.5 rounded-full bg-accent px-1.5 text-[10.5px] text-white" title={trn(unread, "{0} new", "{0} new")}>{unread}</span>}</button>)}
      </div>
      {tab === "all" && <div className="relative min-w-[180px] max-w-xs flex-1"><Search size={14} className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted" /><Input className="!pl-8" placeholder={smartSearch ? tr("Search: dog, beach, car, a folder…") : tr("Search for a folder or file")} value={search} onChange={(e) => setSearch(e.target.value)} /></div>}
    </div>
  );

  const selectBar = showGrid && data && data.total > 0 && albumRole !== "view" && (
    <div className="mb-3 flex flex-wrap items-center gap-2 text-[13px]">
      {selected ? <>
        <span>{tr("{0} selected", selected.length)}</span>
        <Button size="sm" variant="ghost" onClick={() => setSelected(items.map((i) => i.path))}>{tr("Select all")}</Button>
        <div className="flex-1" />
        {album ? <Button size="sm" icon={<X size={14} />} disabled={!selected.length} loading={removeItems.isPending} onClick={() => removeItems.mutate(selected)}>{tr("Remove from album")}</Button>
          : <Button size="sm" variant="primary" icon={<FolderPlus size={14} />} disabled={!selected.length} onClick={() => setAdding(true)}>{tr("Add to album")}</Button>}
        <Button size="sm" onClick={() => setSelected(null)}>{tr("Cancel")}</Button>
      </> : <><div className="flex-1" /><Button size="sm" icon={<Check size={14} />} onClick={() => setSelected([])}>{tr("Select")}</Button></>}
    </div>
  );

  const smartViews = !album && !filter && !memory && <>
    {tab === "people" && <PeopleView onOpen={(p) => { setPerson(p); setFilter({ kind: "person", id: String(p.id), label: p.name || tr("Unnamed person") }); }} />}
    {tab === "places" && <PlacesView onOpen={(p) => setFilter({ kind: "place", id: String(p.id), label: placeLabel(p) })} />}
    {tab === "things" && <ThingsView onOpen={(t) => setFilter({ kind: "tag", id: t.tag, label: tagLabel(t.tag) })} />}
  </>;
  if (!showGrid) return <div>{header}{tabs}{smart.data && <SmartProgress s={smart.data} />}{smartViews}{smartSettings && <SmartSettings onClose={() => setSmartSettings(false)} />}</div>;
  if (showGrid && (isLoading || !data)) return <div>{header}{tabs}<ErrorBox error={error} /><Spinner /></div>;
  if (showGrid && data && needTools) return <div>{header}<Card><Empty icon={<Plug />} title={tr("Preparing Photos…")} text={tr("The NAS is installing the picture tools, once (about 200 MB to download, a few minutes). Your photos appear here afterwards.")} action={<Spinner />} /></Card></div>;

  return (
    <div>
      {header}
      {tabs}
      {tab === "all" && !album && !filter && !memory && !recap && !qText && <PwaPhotoUpload />}
      <ErrorBox error={error} />
      {tab === "albums" && !album && !filter && <AlbumsView admin={admin} onOpen={(a) => { setAlbum(a); setTab("albums"); }} />}
      {album && album.from && <p className="-mt-2 mb-3 text-muted text-[12.5px]">{tr("Shared by {0}", album.from)}{albumRole === "add" && <> · {tr("Add your photos from the timeline with \"Select\" then \"Add to album\".")}</>}</p>}
      {album && albumSocial && talk && <Card className="mb-4 h-[340px]"><SocialPanel album={album.id} onClose={() => setTalk(false)} /></Card>}
      {tab === "all" && !album && !filter && !memory && !recap && !qText && <>{smart.data && <SmartProgress s={smart.data} />}<Memories onOpen={setMemory} /><Recaps onOpen={setRecap} /></>}
      {tab === "dupes" && !album && !filter && <DuplicatesView />}
      {showGrid && data && <>
        {!album && admin && data.folders?.length === 0 && <Card><Empty icon={<Images />} title={tr("No photo folders")} text={tr("Choose the shared folders that contain your photos.")} action={<Button variant="primary" onClick={() => setFolders(true)}>{tr("Choose folders")}</Button>} /></Card>}
        {data.total === 0 && !(admin && data.folders?.length === 0 && !album) && <Card><Empty icon={<Images />} title={album ? tr("Empty album") : qText ? tr("No results") : data.running ? tr("Indexing…") : tr("No photos")} text={album ? tr("Add photos from the timeline with \"Select\".") : qText ? undefined : (data.importTo?.length ? tr("Click \"Import photos\", or copy photos into a photo folder from a computer: they appear here after indexing.") : tr("Drop photos into a photo folder (Files, SMB, WebDAV…); they appear here after indexing."))} /></Card>}
        {selectBar}
        {data.total > 0 && <Grid groups={groups} selected={selected} onToggle={toggle} onOpen={setOpen} />}
        {more && <div ref={sentinel} className="py-6"><Spinner /></div>}
        {!admin && !album && data.total > 0 && <div className="mt-6"><Notice>{tr("To back up phone photos automatically, use a sync app (PhotoSync, FolderSync…) to WebDAV or SFTP, into a photo folder.")}</Notice></div>}
      </>}
      {open !== null && <Viewer items={items} index={open} onIndex={onIndex} onClose={() => setOpen(null)} album={albumSocial ? album?.id : undefined} />}
      {slides && <AlbumSlideshow items={items} onClose={() => setSlides(false)} />}
      {albumSharing && album && <ShareAlbumModal album={album} onClose={() => setAlbumSharing(false)} />}
      {smartSettings && <SmartSettings onClose={() => setSmartSettings(false)} />}
      {folders && <FoldersModal current={data?.folders ?? []} onClose={() => setFolders(false)} />}
      {importing && tl?.importTo && <ImportPhotos folders={tl.importTo} onClose={() => setImporting(false)} onTakeout={admin ? (d) => { setImporting(false); setTakeout(d); } : undefined} />}
      {takeout !== null && <TakeoutModal initialDest={takeout} onClose={() => setTakeout(null)} />}
      {adding && selected && <AddToAlbum items={selected} onClose={() => { setAdding(false); setSelected(null); }} />}
      {sharing && album && <ShareLinkModal album={album.id} name={album.name} onClose={() => setSharing(false)} />}
      <Modal open={renaming !== null} onClose={() => setRenaming(null)} title={tr("Rename album")} footer={<><Button onClick={() => setRenaming(null)}>{tr("Cancel")}</Button><Button variant="primary" disabled={!renaming?.trim()} loading={rename.isPending} onClick={() => rename.mutate()}>{tr("Rename")}</Button></>}>
        <Input autoFocus value={renaming ?? ""} onChange={(e) => setRenaming(e.target.value)} />
        <ErrorBox error={rename.error} />
      </Modal>
    </div>
  );
}
