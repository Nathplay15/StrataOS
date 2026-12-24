import { lazy, type ComponentType, type ReactNode } from "react";
import {
  Baby, Bot, Activity, Download, AppWindow, BookUser, ServerCog, ShieldCheck, CloudCog, CloudUpload, FolderInput, FolderTree, BatteryCharging, DatabaseBackup, Boxes, CalendarClock, Container, Cpu, Database, FileText, FolderOpen, HardDrive, Layers, LayoutDashboard, Monitor as MonitorIcon, Network, Workflow, Package, RefreshCcw, Server, Settings, Share2, SlidersHorizontal, SquareTerminal, Users, Waypoints, Images as PhotosIcon, Heart as HeartIcon, HardDriveUpload, Link2, Leaf, ShieldBan, LifeBuoy, PieChart, TrendingUp, Copy, Fan, Clapperboard, Cctv, Smartphone, KeySquare, KeyRound, CalendarDays, NotebookPen, ListChecks, ChefHat, Wallet, ReceiptText, BookHeart, FileStack, HandHelping, Wrench, PiggyBank, Siren, PawPrint, DoorOpen, HeartPulse, PackageSearch, Sprout, Repeat, MessagesSquare, Newspaper, Library, Music as MusicIcon, UtensilsCrossed, MonitorSmartphone, GraduationCap, TreeDeciduous,
} from "lucide-react";
import type { Me, UIInfo } from "../lib/types";
import { tr } from "../lib/i18n";
import { appOff, assistantShown, shown, type Leveled } from "../lib/uilevel";

