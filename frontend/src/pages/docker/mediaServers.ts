import { tr } from "../../lib/i18n";

// Media servers (Jellyfin, Plex): GET /api/mediaservers and the plain words
// of its page (MediaServers.tsx).

export interface MediaBind { share?: string; src: string; dst: string; rw?: boolean }
export interface MediaLibrary { name: string; kind: "movies" | "tvshows" | "music" | "photos" | "mixed"; paths: string[]; share: string }
export interface MediaAdvice { mode: "" | "native" | "container"; reason: "installed" | "native" | "unsupported" | "none" }

/** A backup of a media server made by a backup task (GET /api/mediaservers/{id}/backups). */
export interface MediaBackup { task: string; taskName: string; kind: "folder" | "versioned"; point?: string; date: string; path: string }

export interface MediaServer {
  id: string;
  name: string;
  license: string;
  mode: "" | "native" | "container";
  stack?: string;
  port: number;
  running: boolean;
  advice: MediaAdvice;
  nativeSupported: boolean;
  binds: MediaBind[];
  shares: { name: string; path: string }[];
  plan: MediaLibrary[];
  libraries: string[];
  hw: string;
  gpu: boolean;
  setupAt?: string;
  problem?: string;
  migratedFrom?: string;
  canMigrate: boolean;
  admin?: string;
  connected: boolean;
  directory: boolean;
  ldap: boolean;
  accounts: string[];
  claimed: boolean;
}

/** Why this way of installing is advised, in plain words. */
export function adviceText(a: MediaAdvice): string {
  switch (a.reason) {
    case "native": return tr("Advised here: the package from its maker. It needs less memory (no app engine), uses the graphics card directly, starts with the NAS and is updated with the system.");
    case "unsupported": return tr("Its maker publishes no package for this NAS (processor or Debian version): it is installed as an app (container).");
    case "none": return tr("It cannot be installed on this NAS.");
  }
  return "";
}

export function libraryKindLabel(kind: MediaLibrary["kind"]): string {
  return { movies: tr("Films"), tvshows: tr("Series"), music: tr("Music"), photos: tr("Photos"), mixed: tr("Films and series") }[kind] ?? kind;
}

/** Whether the folders chosen differ from the ones it has. */
export function folderChanges(binds: MediaBind[], chosen: Map<string, boolean>): boolean {
  // A folder may be shown at two paths (a moved container's /media too): one row.
  if (new Set(binds.map((b) => b.src)).size !== chosen.size) return true;
  return binds.some((b) => !chosen.has(b.src) || chosen.get(b.src) !== !!b.rw);
}
