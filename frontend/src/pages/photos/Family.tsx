import { useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Heart, Images, MessageCircle, Play, Send, Trash2, Users, UserPlus, X } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { ago } from "../../lib/format";
import { tr, trn } from "../../lib/i18n";
import { eventText, personName, roleOf, type Album, type AlbumEvent as Event, type Member } from "../../lib/familyAlbums";

export { roleOf, type Album };
import { Button, Card, ErrorBox, Field, Modal, Notice, Select, Spinner, Switch } from "../../components/ui";
import { Slideshow } from "../tv/TvPhotos";

// Family albums (0.19.1): an album shared with people and groups, who view
// it or add their own photos; comments, likes, the family activity feed and
// a slideshow. The server checks every right (api/h_albums*.go): this page
// only hides what a role cannot do.

type Item = { path: string; date: number; mtime: number; size: number; video?: boolean };
type Feed = { items: Event[]; unread: number; family: boolean };
type Comment = { id: string; user: string; userName: string; photo?: string; text: string; time: string; mine?: boolean };
type Social = { comments: Comment[]; likes: number; liked: boolean; likedBy: string[] };

const thumb = (p: string) => `/api/photos/thumb${q({ path: p, size: "s" })}`;

/** Whether family albums are on (an administrator can turn them off). */
export function useFamily() {
  return useQuery({ queryKey: ["albums-settings"], queryFn: () => api.get<{ family: boolean }>("/api/photos/albums/settings"), staleTime: 60000 });
}

/** The family activity feed (newest first) and how many lines are unread. */
export function useFeed(limit = 30) {
  return useQuery({ queryKey: ["album-activity", limit], queryFn: () => api.get<Feed>(`/api/photos/activity${q({ limit })}`), refetchInterval: 60000 });
}

/** "Family activity": what happened lately in the albums I see. Opening it
 * marks the lines as read. */
