import type { TLSTrust } from "../components/TLSTrust";
import type { FileLock } from "./filelock";
export interface Me {
  username: string;
  fullName: string;
  role: "admin" | "user";
  twoFactor?: boolean;
  /** Interface language last reported by a browser (PUT /api/me/lang). */
  lang?: string;
  twoFactorPrompt?: TwoFactorPrompt;
  /** Account created by an identity provider, without a password yet. */
  noPassword?: boolean;
  /** Where the first-run wizard stands, for an administrator while it is not finished (store.SetupState). */
  setup?: SetupState;
  /** Interface level and the advanced features in use (api/h_uilevel.go). */
  ui?: UIInfo;
  /** The password must be changed before anything else: asked by an administrator ("required") or "expired" (passpolicy.go). */
  passwordChange?: "required" | "expired";
  /** When the password expires, once the warning period has begun. */
  passwordExpires?: string;
}

/** Interface level of the NAS: simple hides the expert features not in use. */
export interface UIInfo {
  level: "simple" | "advanced";
  /** Advanced features in use on this NAS (shown in simple mode too); administrators only. */
  inUse: string[];
  /** An assistant provider is configured. */
  assistant: boolean;
  /** Built-in apps turned off by an administrator (notes…). */
  appsOff?: string[];
  /** StrataOS apps not installed (App Center): out of every menu, administrators' too. */
  notInstalled?: string[];
  /** Experimental features offered (Settings → Experimental features); off by default. */
  experimental?: boolean;
}

/** The first-run wizard after the account: next step (2 storage, 3 folders, 4 services, 5 summary). */
export interface SetupState {
  step: number;
  done?: boolean;
  postponed?: boolean;
  volumePath?: string;
  /** The job creating the wizard's storage, followed again after a reload. */
  storageJob?: string;
}

/** Setup step of administrators without a second factor (api/h_access.go). */
export interface TwoFactorPrompt {
  show: boolean;
  canPostpone: boolean;
  required: boolean;
  /** Only a security key or a passkey satisfies the policy. */
  keyRequired?: boolean;
  enforced: boolean;
  deadline?: string;
  postponedUntil?: string;
}

export interface Job {
  id: string;
  type: string;
  title: string;
  user: string;
  status: "running" | "success" | "failed" | "cancelled";
  progress: number;
  error?: string;
  /** The raw technical text behind a plain error, shown under "Technical details". */
  errorDetail?: string;
  started: string;
  finished?: string;
  log?: string;
  /** The lines of the log written by the server as a key and its arguments, to translate (lib/i18n.ts jobLog). */
  logKeys?: { line: number; lines?: number; key: string; args?: string[] }[];
  /** Whether an administrator may stop it now; cancelReason says why not. */
  cancellable?: boolean;
  cancelReason?: string;
  cancelledBy?: string;
}

export interface BlockDevice {
  name: string;
  path: string;
  type: string;
  size: number;
  model: string;
  serial: string;
  vendor: string;
  rotational: boolean;
  transport: string;
  fsType: string;
  label: string;
  uuid: string;
  mountpoints: string[];
  removable: boolean;
  children?: BlockDevice[];
  kind?: string;
  system?: boolean;
  usage?: string;
  usedBy?: string;
  /** What uses the disk right now (not a leftover signature): mounted | swap | raid | lvm | zfs | holder. */
  activeUse?: string;
  activeBy?: string;
  /** A data partition of a disk that also holds the system: that disk. */
  dataOf?: string;
}

export interface Disk extends BlockDevice {
  temperature: number;
  /** The overall SMART test passes (no failure); early signs of wear are in warnings. */
  healthy: boolean | null;
  warnings?: string[];
  powerOnHours: number;
  standby?: boolean;
  /** The verdict of the disk health assistant, from the SMART history. */
  health?: DiskVerdict;
  /** Where it is plugged in: sata:N, sas:N, nvme:N or usb. */
  port?: string;
}

