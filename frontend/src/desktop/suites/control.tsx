import { lazy, useEffect } from "react";
import {
  AppWindow, Baby, Bell, BookUser, ServerCog, Shield, ShieldCheck, FolderTree, BatteryCharging, CalendarClock, Clock, Cpu, Fan, Info, KeySquare, Leaf, Network,
  RefreshCcw, ScanSearch, Settings, Share2, ShieldBan, SlidersHorizontal, Tv, Users, Waypoints, Workflow,
} from "lucide-react";
import { tr } from "../../lib/i18n";
import { recentReveal, revealElement } from "../../lib/intent";
import { ALIAS_PLACE, placeOfCard } from "../../pages/system/cp/places";
import { requestTab, takeStartCard } from "../../pages/system/cp/tabs";
import { page, type AppDef, type PageComponent, type Section } from "../appTypes";
import { useWM } from "../wm";

// Control Panel suite. B3 (Control Panel tree) owns this file.
// Home: a grid of the modules by group (desktop/ControlPanelHome.tsx); a
// module: its tabs (pages/system/cp). Groups and their order: Access &
// accounts, System, Maintenance; each group lists the essentials first,
// then the advanced extras.

const ControlPanelHome = lazy(() => import("../ControlPanelHome"));
const Shares = lazy(() => import("../../pages/Shares"));
const UsersPage = lazy(() => import("../../pages/Users"));
const Services = lazy(() => import("../../pages/system/Services"));
const NetworkPage = lazy(() => import("../../pages/system/Network"));
const Schedules = lazy(() => import("../../pages/system/Schedules"));
const Routines = lazy(() => import("../../pages/system/Routines"));
const ParentalPage = lazy(() => import("../../pages/system/Parental"));
const AntivirusPage = lazy(() => import("../../pages/system/Antivirus"));
const HAPage = lazy(() => import("../../pages/system/HighAvailability"));
const RemotePage = lazy(() => import("../../pages/system/RemoteAccess"));
const cp = (name: keyof typeof import("../../pages/system/cp/modules")) =>
  lazy(() => import("../../pages/system/cp/modules").then((m) => ({ default: m[name] as PageComponent })));

/** Hidden section of a former route: opens the module (and tab) it moved to. */
function moved(to: string, tab?: string): PageComponent {
  return function Moved() {
    const wm = useWM();
    useEffect(() => {
      if (tab) requestTab(to, tab);
      wm?.setSection("control", to);
    }, [wm]);
    return null;
  };
}

/** /system/settings (links to a card, #settings-…): the module holding the
 *  card, or the home. */
function SettingsMoved() {
  const wm = useWM();
  useEffect(() => {
    const start = recentReveal() ? undefined : takeStartCard();
    const p = placeOfCard(recentReveal() ?? start);
    // Opened from the address: scroll to the card and highlight it.
    if (start && p) revealElement(start);
    if (p?.tab) requestTab(p.module, p.tab);
    wm?.setSection("control", p?.module ?? "home");
  }, [wm]);
  return null;
}

const alias = (id: string, label: string, icon: React.ReactNode, path: string, extra: Partial<Section> = {}): Section =>
  ({ id, label, icon, path, hidden: true, component: moved(ALIAS_PLACE[id].module, ALIAS_PLACE[id].tab), ...extra });

const access = tr("Access & accounts");
const system = tr("System");
const maintenance = tr("Maintenance");