const Dashboard = lazy(() => import("../pages/Dashboard"));
const Disks = lazy(() => import("../pages/storage/Disks"));
const Raid = lazy(() => import("../pages/storage/Raid"));
const Volumes = lazy(() => import("../pages/storage/Volumes"));
const Zfs = lazy(() => import("../pages/storage/Zfs"));
const Lvm = lazy(() => import("../pages/storage/Lvm"));
const Iscsi = lazy(() => import("../pages/storage/Iscsi"));
const SpaceAnalyzer = lazy(() => import("../pages/storage/SpaceAnalyzer"));
const Duplicates = lazy(() => import("../pages/storage/Duplicates"));
const Trends = lazy(() => import("../pages/storage/Trends"));
const Ceph = lazy(() => import("../pages/storage/Ceph"));
const Shares = lazy(() => import("../pages/Shares"));
const UsersPage = lazy(() => import("../pages/Users"));
const Files = lazy(() => import("../pages/Files"));
const PhotosPage = lazy(() => import("../pages/Photos"));
const FamilyAlbumsPage = lazy(() => import("../pages/FamilyAlbums"));
const ListsPage = lazy(() => import("../pages/Lists"));
const PetsPage = lazy(() => import("../pages/Pets"));
const SurveillancePage = lazy(() => import("../pages/Surveillance"));
const LinksPage = lazy(() => import("../pages/Links"));
const MyVpnPage = lazy(() => import("../pages/system/MyVpn"));
const PasswordsPage = lazy(() => import("../pages/Passwords"));
const AppStore = lazy(() => import("../pages/docker/AppStore"));
const Containers = lazy(() => import("../pages/docker/Containers"));
const Stacks = lazy(() => import("../pages/docker/Stacks"));
const Images = lazy(() => import("../pages/docker/Images"));
const Monitor = lazy(() => import("../pages/system/Monitor"));
const Services = lazy(() => import("../pages/system/Services"));
const NetworkPage = lazy(() => import("../pages/system/Network"));
const Updates = lazy(() => import("../pages/system/Updates"));
const Logs = lazy(() => import("../pages/system/Logs"));
const TerminalPage = lazy(() => import("../pages/system/TerminalPage"));
const SettingsPage = lazy(() => import("../pages/system/Settings"));
const Schedules = lazy(() => import("../pages/system/Schedules"));
const Routines = lazy(() => import("../pages/system/Routines"));
const Backups = lazy(() => import("../pages/system/Backups"));
const Migration = lazy(() => import("../pages/system/Migration"));
const UPSPage = lazy(() => import("../pages/system/UPS"));
const EnergyPage = lazy(() => import("../pages/system/Energy"));
const HardwarePage = lazy(() => import("../pages/system/Hardware"));
const ParentalPage = lazy(() => import("../pages/system/Parental"));
const GuardPage = lazy(() => import("../pages/system/Guard"));
const SecurityAdvisorPage = lazy(() => import("../pages/system/SecurityAdvisor"));
const FleetPage = lazy(() => import("../pages/Fleet"));
const HelpPage = lazy(() => import("../pages/Help"));
const VirtualMachines = lazy(() => import("../pages/vms/VirtualMachines"));
const CloudSync = lazy(() => import("../pages/system/CloudSync"));
const CloudMounts = lazy(() => import("../pages/system/CloudMounts"));
const Tiering = lazy(() => import("../pages/system/Tiering"));
const FileServicesPage = lazy(() => import("../pages/system/FileServices"));
const DirectoryPage = lazy(() => import("../pages/system/Directory"));
const AntivirusPage = lazy(() => import("../pages/system/Antivirus"));
const HAPage = lazy(() => import("../pages/system/HighAvailability"));
const RemotePage = lazy(() => import("../pages/system/RemoteAccess"));
const SingleSignOn = lazy(() => import("../pages/system/SingleSignOn"));
const MediaPage = lazy(() => import("../pages/Media"));
const AssistantPage = lazy(() => import("../pages/Assistant"));
const DownloadsPage = lazy(() => import("../pages/Downloads"));
const AgendaPage = lazy(() => import("../pages/Agenda"));
const FamilyDashboardPage = lazy(() => import("../pages/FamilyDashboard"));
const NotesPage = lazy(() => import("../pages/Notes"));
const RecipesPage = lazy(() => import("../pages/Recipes"));
const BudgetPage = lazy(() => import("../pages/Budget"));
const WarrantyPage = lazy(() => import("../pages/Warranty"));
const JournalPage = lazy(() => import("../pages/Journal"));
const FamilyTreePage = lazy(() => import("../pages/FamilyTree"));
const PapersPage = lazy(() => import("../pages/Papers"));
const LoansPage = lazy(() => import("../pages/Loans"));
const SchoolPage = lazy(() => import("../pages/School"));
const UpkeepPage = lazy(() => import("../pages/Upkeep"));
const KittyPage = lazy(() => import("../pages/Kitty"));
const EmergencyPage = lazy(() => import("../pages/Emergency"));
const GuestsPage = lazy(() => import("../pages/Guests"));
const HealthPage = lazy(() => import("../pages/Health"));
const ParcelsPage = lazy(() => import("../pages/Parcels"));
const GardenPage = lazy(() => import("../pages/Garden"));
const SubscriptionsPage = lazy(() => import("../pages/Subscriptions"));
const ChatPage = lazy(() => import("../pages/Chat"));
const NewsPage = lazy(() => import("../pages/News"));
const LibraryPage = lazy(() => import("../pages/Library"));
const MusicPage = lazy(() => import("../pages/Music"));
const MealsPage = lazy(() => import("../pages/Meals"));

type PageComponent = ComponentType<{ me: Me }>;

export interface Section extends Leveled {
  id: string;
  label: string;
  icon: ReactNode;
  component: PageComponent;
  /** Classic-mode route, used to translate links into windows. */
  path: string;
}

export interface AppDef extends Leveled {
  id: string;
  title: string;
  icon: ComponentType<{ size?: number; className?: string; strokeWidth?: number }>;
  /** Two colors of the icon gradient. */
  colors: [string, string];
  admin: boolean;
  size: [number, number];
  /** A single page, or a suite of sections shown with a side menu (like DSM). */
  component?: PageComponent;
  path?: string;
  sections?: Section[];
}