/** Disk health verdict (api/disk_health.go): reason is a server text key, args its arguments. */
export interface DiskVerdict {
  level: "unknown" | "ok" | "watch" | "soon" | "now";
  reason: string;
  args?: string[];
  /** The history value the reason is about: sectors, me, us, sp, crc, tp, poh. */
  field?: string;
}

export interface SmartInfo {
  device: string;
  available: boolean;
  enabled: boolean;
  passed: boolean | null;
  model: string;
  serial: string;
  firmware: string;
  capacity: number;
  temperature: number;
  powerOnHours: number;
  powerCycles: number;
  attributes: { id: number; name: string; value: number; worst: number; thresh: number; raw: string; failed?: string }[];
  nvme?: Record<string, unknown>;
  messages?: string[];
  warnings?: string[];
}

export interface RaidArray {
  name: string;
  device: string;
  label: string;
  level: string;
  size: number;
  state: string;
  health: "healthy" | "degraded" | "rebuilding" | "failed" | "inactive";
  uuid: string;
  raidDevices: number;
  activeDevices: number;
  failedDevices: number;
  spareDevices: number;
  chunkSize?: string;
  members: { device: string; raidDevice: number; state: string }[];
  syncAction?: string;
  /** The first synchronisation of a new array (health "healthy": usable already). */
  initialSync?: boolean;
  syncProgress?: number;
  syncFinish?: string;
  syncSpeed?: string;
  fsType?: string;
  usedBy?: string;
}

export interface Usage {
  total: number;
  used: number;
  free: number;
}

/** A SMART self-test of a disk (0.24): from a disk test plan or "Test now". */
export interface SmartResult {
  id: string;
  /** The disk across reboots: serial number, else its stable path. */
  disk: string;
  device: string;
  model?: string;
  serial?: string;
  kind: "short" | "long";
  plan?: string;
  planName?: string;
  started: string;
  ended?: string;
  status: "running" | "passed" | "failed" | "aborted" | "skipped" | "unsupported";
  message?: string;
}

/** What ejecting an external disk involves (GET /api/storage/eject). */
export interface EjectPlan {
  device: string;
  name: string;
  mounts: string[];
  volumes: string[];
  /** What the eject stops (asked first). */
  uses: { kind: "share" | "app"; name: string }[];
  /** Scheduled backups to the disk: they wait until it is back. */
  waiting: string[];
  /** Why it cannot be ejected now. */
  blocked?: string;
  /** The folder to open in Files. */
  files?: string;
}

export interface Volume {
  id: string;
  name: string;
  devices: string[];
  fsType: string;
  uuid: string;
  mountPoint: string;
  profile?: string;
  managedVg?: string;
  createdAt: string;
  mounted: boolean;
  usage: Usage;
  shares: string[];
  health: string;
  /** A Btrfs volume on several disks with one of them gone (api/btrfs_missing.go). */
  missing?: VolumeMissing;
  /** On a USB disk (a backup disk), apart from the data volumes. */
  usb?: boolean;
  /** Its own low-space warning, in % (none: the one of the NAS). */
  fullPct?: number;
}

export interface VolumeMissing {
  missing: number;
  total: number;
  /** What is known of the missing disks (recorded while they were there). */
  disks: { devid: number; serial?: string; model?: string; size?: number }[];
  profile?: string;
  /** Devices the profile can lose (-1: unknown). */
  tolerates: number;
  /** A degraded mount can work. */
  canMount: boolean;
  mounted: boolean;
  /** Group of the replacement wizard. */
  group: string;
}

export interface BtrfsInfo {
  mountPoint: string;
  label: string;
  uuid: string;
  devices: { id: number; path: string; size: number; used: number }[];
  dataProfile: string;
  metaProfile: string;
  size: number;
  used: number;
  freeEstimated: number;
  subvolumes: { id: number; path: string; snapshot: boolean; readOnly: boolean; lockedUntil?: number }[];
  scrub: string;
  balance: string;
}

export interface ZDataset {
  name: string;
  type: string;
  used: number;
  avail: number;
  refer: number;
  mountpoint: string;
  compression: string;
  quota: number;
  creation?: number;
  lockedUntil?: number;
}

