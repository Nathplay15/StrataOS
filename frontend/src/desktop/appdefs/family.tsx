import { lazy } from "react";
import { CalendarDays, NotebookPen, ListChecks, ChefHat, Wallet, ReceiptText, BookHeart, FileStack, HandHelping, Wrench, PiggyBank, Siren, PawPrint, DoorOpen, HeartPulse, PackageSearch, Sprout, Repeat, MessagesSquare, Newspaper, Library, UtensilsCrossed, MonitorSmartphone, GraduationCap, TreeDeciduous } from "lucide-react";
import { tr } from "../../lib/i18n";
import type { AppDef, PageComponent } from "../appTypes";

// The family and home apps (each one can be turned off: AppDef.app).
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const ListsPage = lazy(() => import("../../pages/Lists"));
const PetsPage = lazy(() => import("../../pages/Pets"));
const AgendaPage = lazy(() => import("../../pages/Agenda"));
const FamilyDashboardPage = lazy(() => import("../../pages/FamilyDashboard"));
const NotesPage = lazy(() => import("../../pages/Notes"));
const RecipesPage = lazy(() => import("../../pages/Recipes"));
const BudgetPage = lazy(() => import("../../pages/Budget"));
const WarrantyPage = lazy(() => import("../../pages/Warranty"));
const JournalPage = lazy(() => import("../../pages/Journal"));
const FamilyTreePage = lazy(() => import("../../pages/FamilyTree"));
const PapersPage = lazy(() => import("../../pages/Papers"));
const LoansPage = lazy(() => import("../../pages/Loans"));
const SchoolPage = lazy(() => import("../../pages/School"));
const UpkeepPage = lazy(() => import("../../pages/Upkeep"));
const KittyPage = lazy(() => import("../../pages/Kitty"));
const EmergencyPage = lazy(() => import("../../pages/Emergency"));
const GuestsPage = lazy(() => import("../../pages/Guests"));
const HealthPage = lazy(() => import("../../pages/Health"));
const ParcelsPage = lazy(() => import("../../pages/Parcels"));
const GardenPage = lazy(() => import("../../pages/Garden"));
const SubscriptionsPage = lazy(() => import("../../pages/Subscriptions"));
const ChatPage = lazy(() => import("../../pages/Chat"));
const NewsPage = lazy(() => import("../../pages/News"));
const LibraryPage = lazy(() => import("../../pages/Library"));
const MealsPage = lazy(() => import("../../pages/Meals"));

export const familyApps: AppDef[] = [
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
  { id: "meals", app: "meals", title: tr("Meal planning"), icon: UtensilsCrossed, colors: ["#fbbf24", "#ea580c"], admin: false, size: [1240, 800], component: MealsPage as PageComponent, path: "/meals" },
  { id: "agenda", app: "agenda", title: tr("Agenda"), icon: CalendarDays, colors: ["#f97316", "#ea580c"], admin: false, size: [1120, 760], component: AgendaPage as PageComponent, path: "/agenda" },
  { id: "dashboard", app: "dashboard", title: tr("Family dashboard"), icon: MonitorSmartphone, colors: ["#38bdf8", "#6366f1"], admin: false, size: [1200, 800], component: FamilyDashboardPage as PageComponent, path: "/family-dashboard" },
  { id: "loans", app: "loans", title: tr("Loans"), icon: HandHelping, colors: ["#34d399", "#059669"], admin: false, size: [1040, 720], component: LoansPage as PageComponent, path: "/loans" },
  { id: "kitty", app: "kitty", title: tr("Kitty"), icon: PiggyBank, colors: ["#34d399", "#059669"], admin: false, size: [1080, 740], component: KittyPage as PageComponent, path: "/kitty" },
  { id: "emergency", app: "emergency", title: tr("Emergency vault"), icon: Siren, colors: ["#f87171", "#b91c1c"], admin: false, size: [1040, 720], component: EmergencyPage as PageComponent, path: "/emergency" },
  { id: "guests", app: "guests", title: tr("Guests"), icon: DoorOpen, colors: ["#34d399", "#0f766e"], admin: false, size: [1000, 720], component: GuestsPage as PageComponent, path: "/guests" },
  { id: "library", app: "library", title: tr("Home library"), icon: Library, colors: ["#fbbf24", "#d97706"], admin: false, size: [1120, 780], component: LibraryPage as PageComponent, path: "/library" },
  { id: "school", app: "school", title: tr("Homework and school"), icon: GraduationCap, colors: ["#a78bfa", "#7c3aed"], admin: false, size: [1120, 760], component: SchoolPage as PageComponent, path: "/school" },
];
