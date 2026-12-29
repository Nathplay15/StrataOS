import { lazy } from "react";
import { Bot, Download, LayoutDashboard, LifeBuoy, Smartphone, KeyRound } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef, type PageComponent } from "../appTypes";

// Core apps of every account: overview, help, assistant, downloads, personal VPN and passwords.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const Dashboard = lazy(() => import("../../pages/Dashboard"));
const MyVpnPage = lazy(() => import("../../pages/system/MyVpn"));
const PasswordsPage = lazy(() => import("../../pages/Passwords"));
const HelpPage = lazy(() => import("../../pages/Help"));
const AssistantPage = lazy(() => import("../../pages/Assistant"));
const DownloadsPage = lazy(() => import("../../pages/Downloads"));

export const coreApps: AppDef[] = [
  { id: "overview", title: tr("Overview"), icon: LayoutDashboard, colors: ["#6366f1", "#8b5cf6"], admin: false, size: [1080, 760], component: Dashboard as PageComponent, path: "/" },
  { id: "downloads", app: "downloads", title: tr("Downloads"), icon: Download, colors: ["#60a5fa", "#2563eb"], admin: false, size: [1000, 660], component: DownloadsPage as PageComponent, path: "/downloads" },
  { id: "assistant", title: tr("Assistant"), icon: Bot, colors: ["#818cf8", "#4f46e5"], admin: false, size: [900, 720], component: page(AssistantPage), path: "/assistant" },
  { id: "myvpn", title: tr("My VPN devices"), icon: Smartphone, colors: ["#34d399", "#059669"], admin: false, size: [900, 620], component: page(MyVpnPage), path: "/vpn" },
  { id: "passwords", title: tr("Passwords"), icon: KeyRound, colors: ["#38bdf8", "#1d4ed8"], admin: false, size: [1000, 760], component: PasswordsPage as PageComponent, path: "/passwords" },
  { id: "help", title: tr("Help"), icon: LifeBuoy, colors: ["#a3e635", "#16a34a"], admin: false, size: [900, 760], component: page(HelpPage), path: "/help" },
];