export const controlApps: AppDef[] = [
  {
    id: "control", title: tr("Control Panel"), icon: SlidersHorizontal, colors: ["#64748b", "#334155"], admin: true, size: [1120, 760],
    home: ControlPanelHome as PageComponent, homeLabel: tr("All settings"),
    sections: [
      // Former routes, kept for links and bookmarks (first: the home's address).
      { id: "settings", label: tr("Settings"), icon: <Settings size={16} />, component: page(SettingsMoved), path: "/system/settings", hidden: true },
      alias("energy", tr("Power"), <Leaf size={16} />, "/system/energy", { level: "advanced" }),
      alias("ups", tr("UPS"), <BatteryCharging size={16} />, "/system/ups", { level: "advanced" }),
      alias("guard", tr("Address blocking"), <ShieldBan size={16} />, "/system/guard", { level: "advanced" }),
      alias("sso", tr("Single sign-on"), <KeySquare size={16} />, "/system/sso", { level: "advanced" }),

      { id: "users", group: access, label: tr("Users and groups"), icon: <Users size={16} />, component: UsersPage as PageComponent, path: "/users" },
      { id: "shares", group: access, label: tr("Shared folders"), icon: <Share2 size={16} />, component: page(Shares), path: "/shares" },
      { id: "fileservices", group: access, label: tr("File sharing protocols"), icon: <FolderTree size={16} />, component: cp("FileProtocolsModule"), path: "/system/fileservices" },
      { id: "remote", group: access, label: tr("Remote & network access"), icon: <Waypoints size={16} />, component: page(RemotePage), path: "/system/remote" },
      { id: "directory", group: access, label: tr("Directory & SSO"), icon: <BookUser size={16} />, component: cp("DirectoryModule"), path: "/system/directory" },
      { id: "parental", group: access, label: tr("Parental control"), icon: <Baby size={16} />, component: page(ParentalPage), path: "/system/parental" },
      { id: "schedules", group: access, label: tr("Scheduled tasks"), icon: <CalendarClock size={16} />, component: page(Schedules), path: "/system/schedules", level: "advanced" },
      { id: "routines", group: access, label: tr("Routines"), icon: <Workflow size={16} />, component: page(Routines), path: "/system/routines", level: "advanced" },
      { id: "antivirus", group: access, label: tr("Antivirus"), icon: <ShieldCheck size={16} />, component: page(AntivirusPage), path: "/system/antivirus", level: "advanced" },

      // Hardware: advanced, listed in simple mode once a UPS is set up.
      { id: "hardware", group: system, label: tr("Hardware & power"), icon: <Fan size={16} />, component: cp("HardwareModule"), path: "/system/hardware", level: "advanced", feature: "ups" },
      { id: "time", group: system, label: tr("Time & region"), icon: <Clock size={16} />, component: cp("TimeModule"), path: "/system/time" },
      { id: "network", group: system, label: tr("Network"), icon: <Network size={16} />, component: page(NetworkPage), path: "/system/network" },
      { id: "security", group: system, label: tr("Security"), icon: <Shield size={16} />, component: cp("SecurityModule"), path: "/system/security" },
      { id: "indexing", group: system, label: tr("Indexing and performance"), icon: <ScanSearch size={16} />, component: cp("IndexingModule"), path: "/system/indexing" },
      { id: "notifications", group: system, label: tr("Notifications"), icon: <Bell size={16} />, component: cp("NotificationsModule"), path: "/system/notifications" },
      { id: "tv", group: system, label: tr("TV and HDMI"), icon: <Tv size={16} />, component: cp("TvModule"), path: "/system/tv" },
      { id: "appsettings", group: system, label: tr("App settings"), icon: <AppWindow size={16} />, component: cp("AppSettingsModule"), path: "/system/app-settings" },
      { id: "ha", group: system, label: tr("High availability"), icon: <ServerCog size={16} />, component: page(HAPage), path: "/system/ha", level: "advanced" },
      { id: "services", group: system, label: tr("Services"), icon: <Cpu size={16} />, component: page(Services), path: "/system/services", level: "advanced" },

      { id: "about", group: maintenance, label: tr("About this NAS"), icon: <Info size={16} />, component: cp("AboutModule"), path: "/system/about" },
      { id: "updates", group: maintenance, label: tr("Update & restore"), icon: <RefreshCcw size={16} />, component: cp("UpdateModule"), path: "/system/updates" },
    ],
  },
];
