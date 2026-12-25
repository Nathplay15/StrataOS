// The Music app: the family music library (api/h_music.go). Albums with
// their covers, artists, songs, playlists and favourites of each account;
// a player at the bottom of the page (queue, shuffle, repeat, the phone's
// lock-screen controls), and playback on a TV or a speaker of the home
// (casting), or on the multi-room speakers (OwnTone, its "Speakers" page).
// 0.23 layout: a side menu (albums, artists, genres, folders, songs,
// playlists, favourites, the speakers and the settings at the bottom). Every
// account only sees the songs of the shared folders it may read.
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowDown, ArrowLeft, ArrowUp, Disc3, Folder, Heart, ListMusic, ListPlus, Mic2, Music as MusicIcon, Pencil, Play, Plus, RefreshCcw,
  Search, Settings, Share2, Shuffle, Speaker, Tags, Trash2, Users, X,
} from "lucide-react";
import { api, q as qs } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { cx } from "../lib/format";
import { tr, trn } from "../lib/i18n";
import { clock, current, hoursMinutes, move } from "../lib/music";
import { Cover, MusicPlayerProvider, PlayerBar, useMusicPlayer, type Player, type Track } from "../components/music/MusicPlayer";
import { Badge, Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, Select, Spinner, Switch, useUI } from "../components/ui";
import { MediaShell, ShellHeading, usePlaceRequests, type ShellItem } from "../components/media/MediaShell";
import { SpeakersPage } from "./media/Outputs";

interface Album { id: string; name: string; artist: string; artistId: string; year?: number; tracks: number; duration: number; cover: string }
interface Artist { id: string; name: string; albums: number; tracks: number; cover: string }
interface Genre { name: string; tracks: number; albums: number; cover: string }
interface Dir { path: string; tracks: number; cover: string }
interface Library { albums: Album[]; artists: Artist[]; genres: Genre[]; dirs: Dir[]; count: number; scanning: boolean; folders: string[]; tags: boolean; speakers: boolean; updated?: string; total?: number }
interface Playlist {
  id: string; name: string; description: string; owner: string; mine: boolean; shared: boolean; canEdit: boolean;
  count: number; duration: number; hidden: number; cover: string; updated: string; rev: number;
  share?: { users: string[]; groups: string[]; edit?: boolean }; tracks?: Track[];
}
interface Settings { off: boolean; shares: string[]; folders: string[]; available: string[]; count: number; playlists: number; tags: boolean; toolsInstallable: boolean }

type View =
  | { kind: "albums" } | { kind: "artists" } | { kind: "genres" } | { kind: "folders" } | { kind: "songs" } | { kind: "playlists" } | { kind: "favorites" } | { kind: "speakers" }
  | { kind: "album"; album: Album } | { kind: "artist"; artist: Artist } | { kind: "genre"; genre: Genre } | { kind: "folder"; dir: Dir } | { kind: "playlist"; id: string };
type Tab = "albums" | "artists" | "genres" | "folders" | "songs" | "playlists" | "favorites" | "speakers";
const TABS: Tab[] = ["albums", "artists", "genres", "folders", "songs", "playlists", "favorites", "speakers"];

const unknown = (s: string, fallback: string) => s || fallback;

function length(sec: number): string {
  const [h, m] = hoursMinutes(sec);
  return h ? tr("{0} h {1} min", h, m) : tr("{0} min", m);
}

/* ---------- Songs ---------- */

