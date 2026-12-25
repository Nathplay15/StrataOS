import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Heart } from "lucide-react";
import { api, errorDetail } from "../lib/api";
import { batches, favAction } from "../lib/favorites";
import { cx } from "../lib/format";
import { srv, tr, trn } from "../lib/i18n";
import { useUI } from "./ui";

// The favourite photos and videos of the signed-in account (Photos and
// Videos share them): the list, and the add/remove action behind every
// heart. Kept on the NAS, so they follow the account on every device.

type FavList = { paths: string[] };

export function useFavorites() {
  const qc = useQueryClient();
  const { toast } = useUI();
  const q = useQuery({ queryKey: ["favorites"], queryFn: () => api.get<FavList>("/api/favorites"), staleTime: 30000 });
  const set = new Set(q.data?.paths ?? []);
  const m = useMutation({
    mutationFn: async ({ paths, on }: { paths: string[]; on: boolean }) => {
      let last: FavList | undefined;
      for (const b of batches(paths)) last = await api.put<FavList>("/api/favorites", { paths: b, on });
      return { last, paths, on };
    },
    onSuccess: ({ last, paths, on }) => {
      if (last) qc.setQueryData(["favorites"], { paths: last.paths });
      // The Favourites view of Photos lists them from the server.
      void qc.invalidateQueries({ predicate: (x) => x.queryKey[0] === "photos" && x.queryKey.includes("fav") });
      if (paths.length > 1) toast(on ? trn(paths.length, "{0} item added to the favourites", "{0} items added to the favourites") : trn(paths.length, "{0} item removed from the favourites", "{0} items removed from the favourites"));
    },
    onError: (e: Error) => toast(srv(e.message), "error", errorDetail(e)),
  });
  /** Adds or removes paths; with no `on`, removes them when all are already favourites. */
  const toggle = (paths: string[], on?: boolean) => { if (paths.length) m.mutate({ paths, on: on ?? favAction(paths, set) }); };
  return { set, loaded: !!q.data, toggle, pending: m.isPending };
}

/** A heart button: filled when on. `dark` for the photo viewer and the video pages. */
export function HeartButton({ on, onClick, dark, size = 18, className, disabled }: { on: boolean; onClick: () => void; dark?: boolean; size?: number; className?: string; disabled?: boolean }) {
  const label = on ? tr("Remove from favourites") : tr("Add to favourites");
  return (
    <button type="button" onClick={onClick} disabled={disabled} title={label} aria-label={label} aria-pressed={on} data-fav={on ? "on" : "off"}
      className={cx("inline-flex items-center justify-center rounded-lg p-2 transition disabled:opacity-40", dark ? "hover:bg-white/10" : "text-muted hover:bg-field hover:text-fg", on && "!text-danger", className)}>
      <Heart size={size} fill={on ? "currentColor" : "none"} />
    </button>
  );
}