export interface ZPool {
  name: string;
  size: number;
  alloc: number;
  free: number;
  fragmentation: string;
  capacity: string;
  dedup: string;
  health: string;
  status?: string;
  datasets?: ZDataset[];
  problems?: { device: string; state: string; was?: string }[];
  /** Scrub or resilver running now. */
  scan?: { kind: "scrub" | "resilver"; progress: number; eta?: number };
}

export interface VG {
  name: string;
  size: number;
  free: number;
  pvCount: number;
  lvCount: number;
  pvs: { name: string; vg: string; size: number; free: number }[];
  lvs: { name: string; vg: string; path: string; size: number; attr: string; type: string; origin?: string; fsType?: string; snapshot: boolean; cache?: LVCache }[];
}

export interface User {
  username: string;
  fullName: string;
  email: string;
  role: "admin" | "user";
  disabled: boolean;
  ssh: boolean;
  docker: boolean;
  groups: string[];
  createdAt: string;
  twoFactor?: boolean;
  passkeys?: number;
  source?: string;
  /** A new password is asked at the next sign-in. */
  mustChange?: boolean;
  /** Under the expiry rule: "expired", or "soon" (warning period); when. */
  passwordState?: "expired" | "soon";
  passwordExpires?: string;
}

export interface Group {
  name: string;
  gid: number;
  members: string[];
  system: boolean;
}

export type Perm = "rw" | "ro" | "none";

export interface Share {
  name: string;
  path: string;
  description: string;
  smb: boolean;
  nfs: boolean;
  guest: boolean;
  browseable: boolean;
  recycleBin: boolean;
  timeMachine: boolean;
  timeMachineMaxGb?: number;
  permissions: Record<string, Perm>;
  nfsClients: string;
  nfsOptions: string;
  quotaGb?: number;
  quotaBlock?: boolean;
  quotaFull?: boolean;
  used?: number;
  createdAt?: string;
  encrypted?: boolean;
  locked?: boolean;
  frozen?: boolean;
}

export interface Sample {
  t: number;
  cpu: number;
  memUsed: number;
  memTotal: number;
  netRx: number;
  netTx: number;
  diskRead: number;
  diskWrite: number;
}

export interface SystemInfo {
  hostname: string;
  os: string;
  kernel: string;
  arch: string;
  cpuModel: string;
  cores: number;
  memTotal: number;
  swapTotal: number;
  swapFree: number;
  uptime: number;
  bootTime: string;
  load: [number, number, number];
  timezone: string;
  temps: { label: string; value: number }[];
  version: string;
  vendor: string;
  product: string;
}

export interface Overview {
  disks: number;
  raids: number;
  pools: number;
  users: number;
  shares: number;
  containers: { running: number; total: number };
  volumes: { name: string; kind: string; mountPoint: string; total: number; used: number; free: number; health: string; usb?: boolean }[];
  alerts: { level: "error" | "warning"; message: string; replace?: { disk?: string; group?: string; member?: string }; id?: string; known?: boolean }[];
  /** "Is everything OK?": the same answer for the Overview, the widget and the bell (api/status.go). */
  status: HomeStatus;
}

export interface StatusItem {
  level: "error" | "warning";
  /** English server text, {0}… are args. */
  key: string;
  args?: string[];
  /** The page that deals with it. */
  action?: string;
  area: string;
  known?: boolean;
}

export interface HomeStatus {
  level: "ok" | "warning" | "error";
  items: StatusItem[];
  space: { free: number; total: number };
  protection?: { copies: number; tasks: number; lastSuccess?: string; ruleMet?: boolean; notCounting?: { name: string; why: string }[] };
  updates?: "uptodate" | "auto" | "available" | "restart" | "failed";
  remote?: string[];
  /** Work in progress, not counted (a new RAID array synchronising for the first time). */
  notes?: StatusItem[];
}

