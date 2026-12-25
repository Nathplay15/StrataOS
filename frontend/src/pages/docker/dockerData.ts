// Moving Docker's data (and the apps' data folders) to another volume:
// types of /api/docker/data and the helpers of the page.

export type DockerVolume = { path: string; name: string; fs?: string; free: number };
export type DockerAppFolder = { from: string; to?: string; stacks: string[] };

export type DockerData = {
  installed: boolean;
  /** Docker's folder (data-root). */
  root: string;
  /** The volume holding it ("" = the system disk). */
  rootVolume: string;
  /** Where new apps keep their data. */
  appsVolume: string;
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
};

/** The volumes something can move to: every volume but the one that
 *  already holds Docker and all the apps' folders. */
export function moveTargets(d: DockerData): DockerVolume[] {
  return d.volumes.filter((v) => v.path !== d.rootVolume || d.apps.some((a) => !a.from.startsWith(v.path + "/")));
}

/** The volume a move proposes first: another than Docker's own, the one
 *  with the most free space. */
export function defaultTarget(d: DockerData): string {
  const t = [...moveTargets(d)].sort((a, b) => b.free - a.free);
  return (t.find((v) => v.path !== d.rootVolume) ?? t[0])?.path ?? "";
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
