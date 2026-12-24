import { lazy } from "react";
import { Camera, FolderOpen, Link2, Trash2 } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef, type PageComponent } from "../appTypes";

// Files and what lives next to it (shared links, recycle bin, snapshots). B5 (Files) owns this file.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const Files = lazy(() => import("../../pages/Files"));
const LinksPage = lazy(() => import("../../pages/Links"));
const RecycleBin = lazy(() => import("../../pages/files/RecycleBin"));
const Snapshots = lazy(() => import("../../pages/files/Snapshots"));

export const filesApps: AppDef[] = [
  { id: "files", title: tr("Files"), icon: FolderOpen, colors: ["#f59e0b", "#f97316"], admin: false, size: [1080, 680], component: page(Files), path: "/files" },
  { id: "links", title: tr("Shared links"), icon: Link2, colors: ["#22d3ee", "#0891b2"], admin: false, size: [1000, 640], component: LinksPage as PageComponent, path: "/links" },
  { id: "recycle", title: tr("Recycle bin"), icon: Trash2, colors: ["#94a3b8", "#64748b"], admin: false, size: [960, 620], component: RecycleBin as PageComponent, path: "/files/recycle" },
  { id: "snapshots", title: tr("Snapshots"), icon: Camera, colors: ["#a78bfa", "#7c3aed"], admin: false, size: [960, 640], component: Snapshots as PageComponent, path: "/files/snapshots", level: "advanced" },
];
