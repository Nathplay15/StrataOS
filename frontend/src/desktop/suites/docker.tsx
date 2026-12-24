import { lazy } from "react";
import { AppWindow, Container, Layers, Package } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef } from "../appTypes";

// App Center and the Docker suite. B8 owns this file.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const AppStore = lazy(() => import("../../pages/docker/AppStore"));
const Containers = lazy(() => import("../../pages/docker/Containers"));
const Stacks = lazy(() => import("../../pages/docker/Stacks"));
const Images = lazy(() => import("../../pages/docker/Images"));

export const dockerApps: AppDef[] = [
  { id: "appcenter", title: tr("App Center"), icon: AppWindow, colors: ["#ec4899", "#f43f5e"], admin: true, size: [1120, 760], component: page(AppStore), path: "/apps" },
  {
    id: "docker", title: tr("Docker"), icon: Container, colors: ["#06b6d4", "#0284c7"], admin: true, size: [1120, 720], level: "advanced",
    sections: [
      { id: "containers", label: tr("Containers"), icon: <Container size={16} />, component: page(Containers), path: "/docker/containers", level: "advanced", feature: "docker" },
      { id: "stacks", label: tr("Compose stacks"), icon: <Package size={16} />, component: page(Stacks), path: "/docker/stacks", level: "advanced", feature: "docker" },
      { id: "images", label: tr("Images and networks"), icon: <Layers size={16} />, component: page(Images), path: "/docker/images", level: "advanced", feature: "docker" },
    ],
  },
];
