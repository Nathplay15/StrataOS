import { lazy } from "react";
import { Clapperboard, Music as MusicIcon } from "lucide-react";
import { tr } from "../../lib/i18n";
import type { AppDef, PageComponent } from "../appTypes";

// Video and music. B9b (Video + Music) owns this file.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const MediaPage = lazy(() => import("../../pages/Media"));
const MusicPage = lazy(() => import("../../pages/Music"));

export const mediaApps: AppDef[] = [
  { id: "music", app: "music", title: tr("Music"), icon: MusicIcon, colors: ["#a78bfa", "#6d28d9"], admin: false, size: [1120, 780], component: MusicPage as PageComponent, path: "/music" },
  { id: "media", app: "media", title: tr("Videos"), icon: Clapperboard, colors: ["#fb7185", "#9333ea"], admin: false, size: [1120, 780], component: MediaPage as PageComponent, path: "/media" },
];