export interface Container {
  Id: string;
  Names: string[];
  Image: string;
  ImageID: string;
  Command: string;
  Created: number;
  State: string;
  Status: string;
  Ports: { IP?: string; PrivatePort: number; PublicPort?: number; Type: string }[];
  Labels: Record<string, string>;
  Mounts: { Type: string; Source: string; Destination: string; RW: boolean }[];
}

export interface ContainerHealth {
  id: string;
  name: string;
  status: string;
  restartCount: number;
  startedAt: string;
  reason: string;
  lastLogs: string;
}

export interface ContainerStats {
  cpuPercent: number;
  memUsage: number;
  memLimit: number;
  netRx: number;
  netTx: number;
  blockRead: number;
  blockWrite: number;
  pids: number;
}

export interface DockerImage {
  Id: string;
  RepoTags: string[] | null;
  RepoDigests: string[] | null;
  Created: number;
  Size: number;
  Containers: number;
}

export interface Stack {
  name: string;
  status: "running" | "partial" | "stopped";
  services: number;
  running: number;
  app?: string;
  custom?: CustomApp;
  modifiedAt: string;
}

/** Metadata of a stack shown in the App Center under "My apps". */
export interface CustomApp {
  name: string;
  description?: string;
  icon?: string;
  webPort?: number;
}

export interface CustomAppEntry extends CustomApp {
  stack: string;
  status: Stack["status"];
}

/** Per-app exposure choice: local (default), NAS reverse proxy domain, or Cloudflare Tunnel. */
export interface AppExposure {
  mode: "local" | "domain" | "tunnel";
  url?: string;
  status: "ok" | "proxy-off" | "tunnel-down" | "cert-error";
  host?: string;
  sso?: boolean;
  lanOnly?: boolean;
  allowedIPs?: string[];
  localUrl?: string;
}

export interface ExposureMeta {
  ssoConfigured: boolean;
  tunnelConfigured: boolean;
  tunnelConnected: boolean;
  proxyEnabled: boolean;
  proxyRunning: boolean;
}

export interface AppStoreData {
  apps: App[];
  installed: Record<string, string>;
  ports: Record<string, string>;
  /** HTTPS domain already published for a stack (by stack name); absent = plain HTTP port. */
  urls?: Record<string, string>;
  /** Exposure of every installed stack, by stack name. */
  exposure?: Record<string, AppExposure>;
  exposureMeta?: ExposureMeta;
  /** Defaults taken from other installed apps (passwords: "" = filled in by the server). */
  linked?: Record<string, Record<string, string>>;
  custom?: CustomAppEntry[];
}

export interface AppVar {
  key: string;
  label: string;
  default: string;
  type: "text" | "port" | "path" | "password" | "device";
  from?: string;
  length?: number;
}

export interface App {
  id: string;
  name: string;
  category: string;
  description: string;
  /** What to know before installing (a first password, a device to plug in…). */
  before?: string;
  /** SPDX identifier, or "proprietary" (closed source). */
  license?: string;
  icon: string;
  webPort: string;
  vars: AppVar[];
  compose: string;
}

export interface FileEntry {
  name: string;
  path: string;
  dir: boolean;
  size: number;
  mode: string;
  modTime: string;
  link: boolean;
  /** An end-to-end encrypted sync folder (contents readable only by the desktop app). */
  encrypted?: boolean;
  /** Its lock (lib/filelock.ts), the people with it open over SMB, its label IDs. */
  lock?: FileLock;
  openBy?: string[];
  labels?: string[];
  /** Kept in the cloud by cloud tiering: brought back when opened. */
  offline?: boolean;
}

export interface Service {
  unit: string;
  name: string;
  description: string;
  active: string;
  sub: string;
  enabled: string;
  loaded: boolean;
}

export interface LogEntry {
  time: number;
  unit: string;
  priority: number;
  message: string;
  ident: string;
}

export interface StrataEvent {
  time: string;
  level: "info" | "warning" | "error";
  category: string;
  message: string;
  user?: string;
}

export type NotifyChannelId = "email" | "telegram" | "ntfy" | "webhook" | "mobile";
export type NotifyLevel = "" | "info" | "warning" | "error";

