// The Videos app (0.23 layout; it was "Media"): the films and series of the
// shared folders (api/h_cinema.go). A side menu (home, continue watching,
// watch lists, collections, one entry per library, the categories, then
// what plays on the TVs and speakers of the home), a home page with a
// carousel of the newest titles and rows below it, library pages with
// filters and sorting, a page per title (play or resume, seasons and
// episodes, cast, files) and the player (subtitles, cast to a TV).
// The TV plugged into the NAS keeps its own 10-foot menu (media/Cinema.tsx
// CinemaTab, pages/Hdmi.tsx).
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft, ChevronLeft, ChevronRight, Clapperboard, Clock, Expand, Film, Folder, Heart, Info, LayoutGrid, Library, List, ListPlus, MonitorPlay, Play, RefreshCw,
  RotateCcw, Settings, Sparkles, Star, Tv, Users, Cast as CastIcon, Radio, HelpCircle,
} from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me, Share } from "../lib/types";
import { ago, bytes, cx, num } from "../lib/format";
import { tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import {
  addedAt, applyFilter, collections, continueWatching, decadesOf, epLabel, featured, genresOf, group, libraryOf, matches, nextEpisode, percent, seasons, workKey,
  type CinemaItem, type Filter, type Position, type Work,
} from "../lib/videos";
import { Badge, Button, Details, Empty, ErrorBox, Field, IconButton, Input, MenuItem, Modal, Select, Spinner, Tabs } from "../components/ui";
import { MediaShell, ShelfRow, ShellHeading, usePlaceRequests, type ShellItem } from "../components/media/MediaShell";
import { TvRemoteModal } from "../components/ApplianceConsole";
import { CastButton } from "../components/Cast";
import { HeartButton, useFavorites } from "../components/Favorites";
import { isFavWork } from "../lib/favorites";
import { ContextMenu, menuPoint } from "../desktop/ContextMenu";
import { ageLabel, CinemaPlayer, ListModal, Poster, PosterCard, Screensaver, TmdbOn, VideoSettings, type CinemaData, type Profile, type WatchList } from "./media/Cinema";
import { CastPage, DLNAPage, MediaServersPage, TVPage } from "./media/Outputs";

type Play = { item: CinemaItem; start: number };

export default function Media({ me }: { me: Me }) {
  const admin = me.role === "admin";
  const simple = simpleMode(useUILevel(me));
  const qc = useQueryClient();
  const lib = useQuery({ queryKey: ["cinema"], queryFn: () => api.get<CinemaData>("/api/cinema"), refetchInterval: (qq) => (qq.state.data?.running ? 5000 : 60000) });
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares"), staleTime: 60000 });
  const profiles = useQuery({ queryKey: ["cinema-profiles"], queryFn: () => api.get<Profile[]>("/api/cinema/profiles"), staleTime: 60000 });
  const lists = useQuery({ queryKey: ["cinema-lists"], queryFn: () => api.get<WatchList[]>("/api/cinema/lists"), refetchInterval: 30000 });
  const scan = useAction(() => api.post("/api/cinema/scan", {}), { onDone: () => qc.invalidateQueries({ queryKey: ["cinema"] }) });
  const playOnTv = useAction((path: string) => api.post("/api/hdmi/remote/play", { path }), { success: tr("Sent to the TV") });

  const [place, setPlace] = useState("home");
  const [search, setSearch] = useState("");
  const [detail, setDetail] = useState<Work | null>(null);
  const [play, setPlay] = useState<Play | null>(null);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [listSel, setListSel] = useState<WatchList | null>(null);
  const [newList, setNewList] = useState<string | null>(null);
  const [tvRemote, setTvRemote] = useState(false);
  // Family profiles: age limits the server applies to the accounts an
  // administrator chose; anyone may also pick a profile here for a stricter view.
  const [profileId, setProfileId] = useState<string | null>(() => { try { return localStorage.getItem("strata-profile"); } catch { return null; } });
  useEffect(() => { try { if (profileId) localStorage.setItem("strata-profile", profileId); else localStorage.removeItem("strata-profile"); } catch { /* private mode */ } }, [profileId]);
  const mkList = useAction(() => api.post("/api/cinema/lists", { name: newList ?? "" }), { success: tr("List created"), onDone: () => { setNewList(null); void qc.invalidateQueries({ queryKey: ["cinema-lists"] }); } });
  const saveList = useAction((l: { id: string; body: object }) => api.put(`/api/cinema/lists/${l.id}`, l.body), { success: tr("List saved"), onDone: () => qc.invalidateQueries({ queryKey: ["cinema-lists"] }) });
  const delList = useAction((id: string) => api.del(`/api/cinema/lists/${id}`), { success: tr("List deleted"), onDone: () => { setListSel(null); void qc.invalidateQueries({ queryKey: ["cinema-lists"] }); } });
  const lastSave = useRef(0);
  usePlaceRequests("media", (p) => { setDetail(null); setSearch(""); setPlace(p); });

  const d = lib.data;
  const allItems = useMemo(() => d?.items ?? [], [d]);
  const prof = profiles.data?.find((p) => p.id === profileId);
  const items = useMemo(() => (prof && (prof.maxAge ?? 0) > 0 ? allItems.filter((i) => i.rated && (i.age ?? 0) <= prof.maxAge!) : allItems), [allItems, prof]);
  const { movies, series } = useMemo(() => group(items), [items]);
  const works = useMemo(() => [...movies, ...series], [movies, series]);
  const colls = useMemo(() => collections(movies), [movies]);
  const shareList = useMemo(() => (shares.data ?? []).map((s) => ({ name: s.name, path: s.path })), [shares.data]);
  const libraries = useMemo(() => {
    const m = new Map<string, Work[]>();
    for (const w of works) {
      const name = libraryOf(w.items[0].path, shareList) || tr("Other folders");
      m.set(name, [...(m.get(name) ?? []), w]);
    }
    return [...m.entries()].sort((a, b) => a[0].localeCompare(b[0]));
  }, [works, shareList]);
  const unmatched = d?.keySet ? movies.filter((w) => !w.tmdbId) : [];
  // Favourites (0.24): kept per account on the NAS, shared with Photos.
  const fav = useFavorites();
  const favWorks = useMemo(() => works.filter((w) => isFavWork(w, fav.set)), [works, fav.set]);
  const cw = continueWatching(items, d?.positions);
  const positions = d?.positions;

  const open = (w: Work) => { setDetail(w); };
  const go = (p: string) => {
    if (p === "settings") { setSettingsOpen(true); return; }
    setDetail(null); setSearch(""); setPlace(p);
  };
  const resume = (w: Work): Play => {
    if (w.kind === "episode") return nextEpisode(w, positions);
    const p = positions?.[w.items[0].path];
    return { item: w.items[0], start: p && p.dur && p.at < p.dur - 30 ? p.at : 0 };
  };

  const items_: ShellItem[] = [
    { id: "home", label: tr("Home"), icon: <LayoutGrid size={16} /> },
    { id: "continue", label: tr("Continue watching"), icon: <Clock size={16} /> },
    { id: "lists", label: tr("Watch lists"), icon: <ListPlus size={16} /> },
    { id: "favorites", label: tr("Favourites"), icon: <Heart size={16} /> },
    { id: "collections", label: tr("Collections"), icon: <Library size={16} /> },
    ...libraries.map(([name]) => ({ id: "lib:" + name, label: name, icon: <Folder size={16} />, group: tr("Libraries") })),
    { id: "movies", label: tr("Movies"), icon: <Film size={16} />, group: tr("Categories") },
    { id: "series", label: tr("Series"), icon: <Tv size={16} />, group: tr("Categories") },
    ...(unmatched.length ? [{ id: "others", label: tr("Not identified"), icon: <HelpCircle size={16} />, group: tr("Categories") }] : []),
    { id: "cast", label: tr("TVs and speakers"), icon: <CastIcon size={16} />, bottom: true },
    ...(admin ? [
      { id: "tv", label: tr("TV (HDMI)"), icon: <MonitorPlay size={16} />, bottom: true },
      { id: "dlna", label: tr("DLNA server"), icon: <Radio size={16} />, bottom: true },
      ...(simple ? [] : [{ id: "servers", label: tr("Jellyfin and Plex"), icon: <Clapperboard size={16} />, bottom: true }]),
      { id: "settings", label: tr("Settings"), icon: <Settings size={16} />, bottom: true },
    ] : []),
  ];

  const grid = (title: string, list: Work[], empty: ReactNode) => (
    <WorkGrid title={title} works={list} positions={positions} onOpen={open} empty={empty} favs={fav.set} onFav={(w, on) => fav.toggle(w.items.map((i) => i.path), on)} />
  );

  let body: ReactNode;
  if (!d) body = <><ErrorBox error={lib.error} />{!lib.error && <Spinner />}</>;
  else if (detail) {
    body = <DetailPage w={detail} positions={positions} fav={isFavWork(detail, fav.set)} favReady={fav.loaded} onFav={(on) => fav.toggle(detail.items.map((i) => i.path), on)} remote={!!d.remote} lists={lists.data ?? []} back={() => setDetail(null)} onPlay={setPlay} onOpen={open}
      onAddToList={(l, path) => saveList.mutate({ id: l.id, body: { items: [...l.items.map((i) => i.path), path] } })} onTv={(path) => playOnTv.mutate(path)} tvError={playOnTv.error} />;
  } else if (search.trim()) {
    const found = works.filter((w) => matches(w, search.trim()));
    body = grid(tr("Search results"), found, <Empty icon={<Clapperboard size={22} />} title={tr("Nothing found.")} />);
  } else if (!items.length && ["home", "continue", "collections", "movies", "series", "favorites"].includes(place)) {
    body = (
      <Empty icon={<Clapperboard size={22} />} title={tr("No video yet")}
        text={admin ? tr("No video yet. Films uploaded in Files appear here within a minute; for videos copied from a computer, press \"Scan the library\".") : tr("No video found on the shares: add videos to a shared folder, then scan.")}
        action={admin ? <Button variant="primary" icon={<RefreshCw size={15} />} loading={scan.isPending || d.running} onClick={() => scan.mutate()}>{tr("Scan the library")}</Button> : undefined} />
    );
  } else if (place === "home") {
    body = (
      <Home works={works} favWorks={favWorks} cw={cw} colls={colls} libraries={libraries} lists={lists.data ?? []} positions={positions} keySet={d.keySet} admin={admin}
        onOpen={open} onPlay={(w) => setPlay(resume(w))} onResume={setPlay} go={go} openList={setListSel} newList={() => setNewList("")} setup={() => setSettingsOpen(true)} />
    );
  } else if (place === "continue") {
    body = (
      <>
        <ShellHeading title={tr("Continue watching")} />
        {!cw.length ? <Empty icon={<Clock size={22} />} title={tr("Nothing started")} text={tr("The films and episodes you stop before the end are found here, on every device.")} /> : (
          <div className="grid grid-cols-[repeat(auto-fill,minmax(220px,1fr))] gap-4">
            {cw.map(({ item, pos }) => <ResumeCard key={item.path} item={item} pos={pos} onClick={() => setPlay({ item, start: pos.at })} />)}
          </div>
        )}
      </>
    );
  } else if (place === "favorites") {
    body = grid(tr("Favourites"), favWorks, <Empty icon={<Heart size={22} />} title={tr("No favourites yet")} text={tr("Click the heart on the page of a film or a series (or right-click its poster) to find it here, on every device.")} />);
  } else if (place === "lists") {
    body = <ListsPage lists={lists.data ?? []} open={setListSel} create={() => setNewList("")} />;
  } else if (place === "collections") {
    body = grid(tr("Collections"), colls, <Empty icon={<Library size={22} />} title={tr("No collection yet")} text={tr("Films of a same saga are grouped here once their posters are found (TMDB).")} />);
  } else if (place === "movies") body = grid(tr("Movies"), movies, <Empty icon={<Film size={22} />} title={tr("No film")} />);
  else if (place === "series") body = grid(tr("Series"), series, <Empty icon={<Tv size={22} />} title={tr("No series")} />);
  else if (place === "others") body = grid(tr("Not identified"), unmatched, <Empty icon={<HelpCircle size={22} />} title={tr("Every video was identified")} />);
  else if (place.startsWith("lib:")) {
    const name = place.slice(4);
    body = grid(name, libraries.find(([n]) => n === name)?.[1] ?? [], <Empty icon={<Folder size={22} />} title={tr("No video in this folder")} />);
  } else if (place === "cast") body = <CastPage />;
  else if (place === "tv" && admin) body = <TVPage />;
  else if (place === "dlna" && admin) body = <DLNAPage />;
  else if (place === "servers" && admin) body = <MediaServersPage />;
  else body = null;

  const modalOpen = !!(play || listSel || newList !== null || settingsOpen || tvRemote);
  return (
    <TmdbOn.Provider value={!!d?.keySet}>
      <MediaShell title={tr("Videos")} label={tr("Places of the videos")} items={items_} value={detail || search.trim() ? "" : place} onChange={go}
        search={{ value: search, onChange: (v) => { setSearch(v); setDetail(null); }, placeholder: tr("Search a title…") }}
        actions={<>
          {!!profiles.data?.length && (
            <Select value={profileId ?? ""} onChange={(e) => setProfileId(e.target.value || null)} className="!h-9 w-40 text-[12.5px]" aria-label={tr("Family profiles")}>
              <option value="">{tr("All content")}</option>
              {profiles.data.map((p) => <option key={p.id} value={p.id}>{p.name}{p.maxAge ? ` (${ageLabel(p.maxAge)})` : ""}</option>)}
            </Select>
          )}
          {!!d?.maxAge && <Badge>{tr("Age limit: {0}", ageLabel(d.maxAge))}</Badge>}
          {d?.remote && <IconButton title={tr("TV remote")} onClick={() => setTvRemote(true)}><Tv size={17} /></IconButton>}
          {admin && <IconButton title={d?.running ? tr("Scanning…") : tr("Scan the library")} disabled={d?.running || scan.isPending} onClick={() => scan.mutate()}><RefreshCw size={17} className={cx((d?.running || scan.isPending) && "animate-spin")} /></IconButton>}
        </>}>
        <ErrorBox error={scan.error || saveList.error} />
        <div data-videos-place={detail ? "detail" : place}>{body}</div>
        {d && !detail && place === "home" && (
          <p className="mt-8 text-[12px] text-muted">
            {tr("Scanned {0} videos", d.scanned)}{d.checked && ` · ${tr("Last scan {0}", ago(d.checked))}`}{admin && ` · ${tr("Videos added from Files are picked up within a minute.")}`}
          </p>
        )}
      </MediaShell>

      <TvRemoteModal open={tvRemote} onClose={() => setTvRemote(false)} />
      {admin && <VideoSettings open={settingsOpen} onClose={() => setSettingsOpen(false)} keySet={!!d?.keySet} onDeleted={(id) => { if (profileId === id) setProfileId(null); }} />}
      <Screensaver items={allItems} disabled={modalOpen} />

      <Modal open={newList !== null} onClose={() => setNewList(null)} title={tr("New list")} footer={<><Button onClick={() => setNewList(null)}>{tr("Cancel")}</Button><Button variant="primary" loading={mkList.isPending} disabled={!(newList ?? "").trim()} onClick={() => mkList.mutate()}>{tr("Add")}</Button></>}>
        <Field label={tr("List name")}><Input value={newList ?? ""} onChange={(e) => setNewList(e.target.value)} placeholder={tr("Weekend")} /></Field>
        <ErrorBox error={mkList.error} />
      </Modal>
      <ListModal list={listSel} items={items} onClose={() => setListSel(null)} onSave={(id, body) => saveList.mutate({ id, body })} onDelete={(id) => delList.mutate(id)} onPlay={(i) => setPlay({ item: i, start: 0 })} saving={saveList.isPending} error={saveList.error || delList.error} />

      <Modal open={!!play} wide="xl" onClose={() => setPlay(null)} title={play ? `${play.item.title}${play.item.kind === "episode" ? ` · ${epLabel(play.item)}` : ""}` : ""}>
        {play && <CinemaPlayer key={play.item.path} item={play.item} start={play.start} admin={admin}
          actions={d?.remote ? <Button size="sm" variant="ghost" icon={<Tv size={14} />} loading={playOnTv.isPending} onClick={() => playOnTv.mutate(play.item.path)}>{tr("Play on the TV")}</Button> : undefined}
          onTime={(at, duration) => {
            const now = Date.now();
            if (now - lastSave.current > 5000) {
              lastSave.current = now;
              api.put("/api/cinema/position", { path: play.item.path, at: Math.floor(at), duration }).catch(() => {});
            }
          }}
          onEnded={(duration) => {
            api.put("/api/cinema/position", { path: play.item.path, at: duration, duration }).catch(() => {});
            void qc.invalidateQueries({ queryKey: ["cinema"] });
          }} />}
      </Modal>
    </TmdbOn.Provider>
  );
}

/* ---------- Home ---------- */

function Home({ works, favWorks, cw, colls, libraries, lists, positions, keySet, admin, onOpen, onPlay, onResume, go, openList, newList, setup }: {
  works: Work[]; favWorks: Work[]; cw: { item: CinemaItem; pos: Position }[]; colls: Work[]; libraries: [string, Work[]][]; lists: WatchList[]; positions?: Record<string, Position>;
  keySet: boolean; admin: boolean; onOpen: (w: Work) => void; onPlay: (w: Work) => void; onResume: (p: Play) => void; go: (p: string) => void;
  openList: (l: WatchList) => void; newList: () => void; setup: () => void;
}) {
  const recent = [...works].sort((a, b) => addedAt(b) - addedAt(a)).slice(0, 14);
  const top = works.filter((w) => (w.rating ?? 0) >= 7.5).sort((a, b) => (b.rating ?? 0) - (a.rating ?? 0)).slice(0, 14);
  const hero = featured(works);
  const tile = (w: Work) => <div key={workKey(w)} className="w-36 shrink-0 snap-start sm:w-40"><PosterCard w={w} onClick={() => onOpen(w)} /></div>;
  return (
    <div>
      {admin && !keySet && (
        <div className="mb-4 flex flex-wrap items-center gap-3 rounded-[var(--radius-card)] bg-accent-soft px-4 py-3">
          <Sparkles size={18} className="text-accent" />
          <p className="min-w-0 flex-1 text-[13px]">{tr("Shows the poster, the summary, the rating and the cast of your films and series.")}</p>
          <Button size="sm" variant="primary" onClick={setup}>{tr("Set up")}</Button>
        </div>
      )}
      {hero.length > 0 && <Carousel works={hero} positions={positions} onOpen={onOpen} onPlay={onPlay} />}
      <div className={cx(hero.length > 0 && "mt-7")}>
        {cw.length > 0 && (
          <ShelfRow title={tr("Continue watching")} onMore={() => go("continue")} moreLabel={tr("See all")}>
            {cw.map(({ item, pos }) => <div key={item.path} className="w-60 shrink-0 snap-start"><ResumeCard item={item} pos={pos} onClick={() => onResume({ item, start: pos.at })} /></div>)}
          </ShelfRow>
        )}
        {favWorks.length > 0 && <ShelfRow title={tr("Favourites")} onMore={() => go("favorites")} moreLabel={tr("See all")}>{favWorks.slice(0, 14).map(tile)}</ShelfRow>}
        <ShelfRow title={tr("Recently added")} onMore={() => go("movies")} moreLabel={tr("See all")}>{recent.map(tile)}</ShelfRow>
        {libraries.length > 1 && (
          <ShelfRow title={tr("Libraries")}>
            {libraries.map(([name, ws]) => (
              <button key={name} type="button" onClick={() => go("lib:" + name)} className="group w-56 shrink-0 snap-start text-left">
                <div className="grid aspect-video grid-cols-4 gap-0.5 overflow-hidden rounded-[var(--radius-card)] bg-panel-2">
                  {ws.filter((w) => w.tmdbId).slice(0, 4).map((w) => <Poster key={workKey(w)} w={w} className="h-full w-full object-cover transition group-hover:scale-105" />)}
                </div>
                <div className="mt-1.5 truncate text-[13px] font-medium group-hover:text-accent">{name}</div>
                <div className="text-[11.5px] text-muted">{trn(ws.length, "{0} title", "{0} titles")}</div>
              </button>
            ))}
          </ShelfRow>
        )}
        {colls.length > 0 && <ShelfRow title={tr("Collections")} onMore={() => go("collections")} moreLabel={tr("See all")}>{colls.map(tile)}</ShelfRow>}
        {top.length > 0 && <ShelfRow title={tr("Top rated")}>{top.map(tile)}</ShelfRow>}
        <section className="mt-7">
          <div className="mb-2.5 flex items-center justify-between gap-3">
            <h3 className="text-[14.5px] font-semibold">{tr("Watch together")}</h3>
            <Button size="sm" variant="ghost" icon={<ListPlus size={14} />} onClick={newList}>{tr("New list")}</Button>
          </div>
          {!lists.length ? <p className="text-[12.5px] text-muted">{tr("No list yet: create one and share it with other accounts.")}</p> : (
            <div className="flex flex-wrap gap-2">{lists.map((l) => <ListChip key={l.id} l={l} onClick={() => openList(l)} />)}</div>
          )}
        </section>
      </div>
    </div>
  );
}

/** The big pictures at the top of the home page: the newest titles, one
 *  after the other (every 8 seconds, paused on hover). */
function Carousel({ works, positions, onOpen, onPlay }: { works: Work[]; positions?: Record<string, Position>; onOpen: (w: Work) => void; onPlay: (w: Work) => void }) {
  const [i, setI] = useState(0);
  const [hold, setHold] = useState(false);
  const n = works.length;
  useEffect(() => {
    if (hold || n < 2 || window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    const t = setInterval(() => setI((x) => (x + 1) % n), 8000);
    return () => clearInterval(t);
  }, [hold, n]);
  const w = works[Math.min(i, n - 1)];
  const started = w.items.some((it) => positions?.[it.path]);
  return (
    <section aria-roledescription="carousel" aria-label={tr("Newest titles")} onMouseEnter={() => setHold(true)} onMouseLeave={() => setHold(false)}
      className="relative overflow-hidden rounded-[var(--radius-card)] bg-black text-white shadow-[var(--shadow)]" data-videos-carousel>
      <Poster key={workKey(w) + ":bg"} w={w} className="absolute inset-0 h-full w-full scale-110 object-cover opacity-60 blur-2xl" />
      <div className="absolute inset-0 bg-gradient-to-r from-black/85 via-black/55 to-black/10" />
      <div className="relative flex min-h-[230px] items-end gap-5 p-5 sm:min-h-[300px] sm:p-7">
        <button type="button" onClick={() => onOpen(w)} className="hidden shrink-0 overflow-hidden rounded-[var(--radius-ctl)] shadow-2xl sm:block" aria-label={w.title}>
          <Poster w={w} className="aspect-[2/3] w-36 object-cover md:w-44" />
        </button>
        <div className="min-w-0 max-w-xl flex-1">
          <h2 className="text-2xl font-semibold leading-tight sm:text-3xl">{w.title}</h2>
          <div className="mt-1.5 flex flex-wrap items-center gap-2 text-[12.5px] text-white/80">
            {w.year ? <span>{w.year}</span> : null}
            {w.rating ? <span className="flex items-center gap-0.5"><Star size={12} className="text-amber-300" />{num(w.rating, 1)}</span> : null}
            {w.runtime ? <span>{tr("{0} min", w.runtime)}</span> : null}
            {w.kind === "episode" && <span>{trn(w.items.length, "{0} episode", "{0} episodes")}</span>}
            {(w.genres ?? []).slice(0, 3).map((g) => <span key={g} className="rounded-full bg-white/15 px-2 py-0.5">{g}</span>)}
          </div>
          {w.overview && <p className="mt-2 line-clamp-3 text-[13px] text-white/85">{w.overview}</p>}
          <div className="mt-4 flex flex-wrap gap-2">
            <Button variant="primary" icon={<Play size={15} />} onClick={() => onPlay(w)}>{started ? tr("Resume") : tr("Play")}</Button>
            <Button icon={<Info size={15} />} onClick={() => onOpen(w)} className="!border-white/20 !bg-white/15 !text-white hover:!bg-white/25">{tr("More info")}</Button>
          </div>
        </div>
      </div>
      {n > 1 && (
        <>
          <button type="button" className="absolute left-2 top-1/2 hidden -translate-y-1/2 rounded-full bg-black/40 p-1.5 hover:bg-black/60 sm:block" onClick={() => setI((i - 1 + n) % n)} aria-label={tr("Previous")}><ChevronLeft size={18} /></button>
          <button type="button" className="absolute right-2 top-1/2 hidden -translate-y-1/2 rounded-full bg-black/40 p-1.5 hover:bg-black/60 sm:block" onClick={() => setI((i + 1) % n)} aria-label={tr("Next")}><ChevronRight size={18} /></button>
          <div className="absolute bottom-3 right-4 flex gap-1.5">
            {works.map((x, k) => <button key={workKey(x)} type="button" onClick={() => setI(k)} aria-label={x.title} aria-current={k === i ? "true" : undefined} className={cx("h-1.5 rounded-full transition-all", k === i ? "w-5 bg-white" : "w-1.5 bg-white/50")} />)}
          </div>
        </>
      )}
    </section>
  );
}

function ResumeCard({ item, pos, onClick }: { item: CinemaItem; pos: Position; onClick: () => void }) {
  const pct = percent(pos);
  return (
    <button type="button" onClick={onClick} className="group w-full text-left">
      <div className="relative aspect-video overflow-hidden rounded-[var(--radius-card)] bg-panel-2">
        <Poster w={{ ...item, items: [item] }} className="h-full w-full object-cover transition duration-300 group-hover:scale-105" />
        <span className="absolute inset-0 flex items-center justify-center bg-black/30 opacity-0 transition group-hover:opacity-100"><Play size={28} className="text-white" /></span>
        <span className="absolute inset-x-0 bottom-0 h-1 bg-black/40"><span className="block h-full bg-accent" style={{ width: `${pct}%` }} /></span>
      </div>
      <div className="mt-1.5 truncate text-[13px] font-medium group-hover:text-accent">{item.title}{item.kind === "episode" ? ` · ${epLabel(item)}` : ""}</div>
      <div className="text-[11.5px] text-muted">{tr("Resume")} · {pct}%</div>
    </button>
  );
}

function ListChip({ l, onClick }: { l: WatchList; onClick: () => void }) {
  return (
    <button type="button" onClick={onClick} className="flex items-center gap-2 rounded-[var(--radius-ctl)] bg-field px-3 py-2 text-[12.5px] hover:bg-field-hover">
      <span className="font-medium">{l.name}</span>
      <Badge>{trn(l.items.length, "{0} video", "{0} videos")}</Badge>
      {!!l.with?.length && <span className="text-muted" title={tr("Shared with {0}", l.with.join(", "))}><Users size={13} /></span>}
      {!l.mine && <Badge tone="accent">{l.owner}</Badge>}
    </button>
  );
}

function ListsPage({ lists, open, create }: { lists: WatchList[]; open: (l: WatchList) => void; create: () => void }) {
  return (
    <>
      <ShellHeading title={tr("Watch lists")} sub={tr("Lists of films and episodes to watch, yours and the ones shared with you.")} actions={<Button variant="primary" icon={<ListPlus size={15} />} onClick={create}>{tr("New list")}</Button>} />
      {!lists.length ? <Empty icon={<ListPlus size={22} />} title={tr("No list yet")} text={tr("No list yet: create one and share it with other accounts.")} /> : (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(220px,1fr))] gap-4">
          {lists.map((l) => (
            <button key={l.id} type="button" onClick={() => open(l)} className="group text-left">
              <div className="grid aspect-video grid-cols-3 gap-0.5 overflow-hidden rounded-[var(--radius-card)] bg-panel-2">
                {l.items.slice(0, 3).map((i) => <Poster key={i.path} w={{ ...i, items: [i] }} className="h-full w-full object-cover" />)}
              </div>
              <div className="mt-1.5 truncate text-[13px] font-medium group-hover:text-accent">{l.name}</div>
              <div className="text-[11.5px] text-muted">{[trn(l.items.length, "{0} video", "{0} videos"), l.mine ? (l.with?.length ? tr("Shared with {0}", l.with.join(", ")) : "") : l.owner].filter(Boolean).join(" · ")}</div>
            </button>
          ))}
        </div>
      )}
    </>
  );
}

