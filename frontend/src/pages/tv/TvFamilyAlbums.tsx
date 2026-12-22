import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Heart, Images } from "lucide-react";
import { api, q } from "../../lib/api";
import { cx } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { useTvKeys, type TvKey } from "./keys";
import { Slideshow } from "./TvPhotos";
import { eventText, recentFamilyAlbums, type Album, type AlbumEvent as Event } from "../../lib/familyAlbums";

// "New in the family albums" on the TV: a read-only row of the shared
// albums where something happened lately (the TV account's view: it only
// sees the albums shared with that account). OK plays the album as a
// slideshow. A separate component: the TV home mounts it where it wants
// (<TvFamilyAlbums active={…} onLeave={…} />).

type Item = { path: string; date: number; mtime: number; size: number; video?: boolean };

const thumb = (p: string) => `/api/photos/thumb${q({ path: p, size: "s" })}`;

export function TvFamilyAlbums({ active, onLeave }: { active: boolean; onLeave?: (k: TvKey) => void }) {
  const feed = useQuery({ queryKey: ["tv-album-activity"], queryFn: () => api.get<{ items: Event[]; family: boolean }>("/api/photos/activity?limit=100"), refetchInterval: 120000 });
  const albums = useQuery({ queryKey: ["tv-albums"], queryFn: () => api.get<Album[]>("/api/photos/albums"), refetchInterval: 120000 });
  const row = useMemo(() => recentFamilyAlbums(albums.data ?? [], feed.data?.items ?? []), [albums.data, feed.data]);
  const [sel, setSel] = useState(0);
  const [playing, setPlaying] = useState<Album | null>(null);
  const refs = useRef(new Map<number, HTMLElement>());
  const photos = useQuery({
    queryKey: ["tv-photos", playing?.id ?? ""], enabled: !!playing,
    queryFn: () => api.get<{ items: Item[] }>(`/api/photos${q({ album: playing!.id, limit: 600 })}`),
  });
  useEffect(() => { refs.current.get(sel)?.scrollIntoView({ block: "nearest", inline: "nearest" }); }, [sel]);
  // The row went away (nothing new any more, family albums turned off) while it had the focus: give it back.
  const shown = !!feed.data?.family && row.length > 0;
  useEffect(() => { if (active && !shown && feed.isSuccess && albums.isSuccess) onLeave?.("up"); }, [active, shown, feed.isSuccess, albums.isSuccess]);
  useTvKeys((k: TvKey) => {
    if (k === "left") { if (sel > 0) setSel(sel - 1); else onLeave?.(k); return true; }
    if (k === "right") { setSel(Math.min(row.length - 1, sel + 1)); return true; }
    if (k === "ok" || k === "play" || k === "playpause") { if (row[sel]) setPlaying(row[sel].album); return true; }
    if (k === "up" || k === "down" || k === "back") { onLeave?.(k); return true; }
  }, active && !playing && row.length > 0);
  if (!feed.data?.family || !row.length) return null;
  const items = photos.data?.items ?? [];
  const caption = playing && row.find((x) => x.album.id === playing.id)?.last;
  return (
    <section data-testid="tv-family-albums">
      <h2 className="mb-4 flex items-center gap-3 text-[28px] font-semibold"><Heart size={26} className="text-accent" />{tr("New in the family albums")}</h2>
      <div className="flex gap-6 overflow-x-auto pb-4">
        {row.map(({ album, last }, i) => (
          <button key={album.id} ref={(el) => { if (el) refs.current.set(i, el); else refs.current.delete(i); }} onClick={() => setPlaying(album)}
            className={cx("w-[260px] shrink-0 rounded-2xl p-3 text-left transition", active && sel === i ? "scale-105 bg-white/15 ring-4 ring-accent" : "bg-white/5")}>
            {album.cover ? <img src={thumb(last.cover || album.cover)} alt="" loading="lazy" className="aspect-square w-full rounded-xl object-cover" /> : <div className="flex aspect-square w-full items-center justify-center rounded-xl bg-white/10 text-white/40"><Images size={48} /></div>}
            <div className="mt-3 truncate text-[22px] font-medium">{album.name}</div>
            <div className="line-clamp-2 text-[17px] text-white/60">{eventText(last)}</div>
          </button>
        ))}
      </div>
      {playing && items.length > 0 && <>
        <Slideshow items={items} start={0} onClose={() => setPlaying(null)} />
        <div className="pointer-events-none fixed top-8 left-8 z-[8001] rounded-2xl bg-black/60 px-6 py-3 text-white">
          <div className="text-[28px] font-semibold">{playing.name}</div>
          {caption && <div className="text-[20px] text-white/70">{eventText(caption)}</div>}
        </div>
      </>}
    </section>
  );
}