// Zero values (as saved before 0.6.0) mean enabled, every level.
export interface NotifyChannel {
  disabled?: boolean;
  minLevel?: NotifyLevel;
}

export interface QuietHours {
  enabled?: boolean;
  start?: string;
  end?: string;
  silenceAll?: boolean;
}

export interface Settings {
  workgroup: string;
  serverString: string;
  sessionHours: number;
  /** Plain-HTTP access to the interface: "" | "local" (default) | "any" | "https". */
  webHttp?: string;
  volumeFullPct?: number;
  alertRemindDays?: number;
  cpuAlertPct?: number;
  memAlertPct?: number;
  resourceProfile?: "" | "low" | "normal";
  backgroundIndex?: "" | "on" | "off";
  noNetbios?: boolean;
  spotlightOff?: boolean;
  webhookUrl: string;
  smtpHost: string;
  smtpPort: number;
  smtpSecurity: string;
  smtpUser: string;
  smtpPassword: string;
  smtpFrom: string;
  notifyEmail: string;
  telegramToken?: string;
  telegramChatId?: string;
  monthlyReport?: boolean;
  /** Health report: weekly | monthly | off ("" follows monthlyReport). */
  report?: string;
  metricsToken?: string;
  /** Language of the messages sent by the NAS; "" = notifyLangAuto (first administrator's). */
  notifyLang?: string;
  /** Read only: the language used while notifyLang is "". */
  notifyLangAuto?: string;
  ntfyUrl?: string;
  ntfyToken?: string;
  /** Certificates of a self-hosted webhook, ntfy or mail server (components/TLSTrust). */
  webhookTls?: TLSTrust;
  ntfyTls?: TLSTrust;
  smtpTls?: TLSTrust;
  notifyChannels?: Partial<Record<NotifyChannelId, NotifyChannel>>;
  quietHours?: QuietHours;
  /** Kinds of notifications turned off (components/NotificationKinds). */
  notifyKindsOff?: string[];
  smbMinProtocol: string;
  trashDays: number;
  /** Conversational assistant: OpenAI-compatible endpoint (base URL), key and
   * model, or a connected ChatGPT account (the tokens are never returned: the
   * settings answer carries only the masked values and the account email). */
  assistantUrl?: string;
  assistantKey?: string;
  assistantModel?: string;
  /** "" (endpoint) | "chatgpt" | "oauth:<id>" (account sign-in, device flow). */
  assistantProvider?: string;
  /** Let a thinking model (qwen3…) reason before answering; off by default. */
  assistantThink?: boolean;
  assistantLight?: string;
  chatgptEmail?: string;
  chatgptExpires?: string;
  /** Several AI providers (0.15.6), edited with /api/assistant/providers. */
  assistantProviders?: AssistantProvider[];
  assistantDefault?: string;
  /** Monthly assistant token quota: 0 = unlimited; per-account overrides. */
  assistantQuotaDefault?: number;
  assistantQuotas?: Record<string, number>;
  oauthProvider?: string;
  oauthClientId?: string;
  oauthEmail?: string;
  oauthExpires?: string;
  /** OpenSubtitles account used by the "Fetch subtitles" button of the video
   * player (the key and password come back masked). */
  osApiKey?: string;
  osUser?: string;
  osPass?: string;
  /** Preferred subtitle languages, comma separated, most preferred first. */
  subLangs?: string;
}

export interface ScheduleRun {
  started: string;
  duration: number;
  status: "success" | "failed" | "stopped";
  message: string;
  /** The raw technical text behind a plain failure message. */
  detail?: string;
  manual?: boolean;
  /** What a successful backup saved (0.19). */
  files?: { new: number; changed: number; added: number; folders?: number };
}