function TrackList({ tracks, p, numbers, edit }: {
  tracks: Track[]; p: Player; numbers?: boolean;
  edit?: { move: (from: number, to: number) => void; remove: (i: number) => void };
}) {
  const qc = useQueryClient();
  const [adding, setAdding] = useState<Track[] | null>(null);
  const fav = useAction((t: Track) => api.put(`/api/music/favorites/${t.id}`, { on: !t.favorite }));
  const cur = current(p.queue);
  useEffect(() => { if (fav.isSuccess) void qc.invalidateQueries({ queryKey: ["music-tracks"] }); }, [fav.isSuccess, qc]);
  return (
    <>
      <div className="divide-y divide-line/60">
        {tracks.map((t, i) => (
          <div key={t.id + i} className={cx("group flex items-center gap-2 px-1 py-1.5", cur?.id === t.id && "bg-accent/5")}>
            <button className="flex min-w-0 flex-1 items-center gap-3 text-left" onClick={() => p.play(tracks, i, false)} title={tr("Play")}>
              {numbers ? <span className="mono w-7 shrink-0 text-right text-[12px] text-muted">{t.track || i + 1}</span> : <Cover id={t.id} className="h-9 w-9" />}
              <div className="min-w-0 flex-1">
                <div className={cx("truncate text-[13.5px]", cur?.id === t.id && "font-semibold text-accent")}>{unknown(t.title, tr("Untitled"))}</div>
                <div className="truncate text-[11.5px] text-muted">{[t.artist, numbers ? "" : t.album].filter(Boolean).join(" · ")}</div>
              </div>
            </button>
            <span className="mono hidden text-[11.5px] text-muted sm:inline">{clock(t.duration)}</span>
            <IconButton title={t.favorite ? tr("Remove from favourites") : tr("Add to favourites")} className={cx(t.favorite && "text-danger")} onClick={() => fav.mutate(t)}>
              <Heart size={15} fill={t.favorite ? "currentColor" : "none"} />
            </IconButton>
            <IconButton title={tr("Add to a playlist")} onClick={() => setAdding([t])}><ListPlus size={15} /></IconButton>
            {edit && <>
              <IconButton title={tr("Move up")} className="hidden sm:inline-flex" disabled={i === 0} onClick={() => edit.move(i, i - 1)}><ArrowUp size={14} /></IconButton>
              <IconButton title={tr("Move down")} className="hidden sm:inline-flex" disabled={i === tracks.length - 1} onClick={() => edit.move(i, i + 1)}><ArrowDown size={14} /></IconButton>
              <IconButton title={tr("Remove from the playlist")} onClick={() => edit.remove(i)}><X size={15} /></IconButton>
            </>}
          </div>
        ))}
      </div>
      {adding && <AddToPlaylist tracks={adding} onClose={() => setAdding(null)} />}
    </>
  );
}

/** Play, shuffle and "add to a playlist" for a list of songs. */
function ListActions({ tracks, p, children }: { tracks: Track[]; p: Player; children?: ReactNode }) {
  const [adding, setAdding] = useState(false);
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button variant="primary" icon={<Play size={15} />} disabled={!tracks.length} onClick={() => p.play(tracks, 0, false)}>{tr("Play")}</Button>
      <Button icon={<Shuffle size={15} />} disabled={!tracks.length} onClick={() => p.play(tracks, 0, true)}>{tr("Shuffle")}</Button>
      <Button variant="ghost" icon={<ListPlus size={15} />} disabled={!tracks.length} onClick={() => p.add(tracks, false)} title={tr("Add to the queue")}>{tr("Add to the queue")}</Button>
      <Button variant="ghost" icon={<Plus size={15} />} disabled={!tracks.length} onClick={() => setAdding(true)}>{tr("Add to a playlist")}</Button>
      {children}
      {adding && <AddToPlaylist tracks={tracks} onClose={() => setAdding(false)} />}
    </div>
  );
}

function useTracks(params: Record<string, string>, enabled = true) {
  return useQuery({ queryKey: ["music-tracks", params], queryFn: () => api.get<{ tracks: Track[]; more: boolean }>(`/api/music/tracks${qs(params)}`), enabled });
}

/* ---------- Playlists ---------- */

function AddToPlaylist({ tracks, onClose }: { tracks: Track[]; onClose: () => void }) {
  const { toast } = useUI();
  const lists = useQuery({ queryKey: ["music-playlists"], queryFn: () => api.get<{ playlists: Playlist[] }>("/api/music/playlists") });
  const [name, setName] = useState("");
  const ids = tracks.map((t) => t.id);
  const add = useAction((pl: Playlist) => api.put<Playlist>(`/api/music/playlists/${pl.id}`, { add: ids }), { onDone: (pl) => { toast(tr("Added to {0}", pl.name)); onClose(); } });
  const create = useAction(() => api.post<Playlist>("/api/music/playlists", { name, tracks: ids }), { onDone: (pl) => { toast(tr("Playlist {0} created", pl.name)); onClose(); } });
  const editable = (lists.data?.playlists ?? []).filter((x) => x.canEdit);
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><ListPlus size={16} />{trn(tracks.length, "Add {0} song to a playlist", "Add {0} songs to a playlist", tracks.length)}</span>}>
      <div className="space-y-3">
        <ErrorBox error={lists.error || add.error || create.error} />
        {lists.isLoading ? <Spinner /> : editable.map((pl) => (
          <button key={pl.id} className="flex w-full items-center gap-3 rounded-lg border border-line px-3 py-2 text-left hover:bg-panel-2" disabled={add.isPending} onClick={() => add.mutate(pl)}>
            <Cover id={pl.cover} className="h-9 w-9" />
            <span className="min-w-0 flex-1 truncate text-[13.5px] font-medium">{pl.name}</span>
            {!pl.mine && <Badge>{pl.owner}</Badge>}
          </button>
        ))}
        <form className="flex gap-2 pt-1" onSubmit={(e) => { e.preventDefault(); if (name.trim()) create.mutate(); }}>
          <Input value={name} maxLength={120} placeholder={tr("New playlist")} aria-label={tr("New playlist")} onChange={(e) => setName(e.target.value)} />
          <Button type="submit" variant="primary" icon={<Plus size={15} />} disabled={!name.trim()} loading={create.isPending}>{tr("Create")}</Button>
        </form>
      </div>
    </Modal>
  );
}