const page = (C: ComponentType<object>): PageComponent => C as PageComponent;

export const APPS: AppDef[] = [
  { id: "overview", title: tr("Overview"), icon: LayoutDashboard, colors: ["#6366f1", "#8b5cf6"], admin: false, size: [1080, 760], component: Dashboard as PageComponent, path: "/" },
  { id: "files", title: tr("Files"), icon: FolderOpen, colors: ["#f59e0b", "#f97316"], admin: false, size: [1000, 660], component: page(Files), path: "/files" },
  { id: "photos", title: tr("Photos"), icon: PhotosIcon, colors: ["#f472b6", "#db2777"], admin: false, size: [1120, 760], component: PhotosPage as PageComponent, path: "/photos" },
  { id: "albums", title: tr("Family albums"), icon: HeartIcon, colors: ["#fb923c", "#e11d48"], admin: false, size: [1120, 760], component: FamilyAlbumsPage as PageComponent, path: "/albums" },
  { id: "notes", app: "notes", title: tr("Notes"), icon: NotebookPen, colors: ["#facc15", "#ca8a04"], admin: false, size: [1080, 720], component: NotesPage as PageComponent, path: "/notes" },
  { id: "lists", app: "lists", title: tr("Lists"), icon: ListChecks, colors: ["#34d399", "#0d9488"], admin: false, size: [1000, 720], component: ListsPage as PageComponent, path: "/lists" },
  { id: "recipes", app: "recipes", title: tr("Recipes"), icon: ChefHat, colors: ["#fb923c", "#c2410c"], admin: false, size: [1120, 780], component: RecipesPage as PageComponent, path: "/recipes" },
  { id: "budget", app: "budget", title: tr("Budget"), icon: Wallet, colors: ["#34d399", "#059669"], admin: false, size: [1120, 760], component: BudgetPage as PageComponent, path: "/budget" },
  { id: "warranty", app: "warranty", title: tr("Warranties and invoices"), icon: ReceiptText, colors: ["#34d399", "#0d9488"], admin: false, size: [1120, 760], component: WarrantyPage as PageComponent, path: "/warranty" },
  { id: "journal", app: "journal", title: tr("Journal"), icon: BookHeart, colors: ["#fb923c", "#e11d48"], admin: false, size: [1000, 740], component: JournalPage as PageComponent, path: "/journal" },
  { id: "familytree", app: "familytree", title: tr("Family tree"), icon: TreeDeciduous, colors: ["#4ade80", "#15803d"], admin: false, size: [1100, 780], component: FamilyTreePage as PageComponent, path: "/familytree" },
  { id: "papers", app: "papers", title: tr("My papers"), icon: FileStack, colors: ["#2dd4bf", "#0f766e"], admin: false, size: [1120, 760], component: PapersPage as PageComponent, path: "/papers" },
  { id: "upkeep", app: "upkeep", title: tr("Upkeep"), icon: Wrench, colors: ["#94a3b8", "#475569"], admin: false, size: [1100, 760], component: UpkeepPage as PageComponent, path: "/upkeep" },
  { id: "pets", app: "pets", title: tr("Pets"), icon: PawPrint, colors: ["#fbbf24", "#d97706"], admin: false, size: [1080, 760], component: PetsPage as PageComponent, path: "/pets" },
  { id: "health", app: "health", title: tr("Health record"), icon: HeartPulse, colors: ["#fb7185", "#e11d48"], admin: false, size: [1080, 760], component: HealthPage as PageComponent, path: "/healthbook" },
  { id: "parcels", app: "parcels", title: tr("Parcels"), icon: PackageSearch, colors: ["#f59e0b", "#b45309"], admin: false, size: [980, 720], component: ParcelsPage as PageComponent, path: "/parcels" },
  { id: "garden", app: "garden", title: tr("Plants and garden"), icon: Sprout, colors: ["#4ade80", "#15803d"], admin: false, size: [1080, 760], component: GardenPage as PageComponent, path: "/garden" },
  { id: "subscriptions", app: "subscriptions", title: tr("Subscriptions"), icon: Repeat, colors: ["#a78bfa", "#7c3aed"], admin: false, size: [1080, 740], component: SubscriptionsPage as PageComponent, path: "/subscriptions" },
  { id: "chat", app: "chat", title: tr("Chat"), icon: MessagesSquare, colors: ["#34d399", "#059669"], admin: false, size: [980, 720], component: ChatPage as PageComponent, path: "/chat" },
  { id: "news", app: "news", title: tr("News"), icon: Newspaper, colors: ["#38bdf8", "#1d4ed8"], admin: false, size: [1200, 780], component: NewsPage as PageComponent, path: "/news" },
  { id: "music", app: "music", title: tr("Music"), icon: MusicIcon, colors: ["#a78bfa", "#6d28d9"], admin: false, size: [1120, 780], component: MusicPage as PageComponent, path: "/music" },
  { id: "meals", app: "meals", title: tr("Meal planning"), icon: UtensilsCrossed, colors: ["#fbbf24", "#ea580c"], admin: false, size: [1240, 800], component: MealsPage as PageComponent, path: "/meals" },
  { id: "media", title: tr("Media"), icon: Clapperboard, colors: ["#fb7185", "#9333ea"], admin: false, size: [1120, 780], component: MediaPage as PageComponent, path: "/media" },
  { id: "links", title: tr("Shared links"), icon: Link2, colors: ["#22d3ee", "#0891b2"], admin: false, size: [1000, 640], component: LinksPage as PageComponent, path: "/links" },
  { id: "agenda", title: tr("Agenda"), icon: CalendarDays, colors: ["#f97316", "#ea580c"], admin: false, size: [1120, 760], component: AgendaPage as PageComponent, path: "/agenda" },
  { id: "dashboard", app: "dashboard", title: tr("Family dashboard"), icon: MonitorSmartphone, colors: ["#38bdf8", "#6366f1"], admin: false, size: [1200, 800], component: FamilyDashboardPage as PageComponent, path: "/family-dashboard" },
  { id: "loans", app: "loans", title: tr("Loans"), icon: HandHelping, colors: ["#34d399", "#059669"], admin: false, size: [1040, 720], component: LoansPage as PageComponent, path: "/loans" },
  { id: "kitty", app: "kitty", title: tr("Kitty"), icon: PiggyBank, colors: ["#34d399", "#059669"], admin: false, size: [1080, 740], component: KittyPage as PageComponent, path: "/kitty" },
  { id: "emergency", app: "emergency", title: tr("Emergency vault"), icon: Siren, colors: ["#f87171", "#b91c1c"], admin: false, size: [1040, 720], component: EmergencyPage as PageComponent, path: "/emergency" },
  { id: "guests", app: "guests", title: tr("Guests"), icon: DoorOpen, colors: ["#34d399", "#0f766e"], admin: false, size: [1000, 720], component: GuestsPage as PageComponent, path: "/guests" },
  { id: "library", app: "library", title: tr("Home library"), icon: Library, colors: ["#fbbf24", "#d97706"], admin: false, size: [1120, 780], component: LibraryPage as PageComponent, path: "/library" },
  { id: "school", app: "school", title: tr("Homework and school"), icon: GraduationCap, colors: ["#a78bfa", "#7c3aed"], admin: false, size: [1120, 760], component: SchoolPage as PageComponent, path: "/school" },
  { id: "downloads", title: tr("Downloads"), icon: Download, colors: ["#60a5fa", "#2563eb"], admin: false, size: [1000, 660], component: DownloadsPage as PageComponent, path: "/downloads" },
  { id: "assistant", title: tr("Assistant"), icon: Bot, colors: ["#818cf8", "#4f46e5"], admin: false, size: [900, 720], component: page(AssistantPage), path: "/assistant" },
  { id: "myvpn", title: tr("My VPN devices"), icon: Smartphone, colors: ["#34d399", "#059669"], admin: false, size: [900, 620], component: page(MyVpnPage), path: "/vpn" },
  { id: "passwords", title: tr("Passwords"), icon: KeyRound, colors: ["#38bdf8", "#1d4ed8"], admin: false, size: [1000, 760], component: PasswordsPage as PageComponent, path: "/passwords" },
  {
    id: "storage", title: tr("Storage Manager"), icon: HardDrive, colors: ["#0ea5e9", "#2563eb"], admin: true, size: [1120, 760],
    sections: [
      { id: "volumes", label: tr("Volumes"), icon: <Database size={16} />, component: page(Volumes), path: "/storage/volumes" },
      { id: "raid", label: "RAID", icon: <Layers size={16} />, component: page(Raid), path: "/storage/raid", level: "advanced" },
      { id: "zfs", label: "ZFS", icon: <Boxes size={16} />, component: page(Zfs), path: "/storage/zfs", level: "advanced" },
      { id: "lvm", label: "LVM", icon: <Server size={16} />, component: page(Lvm), path: "/storage/lvm", level: "advanced" },
      { id: "iscsi", label: "iSCSI", icon: <HardDriveUpload size={16} />, component: page(Iscsi), path: "/storage/iscsi", level: "advanced" },
      { id: "ceph", label: "Ceph", icon: <Network size={16} />, component: page(Ceph), path: "/storage/ceph", level: "advanced" },
      { id: "disks", label: tr("Disks"), icon: <HardDrive size={16} />, component: page(Disks), path: "/storage/disks" },
      { id: "analyzer", label: tr("Space analyzer"), icon: <PieChart size={16} />, component: page(SpaceAnalyzer), path: "/storage/analyzer" },
      { id: "duplicates", label: tr("Duplicates"), icon: <Copy size={16} />, component: page(Duplicates), path: "/storage/duplicates" },
      { id: "trends", label: tr("Trends"), icon: <TrendingUp size={16} />, component: page(Trends), path: "/storage/trends", level: "advanced" },
    ],
  },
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
  { id: "backup", title: tr("Backup"), icon: DatabaseBackup, colors: ["#14b8a6", "#0d9488"], admin: true, size: [1040, 720], component: page(Backups), path: "/backup" },
  { id: "migration", title: tr("Migration"), icon: FolderInput, colors: ["#6366f1", "#4f46e5"], admin: true, size: [1040, 720], component: page(Migration), path: "/migration" },
  { id: "cloudsync", title: tr("Cloud sync"), icon: CloudCog, colors: ["#38bdf8", "#0ea5e9"], admin: true, size: [1040, 720], component: page(CloudSync), path: "/cloudsync", level: "advanced" },
  { id: "cloudmounts", title: tr("Cloud folders"), icon: CloudCog, colors: ["#38bdf8", "#0ea5e9"], admin: true, size: [900, 640], component: page(CloudMounts), path: "/cloudmounts", level: "advanced" },
  { id: "tiering", title: tr("Cloud tiering"), icon: CloudUpload, colors: ["#38bdf8", "#6366f1"], admin: true, size: [1000, 720], component: page(Tiering), path: "/tiering", level: "advanced" },
  { id: "appcenter", title: tr("App Center"), icon: AppWindow, colors: ["#ec4899", "#f43f5e"], admin: true, size: [1120, 760], component: page(AppStore), path: "/apps" },
  {
    id: "docker", title: tr("Docker"), icon: Container, colors: ["#06b6d4", "#0284c7"], admin: true, size: [1120, 720], level: "advanced",
    sections: [
      { id: "containers", label: tr("Containers"), icon: <Container size={16} />, component: page(Containers), path: "/docker/containers", level: "advanced", feature: "docker" },
      { id: "stacks", label: tr("Compose stacks"), icon: <Package size={16} />, component: page(Stacks), path: "/docker/stacks", level: "advanced", feature: "docker" },
      { id: "images", label: tr("Images and networks"), icon: <Layers size={16} />, component: page(Images), path: "/docker/images", level: "advanced", feature: "docker" },
    ],
  },
  { id: "surveillance", title: tr("Surveillance"), icon: Cctv, colors: ["#f87171", "#b91c1c"], admin: true, size: [1120, 760], component: page(SurveillancePage), path: "/surveillance", level: "advanced" },
  { id: "vms", title: tr("Virtual machines"), icon: MonitorIcon, colors: ["#8b5cf6", "#6d28d9"], admin: true, size: [1080, 720], component: page(VirtualMachines), path: "/vms", level: "advanced" },
  { id: "help", title: tr("Help"), icon: LifeBuoy, colors: ["#a3e635", "#16a34a"], admin: false, size: [900, 760], component: page(HelpPage), path: "/help" },
  { id: "fleet", title: tr("Multi-NAS Console"), icon: Network, colors: ["#38bdf8", "#6366f1"], admin: true, size: [1120, 760], component: page(FleetPage), path: "/fleet", level: "advanced" },
  { id: "monitor", title: tr("Resource Monitor"), icon: Activity, colors: ["#22c55e", "#059669"], admin: true, size: [1040, 720], component: page(Monitor), path: "/system/monitor" },
  { id: "logs", title: tr("Logs"), icon: FileText, colors: ["#a855f7", "#7c3aed"], admin: true, size: [1040, 680], component: page(Logs), path: "/system/logs", level: "advanced" },
  { id: "terminal", title: tr("Terminal"), icon: SquareTerminal, colors: ["#334155", "#0f172a"], admin: true, size: [900, 560], component: page(TerminalPage), path: "/system/terminal", level: "advanced" },
];

