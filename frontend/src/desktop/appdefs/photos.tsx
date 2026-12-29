import { lazy } from "react";
import { Images as PhotosIcon, Heart as HeartIcon } from "lucide-react";
import { tr } from "../../lib/i18n";
import type { AppDef, PageComponent } from "../appTypes";

// Photos and family albums. B9a (Photos) owns this file.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const PhotosPage = lazy(() => import("../../pages/Photos"));
const FamilyAlbumsPage = lazy(() => import("../../pages/FamilyAlbums"));

export const photosApps: AppDef[] = [
  { id: "photos", app: "photos", title: tr("Photos"), icon: PhotosIcon, colors: ["#f472b6", "#db2777"], admin: false, size: [1120, 760], component: PhotosPage as PageComponent, path: "/photos" },
  { id: "albums", app: "albums", title: tr("Family albums"), icon: HeartIcon, colors: ["#fb923c", "#e11d48"], admin: false, size: [1120, 760], component: FamilyAlbumsPage as PageComponent, path: "/albums" },
];
