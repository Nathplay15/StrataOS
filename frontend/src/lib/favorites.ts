// Favourite photos and videos (0.24): the pure part (no React), shared by
// Photos and Videos. The list lives on the NAS per account
// (GET/PUT /api/favorites, api/h_photos_fav.go); here we only decide what
// the hearts show and what a click does.

/** The paths the server accepts in one request. */
export const FAV_BATCH = 1000;

/** How much of a selection is already in the favourites. */
export function selectionFav(paths: string[], favs: ReadonlySet<string>): "all" | "some" | "none" {
  if (!paths.length) return "none";
  let n = 0;
  for (const p of paths) if (favs.has(p)) n++;
  return n === 0 ? "none" : n === paths.length ? "all" : "some";
}

/** What a heart on a selection does: remove when everything is already a
 *  favourite, else add (the missing ones). */
export const favAction = (paths: string[], favs: ReadonlySet<string>): boolean => selectionFav(paths, favs) !== "all";

/** A film, a series or a collection is a favourite when one of its files is. */
export const isFavWork = (w: { items: { path: string }[] }, favs: ReadonlySet<string>) => w.items.some((i) => favs.has(i.path));

/** Requests of at most FAV_BATCH paths each. */
export function batches(paths: string[], size = FAV_BATCH): string[][] {
  const uniq = [...new Set(paths)];
  const out: string[][] = [];
  for (let i = 0; i < uniq.length; i += size) out.push(uniq.slice(i, i + size));
  return out;
}
