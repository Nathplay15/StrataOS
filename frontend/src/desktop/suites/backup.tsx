import { lazy } from "react";
import { CloudCog, CloudUpload, FolderInput, DatabaseBackup } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef } from "../appTypes";

// Backup and its neighbours (migration, cloud sync, cloud folders, tiering). B7 (Sync & Backup) owns this file.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const Backups = lazy(() => import("../../pages/system/Backups"));
const Migration = lazy(() => import("../../pages/system/Migration"));
const CloudSync = lazy(() => import("../../pages/system/CloudSync"));
const CloudMounts = lazy(() => import("../../pages/system/CloudMounts"));
const Tiering = lazy(() => import("../../pages/system/Tiering"));

export const backupApps: AppDef[] = [
  { id: "backup", title: tr("Backup"), icon: DatabaseBackup, colors: ["#14b8a6", "#0d9488"], admin: true, size: [1040, 720], component: page(Backups), path: "/backup" },
  { id: "migration", title: tr("Migration"), icon: FolderInput, colors: ["#6366f1", "#4f46e5"], admin: true, size: [1040, 720], component: page(Migration), path: "/migration" },
  { id: "cloudsync", title: tr("Cloud sync"), icon: CloudCog, colors: ["#38bdf8", "#0ea5e9"], admin: true, size: [1040, 720], component: page(CloudSync), path: "/cloudsync", level: "advanced" },
  { id: "cloudmounts", title: tr("Cloud folders"), icon: CloudCog, colors: ["#38bdf8", "#0ea5e9"], admin: true, size: [900, 640], component: page(CloudMounts), path: "/cloudmounts", level: "advanced" },
  { id: "tiering", title: tr("Cloud tiering"), icon: CloudUpload, colors: ["#38bdf8", "#6366f1"], admin: true, size: [1000, 720], component: page(Tiering), path: "/tiering", level: "advanced" },
];
