// What the agent answers (desktop/internal/agent, engine.Status).

export interface SyncPair {
  id: string;
  local: string;
  remote: string;
  exclude?: string[];
  paused?: boolean;
  encrypted?: boolean;
}

export interface PairStatus {
  id: string;
  local: string;
  remote: string;
  state: "idle" | "syncing" | "paused" | "error" | "brake";
  error?: string;
  pending: number;
  done: number;
  current?: string;
  progress?: number;
  lastSync?: string;
  files: number;
  conflicts: number;
  skipped?: { path: string; reason: string }[];
  links?: number;
  brake?: { localDeletes: number; remoteDeletes: number; files: number; since: string };
}

export interface EngineStatus {
  paused: boolean;
  signedOut: boolean;
  pairs: PairStatus[] | null;
}

export interface AccountConfig {
  server?: string;
  fingerprint?: string;
  user?: string;
  nasName?: string;
  deviceName?: string;
  pairs?: SyncPair[];
  ignore?: string[] | null;
  upKBps?: number;
  downKBps?: number;
  paused?: boolean;
  noNotify?: boolean;
}

export interface Account {
  id: string;
  paired: boolean;
  config: AccountConfig;
  status: EngineStatus;
  /** Problems of the NAS (GET /api/me/badge), read every minute. */
  badge?: BadgeState;
  /** The agent knows how to wake the NAS (Wake-on-LAN, NAS 0.19.1). */
  wake?: boolean;
}

export interface BadgeState {
  /** false: the NAS is older than 0.16.1 (no badge for the app). */
  supported: boolean;
  enabled: boolean;
  /** The things to look at, as the NAS status counts them (NAS 0.21). */
  count: number;
  level?: "ok" | "warning" | "error";
  problems?: { kind: "storage" | "backup" | "update" | string; message: string }[];
  /** Free space, RAID state and last backup of the NAS (NAS 0.21). */
  summary?: BadgeSummary;
  checked?: string;
}

export interface BadgeSummary {
  free: number;
  total: number;
  /** "" or absent for members. */
  raid?: "ok" | "rebuilding" | "degraded" | "failed" | "none" | "";
  lastBackup?: string;
  backups: number;
}

/** The backup of this computer (agent: internal/backup). */
export interface BackupConfig {
  enabled?: boolean;
  dest?: string;
  folders?: { id: string; local: string; name: string; policy?: boolean }[];
  paused?: boolean;
  onBattery?: boolean;
  keepDays?: number;
  everyMin?: number;
  /** Files and folders left out: names (*.iso) or paths (Projects/build). */
  exclude?: string[];
  /** Backups start between these hours only (equal: any time). */
  fromHour?: number;
  toHour?: number;
  /** Earlier copies kept per file at most (0: no limit). */
  keepVersions?: number;
  /** The backup plan of the NAS this computer follows. */
  policy?: BackupPolicy;
}

/** A backup plan set by an administrator of the NAS. */
export interface BackupPolicy {
  id: string;
  name: string;
  rev?: string;
  folders?: string[];
  exclude?: string[];
  everyMin?: number;
  fromHour?: number;
  toHour?: number;
  keepDays?: number;
  keepVersions?: number;
  onBattery?: boolean;
  /** The user cannot turn the backup off, pause it or change its settings. */
  locked?: boolean;
}

/** A backup of this account's computers on the NAS (restore one here). */
export interface BackupSource {
  dest: string;
  name: string;
  current?: boolean;
  folders: string[];
}

export interface BackupStatus {
  running: boolean;
  lastRun?: string;
  lastOk?: string;
  error?: string;
  waiting?: "paused" | "battery" | "signedout" | "window" | "nodest" | string;
  files: number;
  bytes: number;
  pending: number;
  done: number;
  current?: string;
  failed?: string[];
  nextRun?: string;
  versioned: number;
  /** Files in the cloud only (OneDrive, iCloud), left out. */
  cloud?: number;
  /** Files another program kept open (tried again next time). */
  inUse?: number;
}

export interface BackupView {
  config: BackupConfig;
  /** The settings the backup runs with (the plan of the NAS over these). */
  effective: BackupConfig;
  status: BackupStatus;
  suggested: string[];
  computer: string;
  share?: string;
  shared: boolean;
  folders: { id: string; local: string; name: string; missing?: boolean; policy?: boolean }[];
}

export interface BackupItem {
  rel: string;
  nas: string;
  size: number;
  mtime: string;
  deleted?: boolean;
  earlier?: boolean;
}

export interface BackupVersion {
  nas: string;
  until?: string;
  deleted?: boolean;
  size: number;
  mtime: string;
}

/** A plugged phone, camera or memory card (a DCIM folder). */
export interface Volume {
  id: string;
  path: string;
  name: string;
  media: number;
  decision: "ask" | "always" | "never";
  account?: string;
  importing: boolean;
  imported: number;
}

export interface AgentState {
  version: string;
  dir: string;
  home: string;
  sep: string;
  defaultIgnore: string[];
  language: string;
  systemLanguage: string;
  accounts: Account[];
  seq: number;
}

export interface AgentEvent {
  seq: number;
  kind: "notify" | "changed" | "transfer" | "problem" | "backup" | "volume";
  account?: string;
  title?: string;
  body?: string;
  /** The page that deals with it (problem, volume: "storage", "backups", "computer"). */
  page?: string;
  /** Problems not notified on their own. */
  more?: number;
}

export interface Transfer {
  id: string;
  account: string;
  kind: "download" | "upload";
  name: string;
  local: string;
  remote: string;
  size: number;
  done: number;
  files?: number;
  state: "running" | "done" | "error" | "cancelled";
  error?: string;
  started: string;
  ended?: string;
}

/** GET /api/mobile/info of a NAS. */
export interface NasInfo {
  hostname: string;
  version: string;
  features?: string[];
  user?: { username: string; fullName: string; role: "admin" | "user"; twoFactor?: boolean };
}