export interface Schedule {
  id: string;
  name: string;
  type: "snapshot" | "scrub" | "smart" | "appupdate" | "antivirus" | "action" | "report";
  avAction?: "report" | "quarantine";
  action?: "start" | "stop" | "restart" | "pause" | "resume" | `limit:${number}` | string;
  /** Type "report": what the assistant summarizes in its scheduled report. */
  prompt?: string;
  cron: string;
  enabled: boolean;
  targetKind: "zfs" | "btrfs" | "lvm" | "mdadm" | "disks" | "stacks" | "path" | "vm" | "lxc" | "docker" | "downloads";
  target: string;
  subvolume?: string;
  recursive?: boolean;
  keepCount?: number;
  keepDays?: number;
  // Calendar retention: the newest snapshot of each of the last N hours, days, weeks, months.
  keepHourly?: number;
  keepDaily?: number;
  keepWeekly?: number;
  keepMonthly?: number;
  lockDays?: number;
  smartTest?: "short" | "long";
  createdAt?: string;
  history: ScheduleRun[];
  nextRun?: string | null;
  running?: boolean;
  /** Made by the recommended maintenance plan (setup wizard). */
  recommended?: boolean;
}

export interface ScheduleTarget {
  kind: Schedule["targetKind"];
  value: string;
  label: string;
  subvolumes?: string[];
}

export interface MigrationRun {
  started: string;
  duration: number;
  status: "success" | "failed" | "stopped";
  message: string;
  manual?: boolean;
  files?: number;
  bytes?: number;
}

export interface Migration {
  id: string;
  name: string;
  kind: "smb" | "nfs" | "rsync";
  host: string;
  share: string;
  path?: string;
  port?: number;
  user?: string;
  password?: string;
  dest: string;
  delete?: boolean;
  cron?: string;
  enabled: boolean;
  createdAt: string;
  history: MigrationRun[];
  running?: boolean;
  nextRun?: string;
}

export interface RoutineAction {
  kind: "notify" | "webhook" | "snapshot" | "backup" | "vm" | "lxc" | "docker" | "app-update";
  message?: string;
  url?: string;
  /** What a NAS action works on: snapshot or backup task ID, VM, container or app name. */
  target?: string;
  /** vm, lxc, docker: start or stop. */
  op?: "start" | "stop";
}

export interface Routine {
  id: string;
  name: string;
  enabled: boolean;
  trigger: "cpu" | "mem" | "volume-full" | "disk-failed" | "disk-weak" | "backup-failed";
  value?: number;
  target?: string;
  actions: RoutineAction[];
  cooldown?: number;
  lastFired?: string;
}

export interface BackupTask {
  /** Certificate of an S3 endpoint or REST server (components/TLSTrust). */
  tlsCert?: string;
  tlsFingerprint?: string;
  tlsInsecure?: boolean;
  id: string;
  name: string;
  kind: "rsync" | "restic" | "zfs" | "sync";
  sources: string[];
  // Pull from another NAS: "" = this NAS.
  sourceType?: "" | "ssh" | "rsyncd" | "smb";
  remotePassword?: string;
  /** Password authentication to the SSH server (empty: the NAS's key). */
  sshPassword?: string;
  domain?: string;
  bwLimit?: string;
  versions?: boolean;
  keepDays?: number;
  synced?: boolean;
  destType: "local" | "ssh" | "sftp" | "s3" | "rest" | "strataos" | "datastore";
  // Backup repository of a "datastore" destination (pages/system/Datastores.tsx).
  datastore?: string;
  vaultUrl?: string;
  vaultToken?: string;
  vaultCert?: string;
  appendOnly?: boolean;
  destPath: string;
  host?: string;
  user?: string;
  port?: number;
  s3Endpoint?: string;
  accessKey?: string;
  secretKey?: string;
  password?: string;
  delete?: boolean;
  excludes?: string[];
  recursive?: boolean;
  keepLast?: number;
  keepHourly?: number;
  keepDaily?: number;
  keepWeekly?: number;
  keepMonthly?: number;
  keepYearly?: number;
  cron: string;
  enabled: boolean;
  history: ScheduleRun[];
  nextRun?: string | null;
  running?: boolean;
  /** Job of the run in progress, to stop it. */
  jobId?: string;
  // Virtual machines backed up with the folders (see pages/system/BackupVMs.tsx).
  vms?: string[];
  // LXC containers backed up with the folders (lxc/<name>.tar.zst at the destination).
  containers?: string[];
  vmMode?: "" | "snapshot" | "suspend" | "shutdown";
  /** Docker compose stacks backed up with the folders; stackMode "live" copies them running. */
  stacks?: string[];
  stackMode?: "" | "live";
  /** Media servers installed as packages (Jellyfin, Plex) backed up with the folders; stopped during the copy unless stackMode is "live". */
  mediaServers?: string[];
  // The destination is kept away from the NAS (USB disk taken home).
  offsite?: boolean;
  restoreTest?: { time: string; status: "success" | "failed"; files: number; verified: number; bytes: number; message: string };
}