/* ---------- A library page: filters, sort, cards or list ---------- */

function WorkGrid({ title, works, positions, onOpen, empty, favs, onFav }: {
  title: string; works: Work[]; positions?: Record<string, Position>; onOpen: (w: Work) => void; empty: ReactNode;
  favs: ReadonlySet<string>; onFav: (w: Work, on: boolean) => void;
}) {
  // The right-click menu of a title: open it, add it to (or remove it from) the favourites.
  const [menu, setMenu] = useState<{ x: number; y: number; w: Work } | null>(null);
  const ctx = (w: Work) => (e: React.MouseEvent) => { e.preventDefault(); setMenu({ ...menuPoint(e), w }); };
  const heart = (w: Work) => isFavWork(w, favs) && <span className="pointer-events-none absolute top-2 right-2 rounded-full bg-black/50 p-1 text-danger" aria-label={tr("Favourite")} data-fav="on"><Heart size={13} fill="currentColor" /></span>;
  const [f, setF] = useState<Filter>({ sort: "added" });
  const [view, setView] = useState<"cards" | "list">(() => (localStorage.getItem("strata-videos-view") === "list" ? "list" : "cards"));
  useEffect(() => { try { localStorage.setItem("strata-videos-view", view); } catch { /* private mode */ } }, [view]);
  const genres = genresOf(works);
  const decades = decadesOf(works);
  const shown = applyFilter(works, f, positions);
  return (
    <>
      <ShellHeading title={title} sub={trn(shown.length, "{0} title", "{0} titles")} />
      {works.length > 0 && (
        <div className="mb-4 flex flex-wrap items-center gap-2" data-videos-filters>
          {genres.length > 0 && (
            <Select value={f.genre ?? ""} onChange={(e) => setF({ ...f, genre: e.target.value || undefined })} className="!h-9 w-40 text-[12.5px]" aria-label={tr("Genre")}>
              <option value="">{tr("All genres")}</option>
              {genres.map((g) => <option key={g} value={g}>{g}</option>)}
            </Select>
          )}
          {decades.length > 1 && (
            <Select value={f.decade ?? ""} onChange={(e) => setF({ ...f, decade: +e.target.value || undefined })} className="!h-9 w-36 text-[12.5px]" aria-label={tr("Year")}>
              <option value="">{tr("All years")}</option>
              {decades.map((y) => <option key={y} value={y}>{tr("{0}s", y)}</option>)}
            </Select>
          )}
          <Select value={f.watched ?? ""} onChange={(e) => setF({ ...f, watched: (e.target.value || undefined) as Filter["watched"] })} className="!h-9 w-40 text-[12.5px]" aria-label={tr("Progress")}>
            <option value="">{tr("Watched or not")}</option>
            <option value="unwatched">{tr("Not started")}</option>
            <option value="started">{tr("Started")}</option>
          </Select>
          <Select value={f.sort} onChange={(e) => setF({ ...f, sort: e.target.value as Filter["sort"] })} className="!h-9 w-44 text-[12.5px]" aria-label={tr("Sort by")}>
            <option value="added">{tr("Recently added")}</option>
            <option value="name">{tr("Name")}</option>
            <option value="year">{tr("Release year")}</option>
            <option value="rating">{tr("Rating")}</option>
          </Select>
          <div className="ml-auto flex gap-0.5">
            <IconButton title={tr("Cards")} className={cx(view === "cards" && "text-accent")} aria-pressed={view === "cards"} onClick={() => setView("cards")}><LayoutGrid size={16} /></IconButton>
            <IconButton title={tr("List")} className={cx(view === "list" && "text-accent")} aria-pressed={view === "list"} onClick={() => setView("list")}><List size={16} /></IconButton>
          </div>
        </div>
      )}
      {!shown.length ? (works.length ? <Empty icon={<Clapperboard size={22} />} title={tr("Nothing matches these filters")} /> : empty) : view === "cards" ? (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(140px,1fr))] gap-3 sm:grid-cols-[repeat(auto-fill,minmax(160px,1fr))]" data-videos-grid>
          {shown.map((w) => <div key={workKey(w)} onContextMenu={ctx(w)} className="contents"><PosterCard w={w} onClick={() => onOpen(w)} overlay={heart(w)} /></div>)}
        </div>
      ) : (
        <div className="divide-y divide-line overflow-hidden rounded-[var(--radius-card)] border border-line bg-panel" data-videos-list>
          {shown.map((w) => (
            <button key={workKey(w)} type="button" onClick={() => onOpen(w)} onContextMenu={ctx(w)} className="flex w-full items-center gap-3 px-3 py-2 text-left hover:bg-panel-2">
              <Poster w={w} className="h-14 w-10 shrink-0 rounded object-cover" />
              <div className="min-w-0 flex-1">
                <div className="truncate text-[13.5px] font-medium">{w.title}</div>
                <div className="truncate text-[11.5px] text-muted">{[w.year, (w.genres ?? []).slice(0, 3).join(", "), w.kind === "episode" ? trn(w.items.length, "{0} episode", "{0} episodes") : w.kind === "collection" ? trn(w.items.length, "{0} film", "{0} films") : w.runtime ? tr("{0} min", w.runtime) : ""].filter(Boolean).join(" · ")}</div>
              </div>
              {isFavWork(w, favs) && <Heart size={13} className="shrink-0 text-danger" fill="currentColor" aria-label={tr("Favourite")} />}
              {w.rating ? <span className="flex items-center gap-0.5 text-[12px] text-warn"><Star size={12} />{num(w.rating, 1)}</span> : null}
            </button>
          ))}
        </div>
      )}
      {menu && (
        <ContextMenu x={menu.x} y={menu.y} label={menu.w.title} onClose={() => setMenu(null)}>
          <MenuItem icon={<Expand size={15} />} onClick={() => { setMenu(null); onOpen(menu.w); }}>{tr("Open")}</MenuItem>
          {isFavWork(menu.w, favs)
            ? <MenuItem icon={<Heart size={15} fill="currentColor" />} onClick={() => { setMenu(null); onFav(menu.w, false); }}>{tr("Remove from favourites")}</MenuItem>
            : <MenuItem icon={<Heart size={15} />} onClick={() => { setMenu(null); onFav(menu.w, true); }}>{tr("Add to favourites")}</MenuItem>}
        </ContextMenu>
      )}
    </>
  );
}

