import type { ReactNode } from "react";
import {
  Activity, AppWindow, BatteryCharging, Bot, CalendarClock, DatabaseBackup, Boxes, Container, Cpu, Database, FileText, FolderOpen, HardDrive, HardDriveUpload, Layers, LayoutDashboard, Network, Package, RefreshCcw, ScrollText, Server, Settings, Share2, ShieldCheck, SquareTerminal, Users, Monitor, CloudCog, FolderInput, FolderTree, BookUser, ServerCog, Waypoints, Images, Link2, Leaf, ShieldBan, LifeBuoy, PieChart, Copy, Fan, Clapperboard, Cctv, Smartphone, Film, Workflow, TrendingUp, KeySquare, Download, Heart, KeyRound, CalendarDays, NotebookPen, ListChecks, ChefHat, Wallet, ReceiptText, BookHeart, FileStack, HandHelping, Wrench, PiggyBank, Siren, PawPrint, DoorOpen, HeartPulse, PackageSearch, Sprout, Repeat, MessagesSquare, Newspaper, Library, Baby, Music, UtensilsCrossed, MonitorSmartphone, GraduationCap,
} from "lucide-react";
import { tr } from "../lib/i18n";
import type { Leveled } from "../lib/uilevel";

// The classic menu (advanced mode; simple mode groups the same pages in
// lib/simpleMenu.ts).

export type NavItem = Leveled & { to: string; label: string; icon: ReactNode; admin?: boolean };

