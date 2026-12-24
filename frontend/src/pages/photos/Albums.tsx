import { useState, type ReactNode } from "react";
import { Images, Link2, Plus, Users } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr, trn } from "../../lib/i18n";
import { Button, Card, Empty, ErrorBox, Field, Input, Modal, Tabs } from "../../components/ui";
import { FamilyFeed, ShareAlbumModal, roleOf, type Album } from "./Family";
import { thumb } from "./common";

// "Albums" (the albums I made) and "Shared" (albums shared with me, and
// mine that others can see), with the family activity on top.

function AlbumCard({ a, size, familyOn, onOpen, onShare }: { a: Album; size: number; familyOn: boolean; onOpen: () => void; onShare: () => void }) {
  return (
    <div className="group relative text-left" style={{ minWidth: 0 }} data-album={a.id}>
      <button type="button" onClick={onOpen} className="block w-full text-left">
        <div className="relative aspect-square overflow-hidden rounded-[var(--radius-card)] bg-panel-2" style={{ minHeight: Math.min(size, 120) }}>
          {a.cover ? <img src={thumb(a.cover)} alt="" loading="lazy" className="h-full w-full object-cover transition group-hover:scale-105" /> : <div className="flex h-full items-center justify-center text-muted"><Images size={36} /></div>}
          {a.shared && <span className="absolute top-2 right-2 rounded-full bg-black/60 p-1.5 text-white" title={tr("Shared by link")}><Link2 size={13} /></span>}
          {a.from && <span className="absolute top-2 left-2 rounded-full bg-black/60 px-2 py-1 text-[11px] text-white" title={tr("Shared by {0}", a.from)}><Users size={11} className="mr-1 inline" />{a.from}</span>}
          {!a.from && !!(a.members?.length || a.with?.length) && <span className="absolute top-2 left-2 rounded-full bg-black/60 p-1.5 text-white" title={tr("Shared with {0}", a.members?.length || a.with?.length || 0)}><Users size={13} /></span>}
        </div>
        <div className="mt-2 truncate font-medium text-[13.5px]">{a.name}</div>
        <div className="text-muted text-[12px]">{trn(a.count, "{0} item", "{0} items")}{roleOf(a) === "add" && <> · {tr("you can add photos")}</>}{!!a.likes && <> · ♥ {a.likes}</>}{!!a.comments && <> · {trn(a.comments, "{0} comment", "{0} comments")}</>}</div>
      </button>
      {!a.from && familyOn && (
        <button type="button" className="absolute top-2 right-2 rounded-full bg-black/60 p-1.5 text-white opacity-0 transition group-hover:opacity-100 focus-visible:opacity-100" style={a.shared ? { right: 40 } : undefined} title={tr("Share album")} aria-label={tr("Share album")} onClick={onShare}>
          <Users size={13} />
        </button>
      )}
    </div>
  );
}

function AlbumGrid({ albums, size, familyOn, onOpen, extra }: { albums: Album[]; size: number; familyOn: boolean; onOpen: (a: Album) => void; extra?: ReactNode }) {
  const [sharing, setSharing] = useState<Album | null>(null);
  return (
    <>
      <div className="grid gap-4" style={{ gridTemplateColumns: `repeat(auto-fill, minmax(${Math.max(130, size + 40)}px, 1fr))` }}>
        {albums.map((a) => <AlbumCard key={a.id} a={a} size={size} familyOn={familyOn} onOpen={() => onOpen(a)} onShare={() => setSharing(a)} />)}
        {extra}
      </div>
      {sharing && <ShareAlbumModal album={sharing} onClose={() => setSharing(null)} />}
    </>
  );
}

/** My albums, and a tile to make a new one. */
export function AlbumsView({ albums, size, familyOn, onOpen, onNew }: { albums: Album[]; size: number; familyOn: boolean; onOpen: (a: Album) => void; onNew: () => void }) {
  const mine = albums.filter((a) => !a.from);
  return (
    <AlbumGrid albums={mine} size={size} familyOn={familyOn} onOpen={onOpen} extra={
      <button type="button" onClick={onNew} className="flex aspect-square flex-col items-center justify-center gap-2 rounded-[var(--radius-card)] border-2 border-dashed border-line text-muted hover:border-accent hover:text-accent">
        <Plus size={28} /><span className="text-[13px]">{tr("New album")}</span>
      </button>
    } />
  );
}

/** Albums shared with me, and mine that others see (people or a link). */
export function SharedView({ albums, size, familyOn, onOpen }: { albums: Album[]; size: number; familyOn: boolean; onOpen: (a: Album) => void }) {
  const withMe = albums.filter((a) => a.from);
  const byMe = albums.filter((a) => !a.from && (a.shared || !!a.members?.length || !!a.with?.length));
  const [tab, setTab] = useState<"with" | "by">(withMe.length || !byMe.length ? "with" : "by");
  const list = tab === "with" ? withMe : byMe;
  return (
    <div>
      <FamilyFeed albums={albums} onOpen={onOpen} />
      <Tabs tabs={[{ id: "with" as const, label: `${tr("Shared with me")} (${withMe.length})` }, { id: "by" as const, label: `${tr("Shared by me")} (${byMe.length})` }]} value={tab} onChange={setTab} />
      {list.length ? <AlbumGrid albums={list} size={size} familyOn={familyOn} onOpen={onOpen} /> : (
        <Card><Empty icon={<Users />} title={tab === "with" ? tr("Nothing shared with you yet") : tr("You have not shared an album yet")}
          text={!familyOn ? tr("Family albums are turned off on this NAS: albums can only be shared by a public link.") : tab === "with" ? tr("Albums that other people of the NAS share with you appear here.") : tr("Open one of your albums, then \"Share with the family\" or \"Public link\".")} /></Card>
      )}
    </div>
  );
}

export function NewAlbumModal({ familyOn, onClose, onCreated }: { familyOn: boolean; onClose: () => void; onCreated?: () => void }) {
  const [name, setName] = useState("");
  const create = useAction(() => api.post("/api/photos/albums", { name, items: [] }), { onDone: () => { onCreated?.(); onClose(); } });
  return (
    <Modal open onClose={onClose} title={tr("New album")} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" disabled={!name.trim()} loading={create.isPending} onClick={() => create.mutate()}>{tr("Create")}</Button></>}>
      <Field label={tr("Album name")}><Input autoFocus value={name} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter" && name.trim()) create.mutate(); }} /></Field>
      <p className="mt-3 text-muted text-[12.5px]">{tr("Then add photos from the timeline with \"Select\".")}{familyOn && <> {tr("Share it with the family to let them add theirs, comment and like.")}</>}</p>
      <ErrorBox error={create.error} />
    </Modal>
  );
}
