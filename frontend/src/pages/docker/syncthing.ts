import { tr } from "../../lib/i18n";

// Syncthing as a package (GET /api/syncthing) and the plain words of its
// page (Syncthing.tsx).

export interface SyncthingBind { share?: string; src: string; dst: string; rw?: boolean }
export interface SyncthingFolder { id: string; label: string; path: string; type: string; share?: string; devices: number }
export interface SyncthingDevice { id: string; name: string; connected: boolean }
export interface SyncthingPending { deviceID: string; name: string; address: string }

export interface SyncthingState {
  installed: boolean;
  supported: boolean;
  container?: string;
  running: boolean;
  version?: string;
  deviceID?: string;
  binds: SyncthingBind[];
  shares: { name: string; path: string }[];
  folders: SyncthingFolder[];
  devices: SyncthingDevice[];
  pending: SyncthingPending[];
  guiPort: number;
  setupAt?: string;
  problem?: string;
  migratedFrom?: string;
  canMigrate: boolean;
}

/** How a folder syncs, in plain words. */
export function folderTypeLabel(type: string): string {
  switch (type) {
    case "sendreceive": return tr("Both ways");
    case "sendonly": return tr("From the NAS only");
    case "receiveonly": return tr("To the NAS only");
    case "receiveencrypted": return tr("Encrypted copy");
  }
  return type;
}

/** Whether the folders chosen differ from the ones it has. */
export function syncFolderChanges(binds: SyncthingBind[], chosen: Map<string, boolean>): boolean {
  if (new Set(binds.map((b) => b.src)).size !== chosen.size) return true;
  return binds.some((b) => !chosen.has(b.src) || chosen.get(b.src) !== !!b.rw);
}

/** A device ID as Syncthing writes it, from what was typed or pasted ("" when it cannot be one). */
export function normalizeDeviceID(s: string): string {
  const raw = s.replace(/[\s-]/g, "").toUpperCase();
  if (!/^[A-Z2-7]{56}$/.test(raw)) return "";
  return raw.match(/.{7}/g)!.join("-");
}

/** The first group of a device ID, as Syncthing shows it in short. */
export const shortID = (id: string) => id.split("-")[0] ?? id;
