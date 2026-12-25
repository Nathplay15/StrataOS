import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Check, Download, FolderPlus, Heart, ImagePlus, Link2, ListFilter, MessageCircle, Pencil, Plug, Plus, Search, SquareCheck, Trash2, Upload, Users, X, BookImage, CloudDownload } from "lucide-react";
import { api, q } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { cx } from "../lib/format";
import { locale, tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { Button, Card, Empty, ErrorBox, Input, MenuItem, Modal, Popover, Spinner, Tabs, useUI } from "../components/ui";
import { ShareLinkModal } from "../components/ShareLinkModal";
import { PwaPhotoUpload } from "../components/PwaPhotoUpload";
import { tagLabel, tagOf } from "../lib/photoTags";
import { Memories, MemoriesView, PeopleView, PersonTools, PlacesView, SmartProgress, ThingsView, placeLabel, useSmart, type Filter, type Memory, type Person, type Recap } from "./photos/Smart";
import { TakeoutModal } from "./system/CloudImport";
import { AlbumSlideshow, ShareAlbumModal, SlideshowButton, SocialPanel, roleOf, useFamily, useFeed, type Album } from "./photos/Family";
import { AddToAlbum, FavSelectionButton, Grid, ImportPhotos, PAGE, Scrubber, SelectionBar, Viewer, ZoomSlider, dayLabel, downloadAll, useShellInset, type Item, type Page } from "./photos/common";
import { ZOOM_DEFAULT, ZOOM_SIZES, clampZoom, dayGroups, ofKind, type Kind } from "./photos/layout";
import { PhotosChips, PhotosSideNav, PhotosTabBar, sectionList, type SectionId } from "./photos/Nav";
import { AlbumsView, NewAlbumModal, SharedView } from "./photos/Albums";
import { FoldersView, folderRoots } from "./photos/Folders";
import { DuplicatesView } from "./photos/Duplicates";
import { PhotoSettings, type SettingsTab } from "./photos/Settings";

// Photos (new layout, 0.23): a side menu (Timeline, Folders, People &
// things, Memories, Albums, Shared, Duplicates, then Settings and Refresh),
// a top bar (search, Add, thumbnail size, filter), a day-grouped grid with
// a year/month scrubber on the right, check boxes on hover and a floating
// bar for the selection. On a phone the side menu becomes a tab bar.

const ZOOM_KEY = "strata-photos-zoom";
const savedZoom = () => { try { const v = localStorage.getItem(ZOOM_KEY); return v === null ? ZOOM_DEFAULT : clampZoom(v); } catch { return ZOOM_DEFAULT; } };

type PeopleTab = "people" | "places" | "things";

export default function Photos({ me, initialSection }: { me: Me; initialSection?: SectionId }) {
  const admin = me.role === "admin";
  const simple = simpleMode(useUILevel(me));
  const { confirm } = useUI();
  const qc = useQueryClient();
  const root = useRef<HTMLDivElement>(null);
  const inset = useShellInset();
  const [section, setSection_] = useState<SectionId>(initialSection ?? "timeline");
  const [peopleTab, setPeopleTab] = useState<PeopleTab>("people");
  const [settingsTab, setSettingsTab] = useState<SettingsTab>("general");
  const unread = useFeed().data?.unread ?? 0;
  const [zoom, setZoom_] = useState(savedZoom);
  const setZoom = (z: number) => { setZoom_(z); try { localStorage.setItem(ZOOM_KEY, String(z)); } catch { /* private mode */ } };
  const size = ZOOM_SIZES[zoom];
  const [kind, setKind] = useState<Kind>("all");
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
  const smartSearch = !!smart.data?.objects && !album && !filter;
  const [search, setSearch] = useState("");
  const [qText, setQText] = useState("");
  useEffect(() => { const t = setTimeout(() => setQText(search.trim()), 350); return () => clearTimeout(t); }, [search]);
  const [limit, setLimit] = useState(PAGE);
  const detail = !!album || !!filter || !!memory || !!recap;
  const favView = section === "favorites" && !detail;
  const showGrid = section === "timeline" || section === "favorites" || detail;
  const searching = smartSearch && !!qText && section === "timeline" && !memory && !recap;
  const fq = filter ? { [filter.kind]: filter.id } : {};
  const timeline = useQuery({
    queryKey: ["photos", limit, album?.id ?? "", album || filter ? "" : qText, filter?.kind ?? "", filter?.id ?? "", favView ? "fav" : ""],
    queryFn: () => api.get<Page>(`/api/photos${q({ offset: 0, limit, album: album?.id, q: album || filter ? undefined : qText, favorites: favView ? 1 : undefined, ...fq })}`),
    refetchInterval: (d) => (d.state.data?.running || d.state.data?.preparing || (d.state.data && !d.state.data.installed) ? 4000 : 60000),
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
  const albums = useQuery({ queryKey: ["albums"], queryFn: () => api.get<Album[]>("/api/photos/albums") });
  const [importing, setImporting] = useState(false);
  const [takeout, setTakeout] = useState<string | null>(null);
  const [newAlbum, setNewAlbum] = useState(false);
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
  const [selected, setSelected] = useState<string[]>([]);
  const [selectMode, setSelectMode] = useState(false);
  const selecting = selectMode || selected.length > 0;
  const [adding, setAdding] = useState(false);
  const [sharing, setSharing] = useState(false);
  const [renaming, setRenaming] = useState<string | null>(null);
  // Moved to the trash here: hidden at once (the index forgets them at its next pass).
  const [gone, setGone] = useState<Set<string>>(() => new Set());
  const clearSel = () => { setSelected([]); setSelectMode(false); };
  const removeItems = useAction((items: string[]) => api.put(`/api/photos/albums/${album!.id}`, { remove: items }), { onDone: clearSel });
  const trash = useAction((paths: string[]) => api.post("/api/files/trash", { paths }).then(() => paths), { success: tr("Moved to the trash"), onDone: (paths) => { setGone((g) => new Set([...g, ...paths])); clearSel(); } });
  const rename = useAction(() => api.put(`/api/photos/albums/${album!.id}`, { name: renaming }), { onDone: () => { setAlbum({ ...album!, name: renaming!.trim() }); setRenaming(null); } });
  const delAlbum = useAction(() => api.del(`/api/photos/albums/${album!.id}`), { success: tr("Album deleted"), onDone: () => setAlbum(null) });
  const sentinel = useRef<HTMLDivElement>(null);
  const items = useMemo(() => ofKind((data?.items ?? []).filter((i) => !gone.has(i.path)), kind), [data, gone, kind]);
  const more = !!data && (data.items.length ?? 0) < data.total;
  const familyOn = useFamily().data?.family ?? true;
  const albumRole = album ? roleOf(album) : undefined;
  const albumOwner = albumRole === "owner";
  // Comments and likes: in an album seen by more than its owner.
  const albumSocial = !!album && familyOn && (!albumOwner || !!album.members?.length || !!album.with?.length);
  const canSelect = showGrid && albumRole !== "view";

  const back = () => { setFilter(null); setPerson(null); setMemory(null); setRecap(null); };
  const setSection = (s: SectionId) => { setSection_(s); setAlbum(null); back(); setTalk(false); };
  useEffect(() => { clearSel(); setLimit(PAGE); }, [section, album?.id, qText, filter?.id, memory?.year, recap ? `${recap.year}-${recap.month}` : ""]);
  useEffect(() => {
    const el = sentinel.current;
    if (!el || !more) return;
    const o = new IntersectionObserver((e) => { if (e[0].isIntersecting) setLimit((l) => l + PAGE); }, { rootMargin: "600px" });
    o.observe(el);
    return () => o.disconnect();
  }, [more, items.length]);
  // Typing in the search box brings the timeline.
  const onSearch = (v: string) => { setSearch(v); if (v && section !== "timeline" && !detail) setSection("timeline"); };

  const groups = useMemo(() => {
    if (searching) return items.length ? [{ key: "best", label: tr("Best matches"), start: 0, items, year: 0, month: 0 }] : [];
    return dayGroups(items, dayLabel);
  }, [items, searching]);
  const onIndex = useCallback((i: number) => setOpen(i), []);
  const select = (paths: string[], on: boolean) => setSelected((s) => (on ? [...new Set([...s, ...paths])] : s.filter((x) => !paths.includes(x))));
  const jump = (key: string) => root.current?.querySelector(`[data-day="${key}"]`)?.scrollIntoView({ block: "start", behavior: "smooth" });
  const refresh = () => qc.invalidateQueries({ predicate: (x) => String(x.queryKey[0]).startsWith("photo") || x.queryKey[0] === "albums" || x.queryKey[0] === "album-activity" });

  // ---- Top bar ----
  const addRef = useRef<HTMLSpanElement>(null);
  const filterRef = useRef<HTMLSpanElement>(null);
  const [addMenu, setAddMenu] = useState(false);
  const [filterMenu, setFilterMenu] = useState(false);
  const canImport = !!tl?.importTo?.length;
  const gridSection = showGrid || section === "folders" || section === "dupes" || section === "albums" || section === "shared";
  const topBar = (
    <div className="photos-topbar mb-4 flex flex-wrap items-center gap-2">
      <div className="relative min-w-[160px] max-w-md flex-[2]">
        <Search size={14} className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted" />
        <Input type="search" className="!pl-8" aria-label={tr("Search")} placeholder={smartSearch ? tr("Search: dog, beach, car, a folder…") : tr("Search for a folder or file")} value={search} onChange={(e) => onSearch(e.target.value)} disabled={detail} />
      </div>
      <div className="hidden flex-1 @3xl:block" />
      {gridSection && <span className="hidden items-center gap-1.5 text-muted @3xl:flex"><ZoomSlider value={zoom} onChange={setZoom} /></span>}
      {showGrid && <>
        <span ref={filterRef} className="inline-flex"><Button size="sm" icon={<ListFilter size={14} />} onClick={() => setFilterMenu((o) => !o)} aria-haspopup="menu" aria-expanded={filterMenu} className={cx(kind !== "all" && "!text-accent")}>
          <span className="hidden @xl:inline">{kind === "photo" ? tr("Photos only") : kind === "video" ? tr("Videos only") : tr("Filter")}</span>
        </Button></span>
        {filterMenu && (
          <Popover anchor={filterRef} onClose={() => setFilterMenu(false)} className="w-52 p-1.5 text-[13px]" label={tr("Filter")}>
            {([["all", tr("Photos and videos")], ["photo", tr("Photos only")], ["video", tr("Videos only")]] as const).map(([k, l]) => (
              <MenuItem key={k} role="menuitemradio" aria-checked={kind === k} icon={<Check size={15} className={kind === k ? "" : "invisible"} />} onClick={() => { setKind(k); setFilterMenu(false); }}>{l}</MenuItem>
            ))}
          </Popover>
        )}
      </>}
      {canSelect && items.length > 0 && !selecting && <Button size="sm" icon={<SquareCheck size={14} />} onClick={() => setSelectMode(true)} title={tr("Select")}><span className="hidden @xl:inline">{tr("Select")}</span></Button>}
      <span ref={addRef} className="inline-flex"><Button size="sm" variant="primary" icon={<Plus size={14} />} onClick={() => setAddMenu((o) => !o)} aria-haspopup="menu" aria-expanded={addMenu}>{tr("Add")}</Button></span>
      {addMenu && (
        <Popover anchor={addRef} onClose={() => setAddMenu(false)} className="w-60 p-1.5 text-[13px]" label={tr("Add")}>
          {canImport && <MenuItem icon={<Upload size={15} />} onClick={() => { setAddMenu(false); setImporting(true); }}>{tr("Import photos")}</MenuItem>}
          <MenuItem icon={<BookImage size={15} />} onClick={() => { setAddMenu(false); setNewAlbum(true); }}>{tr("New album")}</MenuItem>
          {admin && canImport && <MenuItem icon={<CloudDownload size={15} />} onClick={() => { setAddMenu(false); setTakeout(tl!.importTo![0].path); }}>{tr("Import from Google Photos")}</MenuItem>}
        </Popover>
      )}
    </div>
  );

  // ---- Title of the current view, with its actions ----
  const secLabel = section === "settings" ? tr("Settings") : sectionList(0).find((s) => s.id === section)?.label ?? tr("Photos");
  const title = album ? album.name : memory ? (memory.yearsAgo === 1 ? tr("1 year ago") : tr("{0} years ago", memory.yearsAgo)) : recap ? new Intl.DateTimeFormat(locale, { month: "long", year: "numeric" }).format(new Date(recap.year, recap.month - 1, 1)) : filter ? filter.label : secLabel;
  const header = (
    <div className="mb-3 flex flex-wrap items-center gap-2">
      {detail && <Button size="sm" variant="ghost" icon={<ArrowLeft size={15} />} onClick={() => { if (album) setAlbum(null); else back(); }} title={tr("Back")} aria-label={tr("Back")} />}
      <div className="min-w-0 flex-1">
        <h1 className="truncate text-[18px] font-semibold first-letter:uppercase">{title}</h1>
        {data && showGrid && <div className="text-muted text-[12.5px]">{trn(data.total, "{0} photo or video", "{0} photos and videos")}{album?.from && <> · {tr("Shared by {0}", album.from)}</>}</div>}
      </div>
      {album && <>
        <SlideshowButton onClick={() => setSlides(true)} disabled={!items.length} />
        {albumSocial && <Button size="sm" icon={<MessageCircle size={14} />} onClick={() => setTalk((t) => !t)}>{tr("Comments")}</Button>}
        {albumOwner && <>
          {familyOn && <Button size="sm" icon={<Users size={14} />} onClick={() => setAlbumSharing(true)}>{tr("Share with the family")}</Button>}
          <Button size="sm" icon={<Link2 size={14} />} onClick={() => setSharing(true)}>{tr("Public link")}</Button>
          <Button size="sm" icon={<Pencil size={14} />} onClick={() => setRenaming(album.name)} title={tr("Rename")} aria-label={tr("Rename")} />
          <Button size="sm" icon={<Trash2 size={14} />} title={tr("Delete album")} aria-label={tr("Delete album")} onClick={async () => { if (await confirm({ title: tr("Delete album?"), text: tr("Photos stay in their folders; only the album, its comments and its share links are deleted."), danger: true })) delAlbum.mutate(); }} />
        </>}
      </>}
      {person && <PersonTools person={person} onGone={back} />}
    </div>
  );

  // ---- Body of the current section ----
  const people = () => {
    const tabs = [...(smart.data?.faces ? [{ id: "people" as const, label: tr("People") }] : []), { id: "places" as const, label: tr("Places") }, ...(smart.data?.objects ? [{ id: "things" as const, label: tr("Things") }] : [])];
    const cur = tabs.find((t) => t.id === peopleTab)?.id ?? tabs[0].id;
    return <>
      {smart.data && <SmartProgress s={smart.data} />}
      {smart.data && !smart.data.enabled && (
        <Card className="mb-4"><Empty icon={<ImagePlus />} title={tr("Smart features are off")} text={tr("Recognises faces to group them into people, things and scenes (dog, beach, car…) and lets you search photos by description. Everything is computed on the NAS: no photo leaves it. Each user only sees the people and things of the photos they can open, and names people for themselves.")}
          action={admin ? <Button variant="primary" onClick={() => { setSettingsTab("smart"); setSection("settings"); }}>{tr("Smart features")}</Button> : undefined} /></Card>
      )}
      {tabs.length > 1 && <Tabs tabs={tabs} value={cur} onChange={setPeopleTab} />}
      {cur === "people" && <PeopleView onOpen={(p) => { setPerson(p); setFilter({ kind: "person", id: String(p.id), label: p.name || tr("Unnamed person") }); }} />}
      {cur === "places" && <PlacesView onOpen={(p) => setFilter({ kind: "place", id: String(p.id), label: placeLabel(p) })} />}
      {cur === "things" && <ThingsView onOpen={(t) => setFilter({ kind: "tag", id: t.tag, label: tagLabel(t.tag) })} />}
    </>;
  };

  const gridBody = () => {
    if (isLoading || !data) return <><ErrorBox error={error} /><Spinner /></>;
    if (needTools && !album) return <Card><Empty icon={<Plug />} title={tr("Preparing Photos…")} text={tr("The NAS is installing the picture tools, once (about 200 MB to download, a few minutes). Your photos appear here afterwards.")} action={<Spinner />} /></Card>;
    const timelineHome = section === "timeline" && !detail && !qText;
    if (favView && items.length === 0 && !qText) return <><ErrorBox error={error} /><Card><Empty icon={<Heart />} title={tr("No favourites yet")} text={tr("Click the heart on a photo or a video (or right-click it) to find it here, on every device.")} /></Card></>;
    return <>
      <ErrorBox error={error} />
      {timelineHome && <PwaPhotoUpload />}
      {album && albumRole === "add" && <p className="-mt-1 mb-3 text-muted text-[12.5px]">{tr("Add your photos from the timeline with \"Select\" then \"Add to album\".")}</p>}
      {album && albumSocial && talk && <Card className="mb-4 h-[340px]"><SocialPanel album={album.id} onClose={() => setTalk(false)} /></Card>}
      {timelineHome && <>{smart.data && <SmartProgress s={smart.data} />}<Memories onOpen={setMemory} /></>}
      {!album && admin && data.folders?.length === 0 && <Card><Empty icon={<FolderPlus />} title={tr("No photo folders")} text={tr("Choose the shared folders that contain your photos.")} action={<Button variant="primary" onClick={() => setSection("settings")}>{tr("Choose folders")}</Button>} /></Card>}
      {items.length === 0 && !(admin && data.folders?.length === 0 && !album) && (
        <Card><Empty icon={<ImagePlus />} title={album ? tr("Empty album") : qText ? tr("No results") : data.running ? tr("Indexing…") : tr("No photos")}
          text={album ? tr("Add photos from the timeline with \"Select\".") : qText ? undefined : (canImport ? tr("Click \"Import photos\", or copy photos into a photo folder from a computer: they appear here after indexing.") : tr("Drop photos into a photo folder (Files, SMB, WebDAV…); they appear here after indexing."))}
          action={!album && !qText && canImport ? <Button variant="primary" icon={<Upload size={15} />} onClick={() => setImporting(true)}>{tr("Import photos")}</Button> : undefined} /></Card>
      )}
      {items.length > 0 && (
        <div className="flex gap-3">
          <div className="min-w-0 flex-1">
            <Grid groups={groups} size={size} selected={selected} selecting={selecting} onSelect={canSelect ? select : undefined} onOpen={setOpen} />
            {more && <div ref={sentinel} className="py-6"><Spinner /></div>}
          </div>
          {!searching && <Scrubber groups={groups} onJump={jump} more={more} onMore={() => setLimit((l) => l + PAGE * 3)} />}
        </div>
      )}
      {selecting && (
        <SelectionBar count={selected.length} bottom={inset} onAll={() => setSelected(items.map((i) => i.path))} onClear={clearSel}>
          {album
            ? <Button size="sm" icon={<X size={14} />} disabled={!selected.length} loading={removeItems.isPending} onClick={() => removeItems.mutate(selected)}>{tr("Remove from album")}</Button>
            : <Button size="sm" variant="primary" icon={<FolderPlus size={14} />} disabled={!selected.length} onClick={() => setAdding(true)}>{tr("Add to album")}</Button>}
          <FavSelectionButton paths={selected} />
          <Button size="sm" icon={<Download size={14} />} disabled={!selected.length} onClick={() => downloadAll(selected)} title={tr("Download")} aria-label={tr("Download")} />
          {!album && !memory && !recap && !favView && (
            <Button size="sm" variant="danger" icon={<Trash2 size={14} />} disabled={!selected.length} loading={trash.isPending} title={tr("Move to the trash")} aria-label={tr("Move to the trash")}
              onClick={async () => { if (await confirm({ title: tr("Move to the trash?"), text: trn(selected.length, "{0} photo will be moved to the trash of its share.", "{0} photos will be moved to the trash of their share."), danger: true })) trash.mutate(selected); }} />
          )}
        </SelectionBar>
      )}
    </>;
  };

  let body;
  if (showGrid) body = gridBody();
  else if (section === "folders") body = <FoldersView roots={folderRoots(tl)} size={size} kind={kind} admin={admin} onSettings={() => setSection("settings")} />;
  else if (section === "people") body = people();
  else if (section === "memories") body = <MemoriesView onMemory={setMemory} onRecap={setRecap} />;
  else if (section === "albums") body = albums.isLoading ? <Spinner /> : <><ErrorBox error={albums.error} /><AlbumsView albums={albums.data ?? []} size={size} familyOn={familyOn} onOpen={setAlbum} onNew={() => setNewAlbum(true)} /></>;
  else if (section === "shared") body = albums.isLoading ? <Spinner /> : <><ErrorBox error={albums.error} /><SharedView albums={albums.data ?? []} size={size} familyOn={familyOn} onOpen={setAlbum} /></>;
  else if (section === "dupes") body = <DuplicatesView size={size} />;
  else body = <PhotoSettings admin={admin} simple={simple} page={tl} tab={settingsTab} onTab={setSettingsTab} zoom={zoom} onZoom={setZoom} />;

  return (
    <div ref={root} className="photos-app @container" data-photos-app>
      <div className="flex gap-5">
        <PhotosSideNav value={section} onChange={setSection} unread={unread} onRefresh={refresh} refreshing={timeline.isFetching && !timeline.isLoading} />
        <div className="min-w-0 flex-1">
          {topBar}
          {!detail && <PhotosChips value={section} onChange={setSection} unread={unread} />}
          {header}
          {body}
        </div>
      </div>
      {!selecting && <PhotosTabBar value={section} onChange={setSection} unread={unread} bottom={inset} />}
      {open !== null && <Viewer items={items} index={open} onIndex={onIndex} onClose={() => setOpen(null)} album={albumSocial ? album?.id : undefined} />}
      {slides && <AlbumSlideshow items={items} onClose={() => setSlides(false)} />}
      {albumSharing && album && <ShareAlbumModal album={album} onClose={() => setAlbumSharing(false)} />}
      {importing && tl?.importTo && <ImportPhotos folders={tl.importTo} onClose={() => setImporting(false)} onTakeout={admin ? (d) => { setImporting(false); setTakeout(d); } : undefined} />}
      {takeout !== null && <TakeoutModal initialDest={takeout} onClose={() => setTakeout(null)} />}
      {newAlbum && <NewAlbumModal familyOn={familyOn} onClose={() => setNewAlbum(false)} onCreated={() => setSection("albums")} />}
      {adding && <AddToAlbum items={selected} onClose={() => { setAdding(false); clearSel(); }} />}
      {sharing && album && <ShareLinkModal album={album.id} name={album.name} onClose={() => setSharing(false)} />}
      <Modal open={renaming !== null} onClose={() => setRenaming(null)} title={tr("Rename album")} footer={<><Button onClick={() => setRenaming(null)}>{tr("Cancel")}</Button><Button variant="primary" disabled={!renaming?.trim()} loading={rename.isPending} onClick={() => rename.mutate()}>{tr("Rename")}</Button></>}>
        <Input autoFocus value={renaming ?? ""} onChange={(e) => setRenaming(e.target.value)} />
        <ErrorBox error={rename.error} />
      </Modal>
    </div>
  );
}
