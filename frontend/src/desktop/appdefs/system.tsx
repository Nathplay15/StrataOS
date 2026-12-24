import { lazy } from "react";
import { Activity, FileText, Monitor as MonitorIcon, Network, ShieldCheck, SquareTerminal, Cctv, Tv } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef } from "../appTypes";

// Administration apps outside the suites: surveillance, virtual machines, multi-NAS console, Task Manager, logs, terminal, antivirus, TV & HDMI.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const SurveillancePage = lazy(() => import("../../pages/Surveillance"));
const Monitor = lazy(() => import("../../pages/system/Monitor"));
const Logs = lazy(() => import("../../pages/system/Logs"));
const Antivirus = lazy(() => import("../../pages/system/Antivirus"));
const TvHdmi = lazy(() => import("../../pages/system/TvHdmi"));
const TerminalPage = lazy(() => import("../../pages/system/TerminalPage"));
const FleetPage = lazy(() => import("../../pages/Fleet"));
const VirtualMachines = lazy(() => import("../../pages/vms/VirtualMachines"));

export const systemApps: AppDef[] = [
  { id: "surveillance", title: tr("Surveillance"), icon: Cctv, colors: ["#f87171", "#b91c1c"], admin: true, size: [1120, 760], component: page(SurveillancePage), path: "/surveillance", level: "advanced" },
  { id: "vms", title: tr("Virtual machines"), icon: MonitorIcon, colors: ["#8b5cf6", "#6d28d9"], admin: true, size: [1080, 720], component: page(VirtualMachines), path: "/vms", level: "advanced" },
  { id: "fleet", title: tr("Multi-NAS Console"), icon: Network, colors: ["#38bdf8", "#6366f1"], admin: true, size: [1120, 760], component: page(FleetPage), path: "/fleet", level: "advanced" },
  { id: "monitor", title: tr("Task Manager"), icon: Activity, colors: ["#22c55e", "#059669"], admin: true, size: [1040, 720], component: page(Monitor), path: "/system/monitor" },
  { id: "logs", title: tr("Logs"), icon: FileText, colors: ["#a855f7", "#7c3aed"], admin: true, size: [1040, 680], component: page(Logs), path: "/system/logs", level: "advanced" },
  { id: "terminal", title: tr("Terminal"), icon: SquareTerminal, colors: ["#334155", "#0f172a"], admin: true, size: [900, 560], component: page(TerminalPage), path: "/system/terminal", level: "advanced" },
  // The antivirus has its own window (side menu: overview, scans, quarantine, ransomware). It keeps /system/antivirus as a Control Panel entry for now; this route is the app's.
  { id: "antivirus", title: tr("Antivirus"), icon: ShieldCheck, colors: ["#34d399", "#047857"], admin: true, size: [1040, 700], component: page(Antivirus), path: "/antivirus", level: "advanced" },
  // TV & HDMI: the media menu on a TV plugged into the NAS (moved out of Settings › General).
  { id: "tv", title: tr("TV & HDMI"), icon: Tv, colors: ["#f59e0b", "#c2410c"], admin: true, size: [1040, 720], component: page(TvHdmi), path: "/system/tv" },
];
