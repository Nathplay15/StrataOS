import { lazy } from "react";
import { AppWindow, Container, LayoutDashboard, Layers, Network, Package, ScrollText, Settings2 } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef } from "../appTypes";

// App Center and the Docker suite. B8 owns this file.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const AppStore = lazy(() => import("../../pages/docker/AppStore"));
const Overview = lazy(() => import("../../pages/docker/Overview"));
const Containers = lazy(() => import("../../pages/docker/Containers"));
const Stacks = lazy(() => import("../../pages/docker/Stacks"));
const Images = lazy(() => import("../../pages/docker/Images"));
const Networks = lazy(() => import("../../pages/docker/Networks"));
const DockerLog = lazy(() => import("../../pages/docker/DockerLog"));
const Management = lazy(() => import("../../pages/docker/Management"));

const docker = { level: "advanced", feature: "docker" } as const;

export const dockerApps: AppDef[] = [
  { id: "appcenter", title: tr("App Center"), icon: AppWindow, colors: ["#ec4899", "#f43f5e"], admin: true, size: [1120, 760], component: page(AppStore), path: "/apps" },
  {
    id: "docker", title: tr("Docker"), icon: Container, colors: ["#06b6d4", "#0284c7"], admin: true, size: [1120, 720], level: "advanced",
    // The order of the new layout: overview, projects, containers, images, networks, log, settings.
    sections: [
      { id: "overview", label: tr("Overview"), icon: <LayoutDashboard size={16} />, component: page(Overview), path: "/docker/overview", ...docker },
      { id: "stacks", label: tr("Compose stacks"), icon: <Package size={16} />, component: page(Stacks), path: "/docker/stacks", ...docker },
      { id: "containers", label: tr("Containers"), icon: <Container size={16} />, component: page(Containers), path: "/docker/containers", ...docker },
      { id: "images", label: tr("Images"), icon: <Layers size={16} />, component: page(Images), path: "/docker/images", ...docker },
      { id: "networks", label: tr("Networks"), icon: <Network size={16} />, component: page(Networks), path: "/docker/networks", ...docker },
      { id: "log", label: tr("Log"), icon: <ScrollText size={16} />, component: page(DockerLog), path: "/docker/log", ...docker },
      { id: "settings", label: tr("Settings"), icon: <Settings2 size={16} />, component: page(Management), path: "/docker/settings", ...docker },
    ],
  },
];