export function FamilyFeed({ albums, onOpen }: { albums: Album[]; onOpen: (a: Album) => void }) {
  const feed = useFeed();
  const qc = useQueryClient();
  const unread = feed.data?.unread ?? 0;
  const top = feed.data?.items[0]?.id;
  useEffect(() => {
    if (!unread || !top) return;
    const t = setTimeout(() => { api.post("/api/photos/activity/read", { upTo: top }).then(() => qc.invalidateQueries({ queryKey: ["album-activity"] })).catch(() => {}); }, 2500);
    return () => clearTimeout(t);
  }, [unread, top, qc]);
  const items = feed.data?.items ?? [];
  if (!feed.data?.family || !items.length) return null;
  return (
    <Card className="mb-5">
      <div className="mb-2 flex items-center gap-2">
        <Users size={16} className="text-accent" />
        <h3 className="font-semibold text-[14px]">{tr("Family activity")}</h3>
        {unread > 0 && <span className="rounded-full bg-accent px-2 py-0.5 text-[11px] text-white">{trn(unread, "{0} new", "{0} new")}</span>}
      </div>
      <ul className="divide-y divide-line" data-testid="family-feed">
        {items.slice(0, 8).map((e) => {
          const a = albums.find((x) => x.id === e.album);
          return (
            <li key={e.id}>
              <button disabled={!a} onClick={() => a && onOpen(a)} className="flex w-full items-center gap-3 py-2 text-left hover:bg-panel-2/60 disabled:cursor-default">
                {e.cover ? <img src={thumb(e.cover)} alt="" loading="lazy" className="h-10 w-10 shrink-0 rounded-md object-cover" /> : <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-md bg-panel-2 text-muted"><Images size={16} /></span>}
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-[13px]">{eventText(e)}</span>
                  <span className="text-muted text-[11.5px]">{ago(e.time)}</span>
                </span>
                {e.kind === "like" && <Heart size={14} className="shrink-0 text-danger" />}
                {e.kind === "comment" && <MessageCircle size={14} className="shrink-0 text-muted" />}
              </button>
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

/** Administrators: turn the family albums on or off for the whole NAS. */
export function FamilySwitch() {
  const family = useFamily();
  const save = useAction((on: boolean) => api.put("/api/photos/albums/settings", { family: on }), { success: tr("Saved") });
  if (!family.data) return null;
  return (
    <div className="mt-6 flex flex-wrap items-center gap-3 text-[12.5px] text-muted">
      <Switch checked={family.data.family} onChange={(v) => save.mutate(v)} label={tr("Family albums")} hint={family.data.family ? tr("On: people can share albums with each other, comment and like.") : tr("Off: each person only sees their own albums.")} />
    </div>
  );
}

type People = { users: { name: string; fullName?: string }[]; groups: string[] };

/** Share an album with people and groups: each one views it, or also adds
 * their own photos. */
export function ShareAlbumModal({ album, onClose }: { album: Album; onClose: () => void }) {
  const people = useQuery({ queryKey: ["album-people"], queryFn: () => api.get<People>("/api/photos/albums/people") });
  const [members, setMembers] = useState<Member[]>(() => album.members?.length ? album.members : (album.with ?? []).map((n) => ({ name: n, role: "view" as const })));
  const [pick, setPick] = useState("");
  const save = useAction(() => api.put(`/api/photos/albums/${album.id}/share`, { members }), { success: tr("Saved"), onDone: onClose });
  const key = (m: { name: string; group?: boolean }) => `${m.group ? "g" : "u"}:${m.name}`;
  const label = (m: Member) => {
    if (m.group) return tr("Group {0}", m.name);
    const u = people.data?.users.find((x) => x.name === m.name);
    return u?.fullName ? `${u.fullName} (${m.name})` : m.name;
  };
  const choices = useMemo(() => [
    ...(people.data?.users ?? []).map((u) => ({ value: `u:${u.name}`, text: u.fullName ? `${u.fullName} (${u.name})` : u.name })),
    ...(people.data?.groups ?? []).map((g) => ({ value: `g:${g}`, text: tr("Group {0}", g) })),
  ].filter((c) => !members.some((m) => key(m) === c.value)), [people.data, members]);
  const add = () => {
    if (!pick) return;
    const [kind, ...rest] = pick.split(":");
    setMembers([...members, { name: rest.join(":"), group: kind === "g" || undefined, role: "add" }]);
    setPick("");
  };
  return (
    <Modal open onClose={onClose} title={tr("Share the album \"{0}\"", album.name)} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button></>}>
      <p className="mb-3 text-muted text-[12.5px]">{tr("The people you choose see this album in their Photos. They can comment and like. With \"Can add photos\", they also add their own photos. Photos stay where they are, and only show while the person who added them can still open them.")}</p>
      {people.isLoading && <Spinner />}
      {members.length > 0 && (
        <ul className="mb-4 space-y-2" data-testid="album-members">
          {members.map((m, i) => (
            <li key={key(m)} className="flex items-center gap-2 rounded-lg bg-panel-2 px-3 py-1.5 text-[13px]">
              {m.group ? <Users size={14} className="text-muted" /> : <UserPlus size={14} className="text-muted" />}
              <span className="min-w-0 flex-1 truncate">{label(m)}</span>
              <Select className="!w-auto !py-1 text-[12.5px]" value={m.role} onChange={(e) => setMembers(members.map((x, j) => (j === i ? { ...x, role: e.target.value as Member["role"] } : x)))}>
                <option value="add">{tr("Can add photos")}</option>
                <option value="view">{tr("Can only view")}</option>
              </Select>
              <button onClick={() => setMembers(members.filter((_, j) => j !== i))} title={tr("Remove access")} className="text-muted hover:text-danger"><X size={14} /></button>
            </li>
          ))}
        </ul>
      )}
      {people.data && (choices.length > 0 ? (
        <Field label={tr("Add a person or a group")}>
          <div className="flex gap-2">
            <Select value={pick} onChange={(e) => setPick(e.target.value)}>
              <option value="">{tr("Choose…")}</option>
              {choices.map((c) => <option key={c.value} value={c.value}>{c.text}</option>)}
            </Select>
            <Button onClick={add} disabled={!pick}>{tr("Add")}</Button>
          </div>
        </Field>
      ) : !members.length && <Notice>{tr("There is nobody else on this NAS yet: create an account for each family member in Users.")}</Notice>)}
      <ErrorBox error={people.error ?? save.error} />
    </Modal>
  );
}

/** Likes and comments of an album (photo undefined) or of one of its photos. */
export function SocialPanel({ album, photo, dark, onClose }: { album: string; photo?: string; dark?: boolean; onClose?: () => void }) {
  const qk = ["album-social", album, photo ?? ""];
  const social = useQuery({ queryKey: qk, queryFn: () => api.get<Social>(`/api/photos/albums/${album}/comments${q({ photo })}`) });
  const [text, setText] = useState("");
  const qc = useQueryClient();
  const refresh = () => { qc.invalidateQueries({ queryKey: qk }); qc.invalidateQueries({ queryKey: ["album-activity"] }); };
  const like = useAction((on: boolean) => api.put(`/api/photos/albums/${album}/like`, { photo: photo ?? "", on }), { onDone: refresh });
  const send = useAction(() => api.post(`/api/photos/albums/${album}/comments`, { photo: photo ?? "", text }), { onDone: () => { setText(""); refresh(); } });
  const del = useAction((id: string) => api.del(`/api/photos/albums/${album}/comments/${id}`), { onDone: refresh });
  const s = social.data;
  const muted = dark ? "text-white/60" : "text-muted";
  return (
    <div className={`flex h-full flex-col gap-3 text-[13px] ${dark ? "text-white" : ""}`} data-testid="album-social">
      <div className="flex items-center gap-2">
        <button onClick={() => s && like.mutate(!s.liked)} disabled={!s || like.isPending} className={`flex items-center gap-1.5 rounded-full px-3 py-1.5 ${dark ? "bg-white/10 hover:bg-white/20" : "bg-panel-2 hover:bg-line"}`} title={s?.liked ? tr("I don't like it anymore") : tr("I like it")} aria-pressed={!!s?.liked}>
          <Heart size={15} className={s?.liked ? "fill-danger text-danger" : ""} />{s?.likes ?? 0}
        </button>
        {!!s?.likedBy.length && <span className={`min-w-0 flex-1 truncate text-[12px] ${muted}`} title={s.likedBy.map(personName).join(", ")}>{tr("Liked by {0}", s.likedBy.map(personName).join(", "))}</span>}
        <div className="flex-1" />
        {onClose && <button onClick={onClose} className={muted} title={tr("Close")}><X size={16} /></button>}
      </div>
      <div className="min-h-0 flex-1 space-y-2.5 overflow-y-auto">
        {social.isLoading && <Spinner />}
        {s && !s.comments.length && <div className={muted}>{photo ? tr("No comment on this photo yet.") : tr("No comment yet: say something to the family!")}</div>}
        {s?.comments.map((c) => (
          <div key={c.id} className="group">
            <div className="flex items-baseline gap-2"><span className="font-medium">{personName(c.userName)}</span><span className={`text-[11px] ${muted}`}>{ago(c.time)}</span>
              {c.mine && <button className={`ml-auto opacity-0 transition group-hover:opacity-100 focus:opacity-100 ${muted} hover:text-danger`} title={tr("Delete")} onClick={() => del.mutate(c.id)}><Trash2 size={12} /></button>}
            </div>
            {/* Plain text, never HTML. */}
            <div className="whitespace-pre-wrap break-words">{c.text}</div>
          </div>
        ))}
      </div>
      <form className="flex items-end gap-2" onSubmit={(e) => { e.preventDefault(); if (text.trim()) send.mutate(); }}>
        <textarea value={text} maxLength={1000} rows={2} onChange={(e) => setText(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); if (text.trim()) send.mutate(); } }}
          placeholder={tr("Write a comment…")} aria-label={tr("Write a comment…")}
          className={`min-w-0 flex-1 resize-none rounded-lg border px-2.5 py-1.5 text-[13px] outline-none ${dark ? "border-white/20 bg-white/10 text-white placeholder:text-white/40" : "border-line bg-panel focus:border-accent"}`} />
        <Button type="submit" size="sm" variant="primary" icon={<Send size={14} />} loading={send.isPending} disabled={!text.trim()} title={tr("Send")} />
      </form>
      <ErrorBox error={send.error ?? like.error ?? del.error} />
    </div>
  );
}

/** The likes and comments button of the viewer, for a photo of a shared album. */
export function ViewerSocial({ album, photo }: { album: string; photo: string }) {
  const [open, setOpen] = useState(false);
  return <>
    <button className="rounded-lg p-2 hover:bg-white/10" onClick={() => setOpen((o) => !o)} title={tr("Comments and likes")} data-testid="viewer-social"><MessageCircle size={18} /></button>
    {open && (
      <div className="absolute top-14 right-3 bottom-3 z-10 w-[min(340px,calc(100vw-24px))] rounded-xl bg-black/85 p-3 shadow-xl backdrop-blur">
        <SocialPanel key={photo} album={album} photo={photo} dark onClose={() => setOpen(false)} />
      </div>
    )}
  </>;
}

/** Full-screen slideshow of an album in the browser (the TV one, with a
 * close button for the mouse and touch). */
export function AlbumSlideshow({ items, onClose }: { items: Item[]; onClose: () => void }) {
  if (!items.length) return null;
  return <>
    <Slideshow items={items} start={0} onClose={onClose} />
    <button className="fixed top-4 right-4 z-[8001] rounded-full bg-black/60 p-2.5 text-white hover:bg-black/80" onClick={onClose} title={tr("Close")} aria-label={tr("Close")}><X size={22} /></button>
  </>;
}

/** The slideshow button of an album page. */
export function SlideshowButton({ onClick, disabled }: { onClick: () => void; disabled?: boolean }) {
  return <Button size="sm" icon={<Play size={14} />} onClick={onClick} disabled={disabled}>{tr("Slideshow")}</Button>;
}
