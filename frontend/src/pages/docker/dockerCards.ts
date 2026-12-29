// Small computations of the Docker overview and the container cards
// (no React: tested by dockerCards.test.ts).
import type { ContainerStats, Stack } from "../../lib/types";

/** The image of a container as "name" and "version": registry host and
 *  "library/" left out, the tag (or a short digest) as the version. */
export function imageParts(image: string): { name: string; version: string } {
  let ref = image.trim();
  // An image without a name any more (its tag moved to a newer one).
  if (/^sha256:[0-9a-f]+$/.test(ref)) return { name: ref.slice(7, 19), version: "" };
  let version = "";
  const at = ref.indexOf("@");
  if (at >= 0) {
    const digest = ref.slice(at + 1);
    ref = ref.slice(0, at);
    version = digest.replace(/^sha256:/, "").slice(0, 12);
  }
  const slash = ref.lastIndexOf("/");
  const colon = ref.lastIndexOf(":");
  if (colon > slash) {
    if (!version) version = ref.slice(colon + 1);
    ref = ref.slice(0, colon);
  }
  const parts = ref.split("/");
  if (parts.length > 1 && (parts[0].includes(".") || parts[0].includes(":") || parts[0] === "localhost")) parts.shift();
  if (parts.length > 1 && parts[0] === "library") parts.shift();
  return { name: parts.join("/") || image, version: version || "latest" };
}

/** Network speed of each container (bytes per second) between two stats
 *  answers dt seconds apart; a counter that went back (restart) gives 0. */
export function netRates(prev: Record<string, ContainerStats> | undefined, cur: Record<string, ContainerStats>, dt: number): Record<string, { rx: number; tx: number }> {
  const out: Record<string, { rx: number; tx: number }> = {};
  for (const [id, s] of Object.entries(cur)) {
    const p = prev?.[id];
    if (!p || dt <= 0) {
      out[id] = { rx: 0, tx: 0 };
      continue;
    }
    out[id] = { rx: Math.max(0, (s.netRx - p.netRx) / dt), tx: Math.max(0, (s.netTx - p.netTx) / dt) };
  }
  return out;
}

/** Docker's answer to /system/df (the parts that are counted). */
export interface DockerDf {
  LayersSize?: number;
  Volumes?: { UsageData?: { Size?: number } }[] | null;
  Containers?: { SizeRw?: number }[] | null;
  BuildCache?: { Size?: number }[] | null;
}

/** Room taken by Docker: images, containers' own changes, volumes and build cache
 *  (Docker gives -1 for a size it did not measure). */
export function dockerDataSize(df: DockerDf | undefined): number {
  if (!df) return 0;
  const pos = (n: number | undefined) => (n && n > 0 ? n : 0);
  let n = pos(df.LayersSize);
  for (const v of df.Volumes ?? []) n += pos(v.UsageData?.Size);
  for (const c of df.Containers ?? []) n += pos(c.SizeRw);
  for (const b of df.BuildCache ?? []) n += pos(b.Size);
  return n;
}

/** A container's processor use (100 % = one core) as a share of the whole NAS. */
export function nasShare(cpuPercent: number, ncpu: number | undefined): number {
  const n = ncpu && ncpu > 0 ? ncpu : 1;
  return Math.max(0, Math.min(100, (cpuPercent || 0) / n));
}

/** Projects (compose stacks) with at least one container running, and all of them. */
export function projectCounts(stacks: Stack[]): { running: number; total: number } {
  return { running: stacks.filter((s) => s.status !== "stopped").length, total: stacks.length };
}

/** The switch of a card is on for a container that runs (or is paused, or restarting). */
export const switchOn = (state: string) => state === "running" || state === "paused" || state === "restarting";

/** A container's state chip: its tone and plain words. */
export function stateTone(state: string): "ok" | "warn" | "danger" | "neutral" {
  switch (state) {
    case "running": return "ok";
    case "paused":
    case "restarting": return "warn";
    case "dead": return "danger";
    default: return "neutral";
  }
}

/** Adds DATA_DIR=<folder> to a project's .env text unless it sets DATA_DIR
 *  already (same rule as the server, api/h_apps0260.go envWithDataDir). */
export function withDataDir(env: string, folder: string): string {
  if (!folder) return env;
  for (const raw of env.split("\n")) {
    const l = raw.trim().replace(/^export /, "").trim();
    const eq = l.indexOf("=");
    if (eq > 0 && l.slice(0, eq).trim() === "DATA_DIR") return env;
  }
  return `${env && !env.endsWith("\n") ? env + "\n" : env}DATA_DIR=${folder}\n`;
}

/** The example compose file of a new project: one small web server whose
 *  files are in the project's data folder, owned by the account (PUID/PGID). */
export function exampleCompose(ids: { uid: number; gid: number } | null, folder: string): string {
  const dir = folder ? "${DATA_DIR}" : "/srv/strata/web";
  return `services:
  web:
    image: nginx:alpine
    restart: unless-stopped
    ports:
      - "8081:80"
    environment:
      - PUID=${ids?.uid ?? 1000}
      - PGID=${ids?.gid ?? 1000}
      - TZ=\${TZ:-UTC}
    volumes:
      - ${dir}/html:/usr/share/nginx/html:ro
`;
}
