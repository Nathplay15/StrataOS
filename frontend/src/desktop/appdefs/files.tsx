import { lazy } from "react";
import { FolderOpen, Link2 } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef, type PageComponent } from "../appTypes";

// Files and what lives next to it (shared links). B5 (Files) owns this file: Recycle bin and Snapshots windows go here.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const Files = lazy(() => import("../../pages/Files"));
const LinksPage = lazy(() => import("../../pages/Links"));

export const filesApps: AppDef[] = [
  { id: "files", title: tr("Files"), icon: FolderOpen, colors: ["#f59e0b", "#f97316"], admin: false, size: [1000, 660], component: page(Files), path: "/files" },
  { id: "links", title: tr("Shared links"), icon: Link2, colors: ["#22d3ee", "#0891b2"], admin: false, size: [1000, 640], component: LinksPage as PageComponent, path: "/links" },
];