export interface ResticSnapshot {
  id: string;
  short_id: string;
  time: string;
  paths: string[];
  hostname: string;
  summary?: { total_bytes_processed: number; total_files_processed: number };
}

export interface QuotaTarget {
  kind: "ext4" | "xfs" | "zfs" | "btrfs";
  target: string;
  name: string;
  mountPoint: string;
  enabled: boolean;
  supported: boolean;
}

export interface UserQuota extends QuotaTarget {
  used: number;
  limit: number;
}

export type LinkUpload = { time: string; name: string; size: number; guest?: string; email?: string };
export type ShareLink = {
  id: string; owner: string; path?: string; album?: string; dir: boolean; download: boolean; upload: boolean;
  expires?: string; maxDownloads?: number; downloads: number; uploads: number; created: string; lastUsed?: string;
  password: boolean; name: string;
  state: "active" | "expired" | "exhausted" | "full";
  title?: string; message?: string; askGuest?: "" | "optional" | "required"; guestFolders?: boolean;
  maxFileBytes?: number; maxTotalBytes?: number; receivedBytes?: number; notify?: boolean;
  views?: number; lastView?: string; lastDownload?: string; lastUpload?: string; uploadLog?: LinkUpload[];
};

export type LVCache = { mode: string; device?: string; usedPercent: number; dirtyBlocks: number; readHits: number; readMisses: number; writeHits: number; writeMisses: number };

/** One AI provider of the assistant: an OpenAI-compatible endpoint (cloud key
 * or local Ollama) or a ChatGPT account; secrets come back masked. */
export interface AssistantProvider {
  id: string;
  name: string;
  kind: "endpoint" | "chatgpt";
  url?: string;
  key?: string;
  model?: string;
  think?: boolean;
  light?: string;
  chatgptEmail?: string;
  chatgptExpires?: string;
  chatgptRefresh?: string;
}

/** Download manager (aria2): one download of the queue. */
export interface DlItem {
  gid: string;
  status: "active" | "waiting" | "paused" | "error" | "complete" | "removed";
  totalLength: number;
  completedLength: number;
  uploadLength: number;
  downloadSpeed: number;
  uploadSpeed: number;
  dir: string;
  errorCode?: string;
  errorMessage?: string;
  infoHash?: string;
  files: { path: string; length: number; completedLength: number; selected: string }[];
  bittorrent?: { info?: { name?: string } };
}

/** GET /api/downloads: the queue, the global stats and the settings. */
export interface DlState {
  installed: boolean;
  running: boolean;
  stats: { numActive: string; numWaiting: string; numStopped: string; downloadSpeed: string; uploadSpeed: string } | null;
  active: DlItem[];
  waiting: DlItem[];
  stopped: DlItem[];
  settings: DlSettings;
}

export interface DlFeed { url: string; dir?: string; filter?: string; enabled?: boolean }

export interface DlSettings {
  enabled?: boolean;
  dir?: string;
  maxConcurrent?: number;
  downloadLimit?: number;
  uploadLimit?: number;
  nightLimit?: number;
  nightStart?: string;
  nightEnd?: string;
  useYtdlp?: boolean;
  feeds?: DlFeed[];
}

export interface DlSettingsInfo { settings: DlSettings; installed: boolean; ytdlpInstalled: boolean; running: boolean }
