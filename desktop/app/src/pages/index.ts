// The pages of the window, in the order of the side bar.
import { AppWindow, ArrowUpDown, Bell, Bot, Clapperboard, Laptop, Music, DatabaseBackup, FolderOpen, FolderSync, Globe, HardDrive, Home, Image, Link2, type LucideIcon, Monitor, RefreshCw, Settings as SettingsIcon, Share2, ShieldCheck, Tv, Users as UsersIcon } from "lucide-react";
import type { PageComponent } from "../lib/nav";
import { t } from "../lib/i18n";
import { OverviewPage } from "./Overview";
import { FilesPage } from "./Files";
import { PhotosPage } from "./Photos";
import { LinksPage } from "./Links";
import { SyncPage } from "./Sync";
import { TransfersPage } from "./Transfers";
import { StoragePage } from "./Storage";
import { SharesPage } from "./Shares";
import { UsersPage } from "./Users";
import { AppsPage } from "./Apps";
import { VmsPage } from "./Vms";
import { BackupsPage } from "./Backups";
import { UpdatesPage } from "./Updates";
import { SecurityPage } from "./Security";
import { NotificationsPage } from "./Notifications";
import { WebPage } from "./Web";
import { SettingsPage } from "./Settings";
import { ComputerPage } from "./Computer";
import { CinemaPage } from "./Cinema";
import { MusicPage } from "./Music";
import { AssistantPage } from "./Assistant";
import { TvPage } from "./Tv";
import type { Feature } from "../lib/features";

export type PageId =
  | "home" | "files" | "photos" | "cinema" | "music" | "tv" | "assistant" | "computer" | "links" | "sync" | "transfers" | "storage" | "shares" | "users" | "apps" | "vms"
  | "backups" | "updates" | "security" | "notifications" | "web" | "settings";

export type GroupId = "nas" | "computer" | "manage" | "app";

export const groups: { id: GroupId; label?: () => string }[] = [
  { id: "nas" },
  { id: "computer", label: () => t("This computer") },
  { id: "manage", label: () => t("Management") },
  { id: "app", label: () => t("App") },
];

export interface PageDef {
  id: PageId;
  label: () => string;
  icon: LucideIcon;
  group: GroupId;
  /** Administrators only. */
  admin?: boolean;
  /** Not in the side bar (reached from another page). */
  hidden?: boolean;
  /** Shown when the NAS offers it to this account (lib/features.ts). */
  feature?: Feature;
  /** Colors of its icon tile (Android app style): tile-<name> in index.css. */
  tile: string;
  component: PageComponent;
}

export const pages: PageDef[] = [
  { id: "home", label: () => t("Overview"), icon: Home, group: "nas", tile: "web", component: OverviewPage },
  { id: "files", label: () => t("Files"), icon: FolderOpen, group: "nas", tile: "files", component: FilesPage },
  { id: "photos", label: () => t("Photos"), icon: Image, group: "nas", tile: "photos", component: PhotosPage },
  { id: "cinema", label: () => t("Cinema"), icon: Clapperboard, group: "nas", feature: "cinema", tile: "cinema", component: CinemaPage },
  { id: "music", label: () => t("Music"), icon: Music, group: "nas", feature: "music", tile: "music", component: MusicPage },
  { id: "tv", label: () => t("TV"), icon: Tv, group: "nas", feature: "tv", tile: "cinema", component: TvPage },
  { id: "assistant", label: () => t("Assistant"), icon: Bot, group: "nas", feature: "assistant", tile: "assistant", component: AssistantPage },
  { id: "links", label: () => t("Share links"), icon: Link2, group: "nas", tile: "links", component: LinksPage },
  { id: "computer", label: () => t("This computer"), icon: Laptop, group: "computer", tile: "backup", component: ComputerPage },
  { id: "sync", label: () => t("Folder sync"), icon: FolderSync, group: "computer", tile: "sync", component: SyncPage },
  { id: "transfers", label: () => t("Transfers"), icon: ArrowUpDown, group: "computer", tile: "storage", component: TransfersPage },
  { id: "storage", label: () => t("Storage"), icon: HardDrive, group: "manage", admin: true, tile: "storage", component: StoragePage },
  { id: "shares", label: () => t("Shared folders"), icon: Share2, group: "manage", admin: true, tile: "files", component: SharesPage },
  { id: "users", label: () => t("Users and groups"), icon: UsersIcon, group: "manage", admin: true, tile: "users", component: UsersPage },
  { id: "apps", label: () => t("Applications"), icon: AppWindow, group: "manage", admin: true, tile: "apps", component: AppsPage },
  { id: "vms", label: () => t("Virtual machines"), icon: Monitor, group: "manage", admin: true, tile: "vms", component: VmsPage },
  { id: "backups", label: () => t("Backups"), icon: DatabaseBackup, group: "manage", admin: true, tile: "backup", component: BackupsPage },
  { id: "updates", label: () => t("Updates"), icon: RefreshCw, group: "manage", admin: true, tile: "apps", component: UpdatesPage },
  { id: "security", label: () => t("Security advisor"), icon: ShieldCheck, group: "manage", admin: true, tile: "backup", component: SecurityPage },
  { id: "notifications", label: () => t("Notifications"), icon: Bell, group: "manage", admin: true, tile: "users", component: NotificationsPage },
  { id: "web", label: () => t("Web interface"), icon: Globe, group: "manage", tile: "web", component: WebPage },
  { id: "settings", label: () => t("Settings"), icon: SettingsIcon, group: "app", tile: "settings", component: SettingsPage },
];