/* ---------- The page of a title ---------- */

function DetailPage({ w, positions, fav, favReady, onFav, remote, lists, back, onPlay, onOpen, onAddToList, onTv, tvError }: {
  w: Work; positions?: Record<string, Position>; fav: boolean; favReady: boolean; onFav: (on: boolean) => void; remote: boolean; lists: WatchList[]; back: () => void; onPlay: (p: Play) => void; onOpen: (w: Work) => void;
  onAddToList: (l: WatchList, path: string) => void; onTv: (path: string) => void; tvError: unknown;
}) {
  const [season, setSeason] = useState<string>("");
  const [listId, setListId] = useState("");
  const isSeries = w.kind === "episode";
  const isColl = w.kind === "collection";
  const first = w.items[0];
  const resume = isSeries ? nextEpisode(w, positions) : (() => { const p = positions?.[first.path]; return { item: first, start: p && p.dur && p.at < p.dur - 30 ? p.at : 0 }; })();
  const ss = isSeries ? seasons(w.items) : [];
  const cur = ss.find((s) => String(s.season) === season) ?? ss.find((s) => s.items.includes(resume.item)) ?? ss[0];
  const editable = lists.filter((l) => l.mine || l.with?.length);
  return (
    <div data-videos-detail>
      <button type="button" className="mb-3 inline-flex items-center gap-1 text-[12.5px] text-muted hover:text-fg" onClick={back}><ArrowLeft size={14} />{tr("Back")}</button>
      <section className="relative overflow-hidden rounded-[var(--radius-card)] bg-black text-white shadow-[var(--shadow)]">
        <Poster w={w} className="absolute inset-0 h-full w-full scale-110 object-cover opacity-50 blur-2xl" />
        <div className="absolute inset-0 bg-gradient-to-r from-black/85 via-black/60 to-black/30" />
        <div className="relative flex flex-col gap-5 p-5 sm:flex-row sm:p-7">
          <Poster w={w} className="aspect-[2/3] w-32 shrink-0 rounded-[var(--radius-ctl)] object-cover shadow-2xl sm:w-48" />
          <div className="min-w-0 flex-1">
            <h2 className="text-2xl font-semibold leading-tight sm:text-3xl">{w.title}</h2>
            <div className="mt-2 flex flex-wrap items-center gap-2 text-[12.5px] text-white/80">
              {w.year ? <span>{w.year}</span> : null}
              {w.rating ? <span className="flex items-center gap-0.5"><Star size={12} className="text-amber-300" />{num(w.rating, 1)}</span> : null}
              {w.runtime && !isSeries && !isColl ? <span>{tr("{0} min", w.runtime)}</span> : null}
              {isSeries && <span>{trn(ss.length, "{0} season", "{0} seasons")} · {trn(w.items.length, "{0} episode", "{0} episodes")}</span>}
              {isColl && <span>{trn(w.items.length, "{0} film", "{0} films")}</span>}
              {(w.genres ?? []).map((g) => <span key={g} className="rounded-full bg-white/15 px-2 py-0.5">{g}</span>)}
            </div>
            {w.overview && <p className="mt-3 max-w-3xl text-[13.5px] text-white/90">{w.overview}</p>}
            {!!w.cast?.length && <p className="mt-2 text-[12.5px] text-white/70">{tr("Cast")}: {w.cast.join(", ")}</p>}
            {!isColl && (
              <div className="mt-4 flex flex-wrap items-center gap-2">
                <Button variant="primary" icon={<Play size={15} />} onClick={() => onPlay(resume)}>
                  {resume.start > 0 ? (isSeries ? tr("Resume {0}", epLabel(resume.item)) : tr("Resume")) : isSeries ? tr("Play {0}", epLabel(resume.item)) : tr("Play")}
                </Button>
                {resume.start > 0 && <Button icon={<RotateCcw size={15} />} className="!border-white/20 !bg-white/15 !text-white hover:!bg-white/25" onClick={() => onPlay({ item: resume.item, start: 0 })}>{tr("From the start")}</Button>}
                {remote && <Button icon={<Tv size={15} />} className="!border-white/20 !bg-white/15 !text-white hover:!bg-white/25" onClick={() => onTv(resume.item.path)}>{tr("Play on the TV")}</Button>}
                <CastButton path={resume.item.path} name={resume.item.path.split("/").pop() ?? w.title} dark />
                <HeartButton dark on={fav} disabled={!favReady} onClick={() => onFav(!fav)} className="!border !border-white/20 bg-white/15 text-white" />
              </div>
            )}
          </div>
        </div>
      </section>
      <ErrorBox error={tvError} />

      {isSeries && cur && (
        <section className="mt-6">
          {ss.length > 1 && <Tabs tabs={ss.map((s) => ({ id: String(s.season), label: s.season ? tr("Season {0}", s.season) : tr("Extras") }))} value={String(cur.season)} onChange={setSeason} />}
          <div className="divide-y divide-line overflow-hidden rounded-[var(--radius-card)] border border-line bg-panel" data-videos-episodes>
            {cur.items.map((e) => {
              const p = positions?.[e.path];
              const pct = p ? percent(p) : 0;
              return (
                <div key={e.path} className="flex items-center gap-3 px-3 py-2.5">
                  <button type="button" className="flex min-w-0 flex-1 items-center gap-3 text-left" onClick={() => onPlay({ item: e, start: p && p.dur && p.at < p.dur - 30 ? p.at : 0 })}>
                    <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-field text-muted"><Play size={14} /></span>
                    <span className="min-w-0">
                      <span className="mono block text-[13px] font-medium">{epLabel(e)}</span>
                      {pct > 0 && <span className="mt-1 block h-1 w-32 overflow-hidden rounded-full bg-field"><span className="block h-full bg-accent" style={{ width: `${pct}%` }} /></span>}
                    </span>
                  </button>
                  <span className="hidden text-[11.5px] text-muted sm:inline">{bytes(e.size)}</span>
                  {remote && <IconButton title={tr("Play on the TV")} onClick={() => onTv(e.path)}><Tv size={15} /></IconButton>}
                  <CastButton path={e.path} name={e.path.split("/").pop() ?? e.title} />
                </div>
              );
            })}
          </div>
        </section>
      )}

      {isColl && (
        <section className="mt-6">
          <div className="grid grid-cols-[repeat(auto-fill,minmax(140px,1fr))] gap-3 sm:grid-cols-[repeat(auto-fill,minmax(160px,1fr))]">
            {w.items.map((i) => { const m: Work = { ...i, items: [i] }; return <PosterCard key={i.path} w={m} onClick={() => onOpen(m)} />; })}
          </div>
        </section>
      )}

      {!isColl && editable.length > 0 && (
        <div className="mt-5 flex flex-wrap items-center gap-2">
          <Select value={listId} onChange={(e) => setListId(e.target.value)} className="!h-9 w-56 text-[12.5px]" aria-label={tr("Add to a list")}>
            <option value="">{tr("Add to a list…")}</option>
            {editable.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
          </Select>
          <Button size="sm" icon={<ListPlus size={14} />} disabled={!listId} onClick={() => { const l = lists.find((x) => x.id === listId); if (l) { onAddToList(l, resume.item.path); setListId(""); } }}>{tr("Add")}</Button>
        </div>
      )}

      {!isColl && (
        <Details label={tr("Files")} className="mt-5">
          <div className="space-y-1 text-[12.5px]">
            {w.items.map((i) => (
              <div key={i.path} className="flex flex-wrap items-center gap-2">
                <span className="mono min-w-0 flex-1 break-all text-muted">{i.path}</span>
                <span className="text-muted">{bytes(i.size)}</span>
              </div>
            ))}
          </div>
        </Details>
      )}
    </div>
  );
}