export const appById = (id: string) => APPS.find((a) => a.id === id);

/** The apps shown to this user at the NAS's interface level, with their shown sections. */
export function appsFor(ui: UIInfo, admin: boolean): AppDef[] {
  return APPS.filter((a) => (!a.admin || admin) && (a.id !== "assistant" || assistantShown(ui, admin)) && shown(ui, a) && !appOff(ui, a.app, admin))
    .map((a) => (a.sections ? { ...a, sections: a.sections.filter((x) => shown(ui, x)) } : a));
}

/** An app (or one of its sections) hidden by simple mode: opened from a link, it says so. */
export function hiddenBySimpleMode(ui: UIInfo, app: AppDef, section?: string): boolean {
  if (!shown(ui, app)) return true;
  const sec = app.sections?.find((x) => x.id === section);
  return !!sec && !shown(ui, sec);
}

/** Finds the app (and section) behind a classic route, to open links as windows. */
export function appForPath(path: string): { app: AppDef; section?: string } | undefined {
  path = path.split("#")[0];
  for (const app of APPS) {
    if (app.path === path) return { app };
    const s = app.sections?.find((x) => x.path === path);
    if (s) return { app, section: s.id };
  }
  return undefined;
}

/** Classic route of an app window (of its section for a suite). */
export function pathOfApp(id: string, section?: string): string | undefined {
  const app = appById(id);
  if (!app) return undefined;
  if (!app.sections) return app.path;
  return (app.sections.find((s) => s.id === section) ?? app.sections[0]).path;
}

export function AppIcon({ app, size = 56 }: { app: AppDef; size?: number }) {
  const I = app.icon;
  return (
    <div
      className="flex shrink-0 items-center justify-center text-white shadow-lg"
      style={{ width: size, height: size, borderRadius: size * 0.26, background: `linear-gradient(145deg, ${app.colors[0]}, ${app.colors[1]})`, boxShadow: `0 6px 18px -6px ${app.colors[1]}` }}
    >
      <I size={size * 0.5} strokeWidth={1.8} />
    </div>
  );
}
