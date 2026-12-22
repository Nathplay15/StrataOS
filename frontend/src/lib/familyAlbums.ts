import { tr, trn } from "./i18n";

// Family albums (0.19.1): types and plain logic shared by the Photos page
// (pages/photos/Family.tsx) and the TV row (pages/tv/TvFamilyAlbums.tsx).

export type Role = "owner" | "add" | "view";
export type Member = { name: string; group?: boolean; role: "view" | "add" };
export type Album = { id: string; name: string; count: number; cover?: string; created: string; shared: boolean; from?: string; with?: string[]; role?: Role; members?: Member[]; comments?: number; likes?: number };
export type AlbumEvent = { id: number; time: string; album: string; albumName: string; user: string; userName: string; kind: "create" | "share" | "add" | "comment" | "like"; count?: number; photo?: string; cover?: string };

/** A deleted account in comments, likes and the feed (store.DeletedUser). */
export const DELETED_USER = "~deleted";

/** The name to show for a person (a deleted account says so). */
export const personName = (name: string) => (name === DELETED_USER ? tr("Deleted account") : name);

/** The role of the caller in an album (older servers: owner unless received). */
export const roleOf = (a: Album): Role => a.role ?? (a.from ? "view" : "owner");

/** One line of the feed, in plain words. */
export function eventText(e: AlbumEvent): string {
  const who = personName(e.userName || e.user);
  switch (e.kind) {
    case "add": return trn(e.count ?? 1, "{1} added a photo to {2}", "{1} added {0} photos to {2}", who, e.albumName);
    case "comment": return tr("{0} commented in {1}", who, e.albumName);
    case "like": return tr("{0} liked a photo of {1}", who, e.albumName);
    case "share": return tr("{0} shared the album {1}", who, e.albumName);
    default: return tr("{0} created the album {1}", who, e.albumName);
  }
}

/** The albums with recent family activity, newest first, with the last line. */
export function recentFamilyAlbums(albums: Album[], events: AlbumEvent[], max = 8): { album: Album; last: AlbumEvent }[] {
  const out: { album: Album; last: AlbumEvent }[] = [];
  for (const e of events) {
    if (out.length >= max) break;
    if (out.some((x) => x.album.id === e.album)) continue;
    const a = albums.find((x) => x.id === e.album);
    if (a && a.count > 0) out.push({ album: a, last: e });
  }
  return out;
}
