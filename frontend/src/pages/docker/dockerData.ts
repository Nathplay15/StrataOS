// Moving Docker's data (and the apps' data folders) to another volume:
// types of /api/docker/data and the helpers of the page.

export type DockerVolume = { path: string; name: string; fs?: string; free: number; /** The system disk (a move back there). */ system?: boolean };

/** The target of a move back to the system disk. */
export const SYSTEM_TARGET = "system";
export type DockerAppFolder = { from: string; to?: string; stacks: string[] };

export type DockerData = {
  installed: boolean;
  /** Docker's folder (data-root). */
  root: string;
  /** The volume holding it ("" = the system disk). */
  rootVolume: string;
  /** Where new apps keep their data. */
  appsVolume: string;
  /** Docker's folder on the system disk (/var/lib/docker) and the room there. */
  systemRoot?: string;
  systemFree?: number;
  /** Where the apps' folders go on a move back to the system disk ("" = the system disk). */
  defaultAppsVolume?: string;
  apps: DockerAppFolder[];
  volumes: DockerVolume[];
  oldCopy: { path: string; size: number }[];
  moving: boolean;
  deleting?: boolean;
  movedAt?: string;
};

/** What a move would do (POST /api/docker/data/check). */
export type DockerMovePlan = {
  volume: string;
  /** Back to the system disk. */
  system?: boolean;
  from: string;
  to: string;
  apps: DockerAppFolder[] | null;
  size: number;
  need: number;
  free: number;
  /** Seconds the apps stay stopped (about). */
  estimate: number;
  stacks: string[] | null;
  others: number;
  backups?: string[] | null;
  /** Back to the system disk, apps' folders going to a data volume: that volume and its room. */
  appsVolume?: string;
  appsNeed?: number;
  appsFree?: number;
};

/** The volumes something can move to: every volume but the one that
 *  already holds Docker and all the apps' folders, then the system disk
 *  when Docker's folder is elsewhere (not offered with `apps`: the App
 *  Center moves the apps between volumes only). */
export function moveTargets(d: DockerData, apps = false): DockerVolume[] {
  const out = d.volumes.filter((v) => v.path !== d.rootVolume || d.apps.some((a) => !a.from.startsWith(v.path + "/")));
  if (!apps && d.systemRoot && d.root !== d.systemRoot) out.push({ path: SYSTEM_TARGET, name: "", free: d.systemFree ?? 0, system: true });
  return out;
}

/** The volume a move proposes first: another than Docker's own, the one
 *  with the most free space; the system disk only when it is the only one. */
export function defaultTarget(d: DockerData, apps = false): string {
  const t = moveTargets(d, apps).sort((a, b) => b.free - a.free);
  return (t.find((v) => v.path !== d.rootVolume && !v.system) ?? t.find((v) => !v.system) ?? t[0])?.path ?? "";
}

/** The name of a volume, or "" for the system disk. */
export function volumeName(d: DockerData, path: string): string {
  return d.volumes.find((v) => v.path === path)?.name ?? (path ? path.split("/").pop() ?? path : "");
}

/** The estimate rounded up to whole minutes (at least 2). */
export function estimateMinutes(seconds: number): number {
  return Math.max(2, Math.ceil(seconds / 60));
}

/** The total size of the old copy. */
export function oldCopySize(d: DockerData): number {
  return d.oldCopy.reduce((n, c) => n + (c.size || 0), 0);
}