function ShareModal({ pl, onClose }: { pl: Playlist; onClose: () => void }) {
  const people = useQuery({ queryKey: ["music-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/music/people") });
  const [users, setUsers] = useState<string[]>(pl.share?.users ?? []);
  const [groups, setGroups] = useState<string[]>(pl.share?.groups ?? []);
  const [edit, setEdit] = useState(!!pl.share?.edit);
  const save = useAction(() => api.put(`/api/music/playlists/${pl.id}/share`, { users, groups, edit }), { success: tr("Sharing saved"), onDone: onClose });
  const toggle = (l: string[], setL: (v: string[]) => void, x: string) => setL(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", pl.name)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Choose who can listen to this playlist. Each person only hears the songs of the folders they may open.")}</p>
          <Field label={tr("People")}>
            {people.data?.users.length ? (
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data.users.map((u) => <Checkbox key={u} checked={users.includes(u)} onChange={() => toggle(users, setUsers, u)} label={u} />)}</div>
            ) : <p className="text-[12.5px] text-muted">{tr("No other account on this NAS yet.")}</p>}
          </Field>
          {(people.data?.groups.length ?? 0) > 0 && (
            <Field label={tr("Groups")}>
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data!.groups.map((g) => <Checkbox key={g} checked={groups.includes(g)} onChange={() => toggle(groups, setGroups, g)} label={<span><Users size={12} className="mr-1 inline" />{g}</span>} />)}</div>
            </Field>
          )}
          <Field label={tr("They can")}>
            <Select value={edit ? "edit" : "read"} disabled={none} onChange={(e) => setEdit(e.target.value === "edit")}>
              <option value="read">{tr("Listen only")}</option>
              <option value="edit">{tr("Listen, add and remove songs")}</option>
            </Select>
          </Field>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function RenameModal({ pl, onClose }: { pl: Playlist; onClose: () => void }) {
  const [name, setName] = useState(pl.name);
  const [desc, setDesc] = useState(pl.description);
  const save = useAction(() => api.put(`/api/music/playlists/${pl.id}`, { name, description: desc, rev: pl.rev }), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Pencil size={16} />{tr("Rename the playlist")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!name.trim()} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-3">
        <Field label={tr("Name")}><Input value={name} maxLength={120} onChange={(e) => setName(e.target.value)} /></Field>
        <Field label={tr("Description")}><Input value={desc} maxLength={1000} onChange={(e) => setDesc(e.target.value)} /></Field>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function PlaylistView({ id, p, back }: { id: string; p: Player; back: () => void }) {
  const { confirm } = useUI();
  const { data, error, refetch } = useQuery({ queryKey: ["music-tracks", "playlist", id], queryFn: () => api.get<Playlist>(`/api/music/playlists/${id}`) });
  const [sharing, setSharing] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const save = useAction((tracks: string[]) => api.put(`/api/music/playlists/${id}`, { tracks, rev: data?.rev }), { onDone: () => void refetch() });
  const del = useAction(() => api.del(`/api/music/playlists/${id}`), { success: tr("Playlist deleted"), onDone: back });
  if (!data) return <><ErrorBox error={error} /><Spinner /></>;
  const tracks = data.tracks ?? [];
  const ids = tracks.map((t) => t.id);
  return (
    <div className="space-y-4">
      <BackHeader back={back} cover={<Cover id={data.cover} className="h-24 w-24 sm:h-32 sm:w-32" />} title={data.name}
        lines={[data.description, [trn(data.count, "{0} song", "{0} songs", data.count), length(data.duration), data.mine ? (data.shared ? tr("Shared") : tr("Private")) : tr("Shared by {0}", data.owner)].filter(Boolean).join(" · ")]} />
      <ListActions tracks={tracks} p={p}>
        {data.mine && <>
          <Button variant="ghost" icon={<Share2 size={15} />} onClick={() => setSharing(true)}>{tr("Share")}</Button>
          <Button variant="ghost" icon={<Pencil size={15} />} onClick={() => setRenaming(true)}>{tr("Rename")}</Button>
          <Button variant="ghost" icon={<Trash2 size={15} />} onClick={async () => { if (await confirm({ title: tr("Delete the playlist?"), text: tr("The playlist {0} is deleted for everyone it is shared with. The songs themselves stay in their folders.", data.name), confirm: tr("Delete"), danger: true })) del.mutate(); }}>{tr("Delete")}</Button>
        </>}
      </ListActions>
      {data.hidden > 0 && <p className="text-[12px] text-muted">{trn(data.hidden, "{0} song of this playlist is in a folder you cannot open, or was deleted.", "{0} songs of this playlist are in folders you cannot open, or were deleted.", data.hidden)}</p>}
      <ErrorBox error={save.error} />
      {!tracks.length ? <Empty icon={<ListMusic size={22} />} title={tr("This playlist is empty")} text={tr("Add songs with the + button of an album or a song.")} /> : (
        <TrackList tracks={tracks} p={p} edit={data.canEdit ? { move: (a, b) => save.mutate(move(ids, a, b)), remove: (i) => save.mutate(ids.filter((_, j) => j !== i)) } : undefined} />
      )}
      {sharing && <ShareModal pl={data} onClose={() => setSharing(false)} />}
      {renaming && <RenameModal pl={data} onClose={() => setRenaming(false)} />}
    </div>
  );
}

function Playlists({ open }: { open: (id: string) => void }) {
  const { data, error } = useQuery({ queryKey: ["music-playlists"], queryFn: () => api.get<{ playlists: Playlist[] }>("/api/music/playlists") });
  const [name, setName] = useState("");
  const create = useAction(() => api.post<Playlist>("/api/music/playlists", { name }), { onDone: (pl) => { setName(""); open(pl.id); } });
  if (!data) return <><ErrorBox error={error} /><Spinner /></>;
  return (
    <div className="space-y-4">
      <form className="flex max-w-md gap-2" onSubmit={(e) => { e.preventDefault(); if (name.trim()) create.mutate(); }}>
        <Input value={name} maxLength={120} placeholder={tr("New playlist")} aria-label={tr("New playlist")} onChange={(e) => setName(e.target.value)} />
        <Button type="submit" variant="primary" icon={<Plus size={15} />} disabled={!name.trim()} loading={create.isPending}>{tr("Create")}</Button>
      </form>
      <ErrorBox error={create.error} />
      {!data.playlists.length ? <Empty icon={<ListMusic size={22} />} title={tr("No playlist yet")} text={tr("Make a playlist for the car, a party or bedtime, and share it with the family.")} /> : (
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5">
          {data.playlists.map((pl) => (
            <button key={pl.id} className="min-w-0 text-left" onClick={() => open(pl.id)}>
              <Cover id={pl.cover} className="aspect-square w-full" />
              <div className="mt-1.5 truncate text-[13px] font-medium">{pl.name}</div>
              <div className="truncate text-[11.5px] text-muted">{[trn(pl.count, "{0} song", "{0} songs", pl.count), pl.mine ? (pl.shared ? tr("Shared") : "") : tr("Shared by {0}", pl.owner)].filter(Boolean).join(" · ")}</div>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

/* ---------- Albums and artists ---------- */

function BackHeader({ back, cover, title, lines }: { back: () => void; cover: ReactNode; title: string; lines: string[] }) {
  return (
    <div className="flex items-end gap-4">
      {cover}
      <div className="min-w-0 flex-1">
        <button className="mb-1 inline-flex items-center gap-1 text-[12.5px] text-muted hover:text-fg" onClick={back}><ArrowLeft size={14} />{tr("Back")}</button>
        <h2 className="truncate text-xl font-semibold">{title}</h2>
        {lines.filter(Boolean).map((l, i) => <div key={i} className="truncate text-[12.5px] text-muted">{l}</div>)}
      </div>
    </div>
  );
}

function AlbumGrid({ albums, open }: { albums: Album[]; open: (a: Album) => void }) {
  const [shown, setShown] = useState(120);
  return (
    <>
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5 xl:grid-cols-6">
        {albums.slice(0, shown).map((a) => (
          <button key={a.id} className="min-w-0 text-left" onClick={() => open(a)}>
            <Cover id={a.cover} className="aspect-square w-full" />
            <div className="mt-1.5 truncate text-[13px] font-medium">{unknown(a.name, tr("Unknown album"))}</div>
            <div className="truncate text-[11.5px] text-muted">{[unknown(a.artist, tr("Unknown artist")), a.year].filter(Boolean).join(" · ")}</div>
          </button>
        ))}
      </div>
      {albums.length > shown && <div className="mt-4 flex justify-center"><Button onClick={() => setShown(shown + 240)}>{tr("Show more")}</Button></div>}
    </>
  );
}

function AlbumView({ album, p, back }: { album: Album; p: Player; back: () => void }) {
  const { data, error } = useTracks({ album: album.id });
  const tracks = data?.tracks ?? [];
  return (
    <div className="space-y-4">
      <BackHeader back={back} cover={<Cover id={album.cover} className="h-24 w-24 sm:h-36 sm:w-36" />} title={unknown(album.name, tr("Unknown album"))}
        lines={[unknown(album.artist, tr("Unknown artist")), [album.year, trn(album.tracks, "{0} song", "{0} songs", album.tracks), length(album.duration)].filter(Boolean).join(" · ")]} />
      <ListActions tracks={tracks} p={p} />
      <ErrorBox error={error} />
      {!data ? <Spinner /> : <TrackList tracks={tracks} p={p} numbers />}
    </div>
  );
}

function ArtistView({ artist, albums, p, back, openAlbum }: { artist: Artist; albums: Album[]; p: Player; back: () => void; openAlbum: (a: Album) => void }) {
  const { data, error } = useTracks({ artist: artist.id });
  const tracks = data?.tracks ?? [];
  return (
    <div className="space-y-4">
      <BackHeader back={back} cover={<Cover id={artist.cover} round className="h-24 w-24 sm:h-32 sm:w-32" />} title={unknown(artist.name, tr("Unknown artist"))}
        lines={[[trn(artist.albums, "{0} album", "{0} albums", artist.albums), trn(artist.tracks, "{0} song", "{0} songs", artist.tracks)].join(" · ")]} />
      <ListActions tracks={tracks} p={p} />
      <ErrorBox error={error} />
      <AlbumGrid albums={albums.filter((a) => a.artistId === artist.id)} open={openAlbum} />
    </div>
  );
}

function ArtistGrid({ artists, open }: { artists: Artist[]; open: (a: Artist) => void }) {
  return (
    <div className="grid grid-cols-3 gap-4 sm:grid-cols-4 lg:grid-cols-6 xl:grid-cols-8">
      {artists.map((a) => (
        <button key={a.id} className="min-w-0 text-center" onClick={() => open(a)}>
          <Cover id={a.cover} round className="mx-auto aspect-square w-full" />
          <div className="mt-1.5 truncate text-[13px] font-medium">{unknown(a.name, tr("Unknown artist"))}</div>
          <div className="truncate text-[11.5px] text-muted">{trn(a.albums, "{0} album", "{0} albums", a.albums)}</div>
        </button>
      ))}
    </div>
  );
}

function Songs({ search, p, favorites }: { search: string; p: Player; favorites?: boolean }) {
  const { data, error } = useTracks(favorites ? { favorites: "1" } : { q: search });
  if (!data) return <><ErrorBox error={error} /><Spinner /></>;
  if (!data.tracks.length) {
    return favorites ? <Empty icon={<Heart size={22} />} title={tr("No favourite song yet")} text={tr("Tap the heart of a song to find it here.")} />
      : <Empty icon={<Search size={22} />} title={tr("No song found")} />;
  }
  return (
    <div className="space-y-3">
      <ListActions tracks={data.tracks} p={p} />
      <TrackList tracks={data.tracks} p={p} />
      {data.more && <p className="text-[12px] text-muted">{tr("Only the first songs are listed: search to find the others.")}</p>}
    </div>
  );
}

/* ---------- Settings ---------- */

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["music-settings"], queryFn: () => api.get<Settings>("/api/music/settings") });
  const [f, setF] = useState<Settings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/music/settings", { off: f!.off, shares: f!.shares }), { success: tr("Saved"), onDone: onClose });
  const scan = useAction((tools: boolean) => api.post("/api/music/rescan", { tools }), { onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Music settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <><ErrorBox error={s.error} /><Spinner /></> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("Music app turned on")} hint={tr("Turned off, it leaves everyone's menus; the playlists are kept.")} />
          <Field label={tr("Music folders")} hint={f.shares.length ? undefined : tr("Automatic: {0}", f.folders.join(", ") || tr("none (create a shared folder named Music)"))}>
            <div className="flex flex-wrap gap-x-4 gap-y-2">
              {f.available.map((n) => <Checkbox key={n} checked={f.shares.includes(n)} label={n} onChange={(v) => setF({ ...f, shares: v ? [...f.shares, n] : f.shares.filter((x) => x !== n) })} />)}
            </div>
          </Field>
          <p className="text-[12px] text-muted">{tr("Each person only sees the songs of the folders they may open, as in Files.")}</p>
          {!f.tags && (
            <div className="space-y-2 rounded-lg border border-line p-3">
              <p className="text-[12.5px]">{tr("Without the media tools, the songs are named after their files and folders, and some formats (WMA, AIFF…) cannot be played in the browser.")}</p>
              {f.toolsInstallable && <Button size="sm" loading={scan.isPending} onClick={() => scan.mutate(true)}>{tr("Install the media tools and scan (about 500 MB)")}</Button>}
            </div>
          )}
          <div className="flex flex-wrap items-center gap-3">
            <Button size="sm" icon={<RefreshCcw size={14} />} loading={scan.isPending} onClick={() => scan.mutate(false)}>{tr("Scan the library now")}</Button>
            <span className="text-[12px] text-muted">{trn(f.count, "{0} song", "{0} songs", f.count)} · {trn(f.playlists, "{0} playlist", "{0} playlists", f.playlists)}</span>
          </div>
          <p className="text-[12px] text-muted">{tr("New songs are found by themselves every few hours. Playlists and favourites are saved with the configuration backup when it includes the secrets (encrypted).")}</p>
          <ErrorBox error={save.error || scan.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Genres and folders ---------- */

function GenreGrid({ genres, open }: { genres: Genre[]; open: (g: Genre) => void }) {
  return (
    <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5 xl:grid-cols-6" data-music-genres>
      {genres.map((g) => (
        <button key={g.name} className="group relative min-w-0 overflow-hidden rounded-[var(--radius-card)] text-left" onClick={() => open(g)}>
          <Cover id={g.cover} className="aspect-square w-full !rounded-none transition group-hover:scale-105" />
          <span className="absolute inset-0 bg-gradient-to-t from-black/75 via-black/20 to-transparent" />
          <span className="absolute inset-x-3 bottom-2.5 text-white">
            <span className="block truncate text-[14px] font-semibold">{g.name}</span>
            <span className="block truncate text-[11.5px] text-white/80">{trn(g.tracks, "{0} song", "{0} songs", g.tracks)}</span>
          </span>
        </button>
      ))}
    </div>
  );
}

/** A folder as people know it: the shared folder and the path inside it. */
function folderLabel(path: string, shares: { name: string; path: string }[]): { name: string; where: string } {
  const parts = path.split("/").filter(Boolean);
  const name = parts[parts.length - 1] ?? path;
  let where = parts.slice(0, -1).join("/");
  for (const sh of shares) {
    const root = sh.path.replace(/\/+$/, "");
    if (path.startsWith(root + "/")) { where = [sh.name, ...path.slice(root.length + 1).split("/").slice(0, -1)].join(" / "); break; }
  }
  return { name, where };
}

function FolderList({ dirs, open, search }: { dirs: Dir[]; open: (d: Dir) => void; search: string }) {
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<{ name: string; path: string }[]>("/api/shares"), staleTime: 60000 });
  const list = dirs.map((d) => ({ d, ...folderLabel(d.path, shares.data ?? []) }));
  const w = search.trim().toLowerCase();
  const shown = w ? list.filter((x) => `${x.name} ${x.where}`.toLowerCase().includes(w)) : list;
  if (!shown.length) return <Empty icon={<Folder size={22} />} title={tr("No folder found")} />;
  return (
    <div className="divide-y divide-line overflow-hidden rounded-[var(--radius-card)] border border-line bg-panel" data-music-folders>
      {shown.map((x) => (
        <button key={x.d.path} className="flex w-full items-center gap-3 px-3 py-2 text-left hover:bg-panel-2" onClick={() => open(x.d)}>
          <Cover id={x.d.cover} className="h-10 w-10" />
          <span className="min-w-0 flex-1">
            <span className="block truncate text-[13.5px] font-medium">{x.name}</span>
            <span className="block truncate text-[11.5px] text-muted">{x.where}</span>
          </span>
          <span className="text-[11.5px] text-muted">{trn(x.d.tracks, "{0} song", "{0} songs", x.d.tracks)}</span>
        </button>
      ))}
    </div>
  );
}

function TracksView({ params, title, lines, cover, p, back }: { params: Record<string, string>; title: string; lines: string[]; cover: ReactNode; p: Player; back: () => void }) {
  const { data, error } = useTracks(params);
  const tracks = data?.tracks ?? [];
  return (
    <div className="space-y-4">
      <BackHeader back={back} cover={cover} title={title} lines={lines} />
      <ListActions tracks={tracks} p={p} />
      <ErrorBox error={error} />
      {!data ? <Spinner /> : <TrackList tracks={tracks} p={p} />}
    </div>
  );
}

/* ---------- The page ---------- */

/** The page uses the player of the session (components/music/MusicPlayer.tsx),
 *  so the music goes on when it is left; on its own (no session player
 *  above it) it brings one. */
export default function MusicPage({ me }: { me: Me }) {
  return useMusicPlayer() ? <MusicApp me={me} /> : <MusicPlayerProvider><MusicApp me={me} /></MusicPlayerProvider>;
}

function MusicApp({ me }: { me: Me }) {
  const admin = me.role === "admin";
  const lib = useQuery({ queryKey: ["music-library"], queryFn: () => api.get<Library>("/api/music"), refetchInterval: (qq) => (qq.state.data?.scanning ? 10000 : false) });
  const [view, setView] = useState<View>({ kind: "albums" });
  const [stack, setStack] = useState<View[]>([]);
  const [search, setSearch] = useState("");
  const [settings, setSettings] = useState(false);
  const player = useMusicPlayer()!;
  const open = (v: View) => { setStack([...stack, view]); setView(v); };
  const back = () => { setView(stack[stack.length - 1] ?? { kind: "albums" }); setStack(stack.slice(0, -1)); };
  const tab: Tab = TABS.includes(view.kind as Tab) ? (view.kind as Tab) : (stack.find((v) => TABS.includes(v.kind as Tab))?.kind as Tab) ?? "albums";
  const go = (t: string) => {
    if (t === "settings") { setSettings(true); return; }
    setStack([]); setView({ kind: t } as View);
  };
  usePlaceRequests("music", go);
  const d = lib.data;
  const filtered = useMemo(() => {
    const w = search.trim().toLowerCase();
    if (!d || !w) return d;
    return { ...d, albums: d.albums.filter((a) => `${a.name} ${a.artist}`.toLowerCase().includes(w)), artists: d.artists.filter((a) => a.name.toLowerCase().includes(w)), genres: (d.genres ?? []).filter((g) => g.name.toLowerCase().includes(w)) };
  }, [d, search]);

  let body: ReactNode;
  if (view.kind === "speakers") body = <SpeakersPage admin={admin} />;
  else if (!d || !filtered) body = <><ErrorBox error={lib.error} />{!lib.error && <Spinner />}</>;
  else if (!d.count && view.kind !== "playlists" && view.kind !== "playlist") {
    body = (
      <Empty icon={<MusicIcon size={22} />} title={d.scanning ? tr("Looking for songs…") : tr("No music yet")}
        text={d.folders.length
          ? tr("Put your songs in the shared folder {0} (from a computer, or with Files): they appear here after the next scan.", d.folders.join(", "))
          : admin ? tr("Create a shared folder named Music and put your songs in it, or choose the music folders in the settings.") : tr("Ask an administrator to make a Music folder and give you access to it.")}
        action={admin ? <Button icon={<Settings size={15} />} onClick={() => setSettings(true)}>{tr("Settings")}</Button> : undefined} />
    );
  } else if (search.trim() && ["playlists", "favorites", "playlist", "album", "artist", "genre", "folder"].includes(view.kind)) {
    body = <Songs search={search} p={player} />;
  } else {
    switch (view.kind) {
      case "albums": body = filtered.albums.length ? <AlbumGrid albums={filtered.albums} open={(a) => open({ kind: "album", album: a })} /> : <Empty icon={<Disc3 size={22} />} title={tr("No album found")} />; break;
      case "artists": body = filtered.artists.length ? <ArtistGrid artists={filtered.artists} open={(a) => open({ kind: "artist", artist: a })} /> : <Empty icon={<Mic2 size={22} />} title={tr("No artist found")} />; break;
      case "genres": body = filtered.genres?.length ? <GenreGrid genres={filtered.genres} open={(g) => open({ kind: "genre", genre: g })} /> : <Empty icon={<Tags size={22} />} title={tr("No genre found")} text={d.tags ? undefined : tr("Song names come from the file names: install the media tools in the settings to read the real titles and covers.")} />; break;
      case "folders": body = <FolderList dirs={d.dirs ?? []} search={search} open={(x) => open({ kind: "folder", dir: x })} />; break;
      case "songs": body = <Songs search={search} p={player} />; break;
      case "favorites": body = <Songs search="" p={player} favorites />; break;
      case "playlists": body = <Playlists open={(id) => open({ kind: "playlist", id })} />; break;
      case "album": body = <AlbumView album={view.album} p={player} back={back} />; break;
      case "artist": body = <ArtistView artist={view.artist} albums={d.albums} p={player} back={back} openAlbum={(a) => open({ kind: "album", album: a })} />; break;
      case "genre": body = <TracksView key={view.genre.name} params={{ genre: view.genre.name }} p={player} back={back} title={view.genre.name} cover={<Cover id={view.genre.cover} className="h-24 w-24 sm:h-32 sm:w-32" />}
        lines={[[trn(view.genre.albums, "{0} album", "{0} albums", view.genre.albums), trn(view.genre.tracks, "{0} song", "{0} songs", view.genre.tracks)].join(" · ")]} />; break;
      case "folder": { const parts = view.dir.path.split("/").filter(Boolean); body = <TracksView key={view.dir.path} params={{ dir: view.dir.path }} p={player} back={back} title={parts[parts.length - 1] ?? view.dir.path} cover={<Cover id={view.dir.cover} className="h-24 w-24 sm:h-32 sm:w-32" />}
        lines={[trn(view.dir.tracks, "{0} song", "{0} songs", view.dir.tracks)]} />; break; }
      case "playlist": body = <PlaylistView id={view.id} p={player} back={back} />; break;
    }
  }
  const sub = d ? [trn(d.count, "{0} song", "{0} songs", d.count), trn(d.albums.length, "{0} album", "{0} albums", d.albums.length)].join(" · ") + (d.scanning ? " · " + tr("scanning…") : "") : undefined;
  const titles: Record<Tab, string> = { albums: tr("Albums"), artists: tr("Artists"), genres: tr("Genres"), folders: tr("Folders"), songs: tr("Songs"), playlists: tr("Playlists"), favorites: tr("Favourites"), speakers: tr("Speakers") };
  const items: ShellItem[] = [
    { id: "albums", label: titles.albums, icon: <Disc3 size={16} />, group: tr("Library") },
    { id: "artists", label: titles.artists, icon: <Mic2 size={16} />, group: tr("Library") },
    { id: "genres", label: titles.genres, icon: <Tags size={16} />, group: tr("Library") },
    { id: "folders", label: titles.folders, icon: <Folder size={16} />, group: tr("Library") },
    { id: "songs", label: titles.songs, icon: <MusicIcon size={16} />, group: tr("Library") },
    { id: "playlists", label: titles.playlists, icon: <ListMusic size={16} />, group: tr("Mine") },
    { id: "favorites", label: titles.favorites, icon: <Heart size={16} />, group: tr("Mine") },
    ...(d?.speakers || admin ? [{ id: "speakers", label: tr("Multi-room speakers"), icon: <Speaker size={16} />, bottom: true }] : []),
    ...(admin ? [{ id: "settings", label: tr("Settings"), icon: <Settings size={16} />, bottom: true }] : []),
  ];
  const listPage = TABS.includes(view.kind as Tab) && view.kind !== "speakers";
  return (
    <MediaShell title={tr("Music")} label={tr("Places of the music")} items={items} value={tab} onChange={go}
      search={{ value: search, placeholder: tr("Search the music"), onChange: (v) => { setSearch(v); if (stack.length) { setStack([]); setView({ kind: tab } as View); } } }}
      after={<PlayerBar p={player} speakers={!!d?.speakers} />}>
      {listPage && <ShellHeading title={titles[tab]} sub={sub} />}
      <div data-music-place={view.kind}>{body}</div>
      {d && !d.tags && admin && d.count > 0 && <p className="mt-4 text-[12px] text-muted">{tr("Song names come from the file names: install the media tools in the settings to read the real titles and covers.")}</p>}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </MediaShell>
  );
}