export const nav: { title: string; items: NavItem[] }[] = [
  { title: "", items: [{ to: "/", label: tr("Overview"), icon: <LayoutDashboard size={17} /> }, { to: "/assistant", label: tr("Assistant"), icon: <Bot size={17} /> }, { to: "/help", label: tr("Help"), icon: <LifeBuoy size={17} /> }] },
  {
    title: tr("Storage"),
    items: [
      { to: "/storage/disks", label: tr("Disks"), icon: <HardDrive size={17} />, admin: true },
      { to: "/storage/raid", label: "RAID", icon: <Layers size={17} />, admin: true, level: "advanced", feature: "raid" },
      { to: "/storage/volumes", label: tr("Volumes"), icon: <Database size={17} />, admin: true },
      { to: "/storage/zfs", label: "ZFS", icon: <Boxes size={17} />, admin: true, level: "advanced", feature: "zfs" },
      { to: "/storage/lvm", label: "LVM", icon: <Server size={17} />, admin: true, level: "advanced", feature: "lvm" },
      { to: "/storage/iscsi", label: "iSCSI", icon: <HardDriveUpload size={17} />, admin: true, level: "advanced", feature: "iscsi" },
      { to: "/storage/ceph", label: "Ceph", icon: <Network size={17} />, admin: true, level: "advanced", feature: "ceph" },
      { to: "/storage/analyzer", label: tr("Space analyzer"), icon: <PieChart size={17} />, admin: true },
      { to: "/storage/duplicates", label: tr("Duplicates"), icon: <Copy size={17} />, admin: true },
      { to: "/storage/trends", label: tr("Trends"), icon: <TrendingUp size={17} />, admin: true, level: "advanced", feature: "trends" },
      { to: "/storage/media", label: tr("Video compression"), icon: <Film size={17} />, admin: true, level: "advanced", feature: "videocompression" },
      { to: "/backup", label: tr("Backup"), icon: <DatabaseBackup size={17} />, admin: true },
      { to: "/cloudsync", label: tr("Cloud sync"), icon: <CloudCog size={17} />, admin: true, level: "advanced", feature: "cloudsync" },
      { to: "/migration", label: tr("Migration"), icon: <FolderInput size={17} />, admin: true },
    ],
  },
  {
    title: tr("Sharing"),
    items: [
      { to: "/files", label: tr("Files"), icon: <FolderOpen size={17} /> },
      { to: "/photos", label: tr("Photos"), icon: <Images size={17} /> },
      { to: "/albums", label: tr("Family albums"), icon: <Heart size={17} /> },
      { to: "/media", label: tr("Media"), icon: <Clapperboard size={17} /> },
      { to: "/agenda", label: tr("Agenda"), icon: <CalendarDays size={17} /> },
      { to: "/family-dashboard", label: tr("Family dashboard"), icon: <MonitorSmartphone size={17} />, app: "dashboard" },
      { to: "/notes", label: tr("Notes"), icon: <NotebookPen size={17} />, app: "notes" },
      { to: "/recipes", label: tr("Recipes"), icon: <ChefHat size={17} />, app: "recipes" },
      { to: "/lists", label: tr("Lists"), icon: <ListChecks size={17} />, app: "lists" },
      { to: "/meals", label: tr("Meal planning"), icon: <UtensilsCrossed size={17} />, app: "meals" },
      { to: "/warranty", label: tr("Warranties and invoices"), icon: <ReceiptText size={17} />, app: "warranty" },
      { to: "/budget", label: tr("Budget"), icon: <Wallet size={17} />, app: "budget" },
      { to: "/papers", label: tr("My papers"), icon: <FileStack size={17} />, app: "papers" },
      { to: "/journal", label: tr("Journal"), icon: <BookHeart size={17} />, app: "journal" },
      { to: "/upkeep", label: tr("Upkeep"), icon: <Wrench size={17} />, app: "upkeep" },
      { to: "/loans", label: tr("Loans"), icon: <HandHelping size={17} />, app: "loans" },
      { to: "/emergency", label: tr("Emergency vault"), icon: <Siren size={17} />, app: "emergency" },
      { to: "/kitty", label: tr("Kitty"), icon: <PiggyBank size={17} />, app: "kitty" },
      { to: "/guests", label: tr("Guests"), icon: <DoorOpen size={17} />, app: "guests" },
      { to: "/pets", label: tr("Pets"), icon: <PawPrint size={17} />, app: "pets" },
      { to: "/parcels", label: tr("Parcels"), icon: <PackageSearch size={17} />, app: "parcels" },
      { to: "/healthbook", label: tr("Health record"), icon: <HeartPulse size={17} />, app: "health" },
      { to: "/subscriptions", label: tr("Subscriptions"), icon: <Repeat size={17} />, app: "subscriptions" },
      { to: "/garden", label: tr("Plants and garden"), icon: <Sprout size={17} />, app: "garden" },
      { to: "/news", label: tr("News"), icon: <Newspaper size={17} />, app: "news" },
      { to: "/chat", label: tr("Chat"), icon: <MessagesSquare size={17} />, app: "chat" },
      { to: "/music", label: tr("Music"), icon: <Music size={17} />, app: "music" },
      { to: "/library", label: tr("Home library"), icon: <Library size={17} />, app: "library" },
      { to: "/school", label: tr("Homework and school"), icon: <GraduationCap size={17} />, app: "school" },
      { to: "/links", label: tr("Shared links"), icon: <Link2 size={17} /> },
      { to: "/downloads", label: tr("Downloads"), icon: <Download size={17} /> },
      { to: "/vpn", label: tr("My VPN devices"), icon: <Smartphone size={17} /> },
      { to: "/passwords", label: tr("Passwords"), icon: <KeyRound size={17} /> },
      { to: "/activity", label: tr("My activity"), icon: <ScrollText size={17} /> },
      { to: "/shares", label: tr("Shared folders"), icon: <Share2 size={17} />, admin: true },
      { to: "/users", label: tr("Users"), icon: <Users size={17} />, admin: true },
      { to: "/system/parental", label: tr("Parental control"), icon: <Baby size={17} />, admin: true },
      { to: "/system/fileservices", label: tr("File services"), icon: <FolderTree size={17} />, admin: true, level: "advanced", feature: "fileservices" },
      { to: "/system/directory", label: tr("Domain / LDAP"), icon: <BookUser size={17} />, admin: true, level: "advanced", feature: "directory" },
      { to: "/system/antivirus", label: tr("Antivirus"), icon: <ShieldCheck size={17} />, admin: true, level: "advanced", feature: "antivirus" },
      { to: "/system/guard", label: tr("Address blocking"), icon: <ShieldBan size={17} />, admin: true, level: "advanced", feature: "guard" },
      { to: "/system/security", label: tr("Security advisor"), icon: <ShieldCheck size={17} />, admin: true },
    ],
  },
  {
    title: tr("Applications"),
    items: [
      { to: "/apps", label: tr("App Center"), icon: <AppWindow size={17} />, admin: true },
      { to: "/docker/containers", label: tr("Containers"), icon: <Container size={17} />, admin: true, level: "advanced", feature: "docker" },
      { to: "/docker/stacks", label: tr("Compose stacks"), icon: <Package size={17} />, admin: true, level: "advanced", feature: "docker" },
      { to: "/docker/images", label: tr("Images & networks"), icon: <Layers size={17} />, admin: true, level: "advanced", feature: "docker" },
      { to: "/vms", label: tr("Virtual machines"), icon: <Monitor size={17} />, admin: true, level: "advanced", feature: "vms" },
      { to: "/surveillance", label: tr("Surveillance"), icon: <Cctv size={17} />, admin: true, level: "advanced", feature: "surveillance" },
    ],
  },
  {
    title: tr("System"),
    items: [
      { to: "/system/monitor", label: tr("Monitor"), icon: <Activity size={17} />, admin: true },
      { to: "/fleet", label: tr("Multi-NAS Console"), icon: <Network size={17} />, admin: true, level: "advanced", feature: "fleet" },
      { to: "/system/schedules", label: tr("Scheduled tasks"), icon: <CalendarClock size={17} />, admin: true, level: "advanced", feature: "schedules" },
      { to: "/system/routines", label: tr("Routines"), icon: <Workflow size={17} />, admin: true, level: "advanced", feature: "routines" },
      { to: "/system/services", label: tr("Services"), icon: <Cpu size={17} />, admin: true, level: "advanced", feature: "services" },
      { to: "/system/network", label: tr("Network"), icon: <Network size={17} />, admin: true },
      { to: "/system/remote", label: tr("Remote access"), icon: <Waypoints size={17} />, admin: true },
      { to: "/system/sso", label: tr("Single sign-on"), icon: <KeySquare size={17} />, admin: true, level: "advanced", feature: "sso" },
      { to: "/system/ha", label: tr("High availability"), icon: <ServerCog size={17} />, admin: true, level: "advanced", feature: "ha" },
      { to: "/system/ups", label: tr("UPS"), icon: <BatteryCharging size={17} />, admin: true, level: "advanced", feature: "ups" },
      { to: "/system/energy", label: tr("Power"), icon: <Leaf size={17} />, admin: true, level: "advanced", feature: "energy" },
      { to: "/system/hardware", label: tr("Hardware"), icon: <Fan size={17} />, admin: true, level: "advanced", feature: "hardware" },
      { to: "/system/updates", label: tr("Updates"), icon: <RefreshCcw size={17} />, admin: true },
      { to: "/system/logs", label: tr("Logs"), icon: <FileText size={17} />, admin: true, level: "advanced", feature: "logs" },
      { to: "/system/terminal", label: tr("Terminal"), icon: <SquareTerminal size={17} />, admin: true, level: "advanced", feature: "terminal" },
      { to: "/system/settings", label: tr("Settings"), icon: <Settings size={17} />, admin: true },
    ],
  },
];

