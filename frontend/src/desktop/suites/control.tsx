import { lazy } from "react";
import { Baby, BookUser, ServerCog, ShieldCheck, FolderTree, BatteryCharging, CalendarClock, Cpu, Network, Workflow, RefreshCcw, Settings, Share2, SlidersHorizontal, Users, Waypoints, Leaf, ShieldBan, Fan, KeySquare } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef, type PageComponent } from "../appTypes";

// Control Panel suite. B3 (Control Panel tree) owns this file.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const Shares = lazy(() => import("../../pages/Shares"));
const UsersPage = lazy(() => import("../../pages/Users"));
const Services = lazy(() => import("../../pages/system/Services"));
const NetworkPage = lazy(() => import("../../pages/system/Network"));
const Updates = lazy(() => import("../../pages/system/Updates"));
const SettingsPage = lazy(() => import("../../pages/system/Settings"));
const Schedules = lazy(() => import("../../pages/system/Schedules"));
const Routines = lazy(() => import("../../pages/system/Routines"));
const UPSPage = lazy(() => import("../../pages/system/UPS"));
const EnergyPage = lazy(() => import("../../pages/system/Energy"));
const HardwarePage = lazy(() => import("../../pages/system/Hardware"));
const ParentalPage = lazy(() => import("../../pages/system/Parental"));
const GuardPage = lazy(() => import("../../pages/system/Guard"));
const SecurityAdvisorPage = lazy(() => import("../../pages/system/SecurityAdvisor"));
const FileServicesPage = lazy(() => import("../../pages/system/FileServices"));
const DirectoryPage = lazy(() => import("../../pages/system/Directory"));
const AntivirusPage = lazy(() => import("../../pages/system/Antivirus"));
const HAPage = lazy(() => import("../../pages/system/HighAvailability"));
const RemotePage = lazy(() => import("../../pages/system/RemoteAccess"));
const SingleSignOn = lazy(() => import("../../pages/system/SingleSignOn"));

export const controlApps: AppDef[] = [
  {
    id: "control", title: tr("Control Panel"), icon: SlidersHorizontal, colors: ["#64748b", "#334155"], admin: true, size: [1120, 760],
    sections: [
      { id: "shares", label: tr("Shared folders"), icon: <Share2 size={16} />, component: page(Shares), path: "/shares" },
      { id: "fileservices", label: tr("File services"), icon: <FolderTree size={16} />, component: page(FileServicesPage), path: "/system/fileservices", level: "advanced" },
      { id: "users", label: tr("Users and groups"), icon: <Users size={16} />, component: UsersPage as PageComponent, path: "/users" },
      { id: "directory", label: tr("Domain / LDAP"), icon: <BookUser size={16} />, component: page(DirectoryPage), path: "/system/directory", level: "advanced" },
      { id: "schedules", label: tr("Scheduled tasks"), icon: <CalendarClock size={16} />, component: page(Schedules), path: "/system/schedules", level: "advanced" },
      { id: "routines", label: tr("Routines"), icon: <Workflow size={16} />, component: page(Routines), path: "/system/routines", level: "advanced" },
      { id: "antivirus", label: tr("Antivirus"), icon: <ShieldCheck size={16} />, component: page(AntivirusPage), path: "/system/antivirus", level: "advanced" },
      { id: "guard", label: tr("Address blocking"), icon: <ShieldBan size={16} />, component: page(GuardPage), path: "/system/guard", level: "advanced" },
      { id: "security", label: tr("Security advisor"), icon: <ShieldCheck size={16} />, component: page(SecurityAdvisorPage), path: "/system/security" },
      { id: "network", label: tr("Network"), icon: <Network size={16} />, component: page(NetworkPage), path: "/system/network" },
      { id: "parental", label: tr("Parental control"), icon: <Baby size={16} />, component: page(ParentalPage), path: "/system/parental" },
      { id: "remote", label: tr("Remote access"), icon: <Waypoints size={16} />, component: page(RemotePage), path: "/system/remote" },
      { id: "sso", label: tr("Single sign-on"), icon: <KeySquare size={16} />, component: page(SingleSignOn), path: "/system/sso", level: "advanced" },
      { id: "ha", label: tr("High availability"), icon: <ServerCog size={16} />, component: page(HAPage), path: "/system/ha", level: "advanced" },
      { id: "ups", label: tr("UPS"), icon: <BatteryCharging size={16} />, component: page(UPSPage), path: "/system/ups", level: "advanced" },
      { id: "energy", label: tr("Power"), icon: <Leaf size={16} />, component: page(EnergyPage), path: "/system/energy", level: "advanced" },
      { id: "hardware", label: tr("Hardware"), icon: <Fan size={16} />, component: page(HardwarePage), path: "/system/hardware", level: "advanced" },
      { id: "services", label: tr("Services"), icon: <Cpu size={16} />, component: page(Services), path: "/system/services", level: "advanced" },
      { id: "updates", label: tr("Updates"), icon: <RefreshCcw size={16} />, component: page(Updates), path: "/system/updates" },
      { id: "settings", label: tr("Settings"), icon: <Settings size={16} />, component: page(SettingsPage), path: "/system/settings" },
    ],
  },
];
