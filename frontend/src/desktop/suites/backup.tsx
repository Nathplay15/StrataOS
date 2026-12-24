import { lazy } from "react";
import { ArrowLeftRight, Boxes, Cloud, CloudCog, CloudUpload, DatabaseBackup, FolderInput, LayoutGrid, LifeBuoy, MonitorSmartphone, ScrollText } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef, type Section } from "../appTypes";

// Backup and its neighbours (migration, cloud sync, cloud folders, tiering). B7 (Sync & Backup) owns this file.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const Overview = lazy(() => import("../../pages/backup/Overview"));
const Tasks = lazy(() => import("../../pages/backup/Tasks"));
const Sync = lazy(() => import("../../pages/backup/Sync"));
const Computers = lazy(() => import("../../pages/backup/Computers"));
const Accounts = lazy(() => import("../../pages/backup/Accounts"));
const Repositories = lazy(() => import("../../pages/backup/Repositories"));
const System = lazy(() => import("../../pages/backup/System"));
const Log = lazy(() => import("../../pages/backup/Log"));
const Migration = lazy(() => import("../../pages/system/Migration"));
const CloudSync = lazy(() => import("../../pages/system/CloudSync"));
const CloudMounts = lazy(() => import("../../pages/system/CloudMounts"));
const Tiering = lazy(() => import("../../pages/system/Tiering"));

/** The pages of the Backup suite: the side menu of its window, and of the
 *  /backup pages in the classic interface (pages/backup/BackupShell.tsx). */
export const backupSections: Section[] = [
  { id: "overview", label: tr("Overview"), icon: <LayoutGrid size={16} />, component: page(Overview), path: "/backup" },
  { id: "tasks", label: tr("Back up and restore"), icon: <DatabaseBackup size={16} />, component: page(Tasks), path: "/backup/tasks" },
  { id: "sync", label: tr("Folder sync"), icon: <ArrowLeftRight size={16} />, component: page(Sync), path: "/backup/sync" },
  { id: "computers", label: tr("Computers"), icon: <MonitorSmartphone size={16} />, component: page(Computers), path: "/backup/computers" },
  { id: "accounts", label: tr("Online accounts"), icon: <Cloud size={16} />, component: page(Accounts), path: "/backup/accounts" },
  { id: "repositories", label: tr("Repositories"), icon: <Boxes size={16} />, component: page(Repositories), path: "/backup/repositories" },
  { id: "system", label: tr("System and rescue"), icon: <LifeBuoy size={16} />, component: page(System), path: "/backup/system" },
  { id: "log", label: tr("Log"), icon: <ScrollText size={16} />, component: page(Log), path: "/backup/log" },
];

export const backupApps: AppDef[] = [
  { id: "backup", title: tr("Backup"), icon: DatabaseBackup, colors: ["#14b8a6", "#0d9488"], admin: true, size: [1080, 740], sections: backupSections },
  { id: "migration", title: tr("Migration"), icon: FolderInput, colors: ["#6366f1", "#4f46e5"], admin: true, size: [1040, 720], component: page(Migration), path: "/migration" },
  { id: "cloudsync", title: tr("Cloud sync"), icon: CloudCog, colors: ["#38bdf8", "#0ea5e9"], admin: true, size: [1040, 720], component: page(CloudSync), path: "/cloudsync", level: "advanced" },
  { id: "cloudmounts", title: tr("Cloud folders"), icon: CloudCog, colors: ["#38bdf8", "#0ea5e9"], admin: true, size: [900, 640], component: page(CloudMounts), path: "/cloudmounts", level: "advanced" },
  { id: "tiering", title: tr("Cloud tiering"), icon: CloudUpload, colors: ["#38bdf8", "#6366f1"], admin: true, size: [1000, 720], component: page(Tiering), path: "/tiering", level: "advanced" },
];
