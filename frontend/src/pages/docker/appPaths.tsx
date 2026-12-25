import { useQuery } from "@tanstack/react-query";
import { AlertTriangle } from "lucide-react";
import { AppLink } from "../../components/AppLink";
import { FolderPicker } from "../../components/FolderPicker";
import { Notice } from "../../components/ui";
import { api } from "../../lib/api";
import type { Share } from "../../lib/types";
import { tr } from "../../lib/i18n";

type Location = { path: string; label: string; free: number };

/** Where app folders can go: the data volumes and the shared folders. */
export function useAppPlaces() {
  const locations = useQuery({ queryKey: ["locations"], queryFn: () => api.get<Location[]>("/api/storage/locations") });
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares") });
  const vols = locations.data ?? [];
  /** A folder outside every data volume: on the system disk (unknown until the volumes are loaded). */
  const onSystemDisk = (p: string) => !!locations.data && p.startsWith("/") && !vols.some((l) => p === l.path || p.startsWith(l.path + "/"));
  return { loaded: !!locations.data, volumes: vols, shares: shares.data ?? [], onSystemDisk };
}
export type AppPlaces = ReturnType<typeof useAppPlaces>;

/** Media, downloads, a library: folders people fill themselves, best taken
 *  from the shared folders. Config, data, cache: the app's own folders. */
export const isMedia = (v: { key: string; default: string }) => !/(^|_)(CONFIG|DATA|CACHE|DB|DATABASE|STATE)(_|$)/.test(v.key) && !v.default.includes("/apps/") && v.default !== "/srv/strata";

/** The folder of a path setting of an app: picker, quick choices
 *  (shared folders for media, volumes for the app's own data), and a
 *  warning when it is on the system disk. */
export function AppPathField({ v, value, onChange, places }: { v: { key: string; label: string; default: string }; value: string; onChange: (p: string) => void; places: AppPlaces }) {
  const media = isMedia(v);
  // The part of the default under its volume (apps/jellyfin/config), kept when another volume is chosen.
  const suffix = media ? undefined : (places.volumes.find((l) => v.default.startsWith(l.path + "/")) ? v.default.split("/").slice(4).join("/") : v.default.replace(/^\/srv\/strata\/?/, "")) || undefined;
  const quick = media ? places.shares.map((s) => ({ path: s.path, label: s.name })) : places.volumes.map((l) => ({ path: l.path, label: l.label }));
  return (
    <div className="space-y-1.5">
      <FolderPicker value={value} onChange={onChange} label={tr(v.label)} quick={quick} quickLabel={media ? tr("Shared folder…") : tr("Volume…")} suffix={suffix} />
      {places.onSystemDisk(value) && <p className="flex items-center gap-1.5 text-[12px] text-warn"><AlertTriangle size={13} className="shrink-0" />{tr("On the system disk: choose a folder on a data volume.")}</p>}
    </div>
  );
}

/** No data volume yet: the app's folders would land on the system disk. */
export function NoVolumeNotice({ places }: { places: AppPlaces }) {
  if (!places.loaded || places.volumes.length > 0) return null;
  return (
    <Notice tone="warn">
      {tr("There is no data volume yet: the app's folders would be on the system disk, which is small and holds StrataOS.")}{" "}
      <AppLink to="/storage/volumes" className="text-accent">{tr("Create storage first →")}</AppLink>
    </Notice>
  );
}

/** Asks before installing with folders on the system disk. */
export async function confirmSystemDisk(paths: string[], places: AppPlaces, confirm: (o: { title: string; text: React.ReactNode; confirm?: string; danger?: boolean }) => Promise<boolean>) {
  const bad = paths.filter((p) => places.onSystemDisk(p));
  if (!bad.length) return true;
  return confirm({
    title: tr("Install on the system disk?"),
    text: <div className="space-y-2"><p>{tr("These folders are on the system disk, not on a data volume: app data can fill it up and stop the NAS, and it is not protected by your disks' redundancy.")}</p><ul className="mono text-[12.5px]">{bad.map((p) => <li key={p}>{p}</li>)}</ul></div>,
    confirm: tr("Install anyway"),
    danger: true,
  });
}
