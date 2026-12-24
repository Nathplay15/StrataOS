import { Baby, Bot, Music, Library, Newspaper, MessagesSquare, Repeat, Sprout, PackageSearch, HeartPulse, DoorOpen, PawPrint, Siren, PiggyBank, Wrench, HandHelping, FileStack, BookHeart, ReceiptText, Wallet, ChefHat, CalendarDays, ListChecks, NotebookPen, Cctv, Clapperboard, Download, FileText, Gamepad2, Heart, Images, KeyRound, Mic, Monitor, ScanText, ShieldCheck, Smartphone, Tv, type LucideIcon, UtensilsCrossed, MonitorSmartphone, GraduationCap, TreeDeciduous, Package, Film, MonitorPlay, FolderSync, Mail } from "lucide-react";
import { tr } from "./i18n";
import type { Leveled } from "./uilevel";

// The registry of StrataOS's own apps, listed in the App Center under
// "StrataOS apps" (like a NAS maker's own apps in its store). To add one
// (a new page of the interface, or a component installed from it), append
// an entry: a name and a one-line description through tr(), "builtin" (a
// part of StrataOS) or "package" (a Debian package of another project),
// an icon and its two colours, the page that opens it, and the component
// id when the App Center itself installs it (POST
// /api/system/components/{id}/install, state from GET /api/system/components).
// An entry with level "advanced" shows only when its feature is in use or
// every feature is shown. "toggle" is the administrator's on/off switch of
// an app that has one (GET returns { [field]: boolean }, PUT takes the
// same; with "off", true means the app is off); turned off, it leaves the
// users' menus (GET /api/ui appsOff, item field "app"); "catalog" is the App Center catalog app it replaces (that card
// opens the StrataOS app's page instead of the generic install).

/** A StrataOS app: a page of the interface, or a component installed from it. */
export interface StrataApp extends Leveled {
  id: string;
  name: string;
  description: string;
  kind: "builtin" | "package";
  icon: LucideIcon;
  colors: [string, string];
  /** The page that opens it (and a card of that page). */
  open?: string;
  hash?: string;
  /** Component installed by POST /api/system/components/{id}/install, when the page does not install it itself. */
  component?: string;
  /** Admin on/off switch; absent: always on. */
  toggle?: { url: string; field: string; off?: boolean };
  /** The catalog app this one replaces in the App Center. */
  catalog?: string;
  /** Installed and set up from its own page (open), not from the card. */
  setup?: boolean;
  /** SPDX license, or "proprietary" (closed source). */
  license?: string;
}

export const STRATA_APPS: StrataApp[] = [
  { id: "photos", name: tr("Photos"), description: tr("Your photos and videos by date, album, place and person, with sharing."), kind: "builtin", icon: Images, colors: ["#f472b6", "#db2777"], open: "/photos" },
  { id: "albums", name: tr("Family albums"), description: tr("Albums shared with the family: everyone adds their photos, comments and likes; a slideshow on the TV."), kind: "builtin", icon: Heart, colors: ["#fb923c", "#e11d48"], open: "/albums", toggle: { url: "/api/photos/albums/settings", field: "family" } },
  { id: "media", name: tr("Media"), description: tr("Films, series and music from your shared folders, played in the browser, on the TV or on a phone."), kind: "builtin", icon: Clapperboard, colors: ["#fb7185", "#9333ea"], open: "/media" },
  { id: "downloads", name: tr("Downloads"), description: tr("Downloads files, torrents and videos straight to the NAS."), kind: "builtin", icon: Download, colors: ["#60a5fa", "#2563eb"], open: "/downloads" },
  { id: "agenda", name: tr("Agenda"), description: tr("Your calendars and contacts, kept on the NAS and on your phones."), kind: "builtin", icon: CalendarDays, colors: ["#f97316", "#ea580c"], open: "/agenda" },
  { id: "dashboard", name: tr("Family dashboard"), description: tr("One screen for the TV and a tablet on the wall: today's agenda, the weather, the shopping list, the family photos."), kind: "builtin", icon: MonitorSmartphone, colors: ["#38bdf8", "#6366f1"], open: "/family-dashboard", toggle: { url: "/api/dashboard/settings", field: "off", off: true } },
  { id: "notes", name: tr("Notes"), description: tr("Family notes with checklists, images and sharing."), kind: "builtin", icon: NotebookPen, colors: ["#facc15", "#ca8a04"], open: "/notes", toggle: { url: "/api/notes/settings", field: "off", off: true } },
  { id: "lists", name: tr("Lists"), description: tr("Shopping lists and household tasks, shared with the family."), kind: "builtin", icon: ListChecks, colors: ["#34d399", "#0d9488"], open: "/lists", toggle: { url: "/api/lists/settings", field: "enabled" } },
  { id: "recipes", name: tr("Recipes"), description: tr("Family recipes with photos, servings to scale, cooking mode and the shopping list."), kind: "builtin", icon: ChefHat, colors: ["#fb923c", "#c2410c"], open: "/recipes", toggle: { url: "/api/recipes/settings", field: "off", off: true } },
  { id: "budget", name: tr("Budget"), description: tr("The household budget: bank statements, categories, monthly view, shared with the family."), kind: "builtin", icon: Wallet, colors: ["#34d399", "#059669"], open: "/budget", toggle: { url: "/api/budget/settings", field: "off", off: true } },
  { id: "warranty", name: tr("Warranties and invoices"), description: tr("Home inventory: photos, invoices, warranty reminders and a list for the insurance."), kind: "builtin", icon: ReceiptText, colors: ["#34d399", "#0d9488"], open: "/warranty", toggle: { url: "/api/warranty/settings", field: "off", off: true } },
  { id: "journal", name: tr("Journal"), description: tr("Family journal: memories with photos, places and \"on this day\"."), kind: "builtin", icon: BookHeart, colors: ["#fb923c", "#e11d48"], open: "/journal", toggle: { url: "/api/journal/settings", field: "off", off: true } },
  { id: "familytree", name: tr("Family tree"), description: tr("The family tree with its photos and memories; GEDCOM import and export."), kind: "builtin", icon: TreeDeciduous, colors: ["#4ade80", "#15803d"], open: "/familytree", toggle: { url: "/api/familytree/settings", field: "off", off: true } },
  { id: "papers", name: tr("My papers"), description: tr("Family papers scanned with the phone, read and filed by the NAS, with reminders before they expire."), kind: "builtin", icon: FileStack, colors: ["#2dd4bf", "#0f766e"], open: "/papers", toggle: { url: "/api/papers/settings", field: "off", off: true } },
  { id: "loans", name: tr("Loans"), description: tr("Who borrowed what and since when, with a reminder to get it back."), kind: "builtin", icon: HandHelping, colors: ["#34d399", "#059669"], open: "/loans", toggle: { url: "/api/loans/settings", field: "off", off: true } },
  { id: "upkeep", name: tr("Upkeep"), description: tr("The maintenance logbook of the house and the cars, with reminders."), kind: "builtin", icon: Wrench, colors: ["#94a3b8", "#475569"], open: "/upkeep", toggle: { url: "/api/upkeep/settings", field: "off", off: true } },
  { id: "kitty", name: tr("Kitty"), description: tr("Shared expenses of a trip or a shared flat: who owes whom, the fewest payments to settle up."), kind: "builtin", icon: PiggyBank, colors: ["#34d399", "#059669"], open: "/kitty", toggle: { url: "/api/kitty/settings", field: "off", off: true } },
  { id: "emergency", name: tr("Emergency vault"), description: tr("What your family needs if something happens to you, for the people you trust, after a waiting delay."), kind: "builtin", icon: Siren, colors: ["#f87171", "#b91c1c"], open: "/emergency", toggle: { url: "/api/emergency/settings", field: "off", off: true } },
  { id: "pets", name: tr("Pets"), description: tr("Health book, care reminders and a sheet for the pet-sitter."), kind: "builtin", icon: PawPrint, colors: ["#fbbf24", "#d97706"], open: "/pets", toggle: { url: "/api/pets/settings", field: "enabled" } },
  { id: "guests", name: tr("Guests"), description: tr("Temporary passes for a babysitter or guests: Wi-Fi, house instructions and emergency contacts."), kind: "builtin", icon: DoorOpen, colors: ["#34d399", "#0f766e"], open: "/guests", toggle: { url: "/api/guests/settings", field: "off", off: true } },
  { id: "health", name: tr("Health record"), description: tr("The family's vaccines, appointments, prescriptions and allergies, with reminders. Private to each person."), kind: "builtin", icon: HeartPulse, colors: ["#fb7185", "#e11d48"], open: "/healthbook", toggle: { url: "/api/healthbook/settings", field: "off", off: true } },
  { id: "parcels", name: tr("Parcels"), description: tr("Parcel tracking: paste a tracking number, follow the delivery, get told when it arrives."), kind: "builtin", icon: PackageSearch, colors: ["#f59e0b", "#b45309"], open: "/parcels", toggle: { url: "/api/parcels/settings", field: "off", off: true } },
  { id: "garden", name: tr("Plants and garden"), description: tr("Plants with photos and watering reminders, a vegetable garden calendar and a garden journal."), kind: "builtin", icon: Sprout, colors: ["#4ade80", "#15803d"], open: "/garden", toggle: { url: "/api/garden/settings", field: "off", off: true } },
  { id: "subscriptions", name: tr("Subscriptions"), description: tr("The family's subscriptions: cost per month and per year, reminders before renewals and the end of commitments."), kind: "builtin", icon: Repeat, colors: ["#a78bfa", "#7c3aed"], open: "/subscriptions", toggle: { url: "/api/subscriptions/settings", field: "off", off: true } },
  { id: "chat", name: tr("Chat"), description: tr("Private family messaging: conversations, photos and files, kept on the NAS."), kind: "builtin", icon: MessagesSquare, colors: ["#34d399", "#059669"], open: "/chat", toggle: { url: "/api/chat/settings", field: "off", off: true } },
  { id: "news", name: tr("News"), description: tr("Follow your news sites, newspapers and blogs (RSS) in one place, on the computer, the phone and the TV."), kind: "builtin", icon: Newspaper, colors: ["#38bdf8", "#1d4ed8"], open: "/news", toggle: { url: "/api/news/settings", field: "off", off: true } },
  { id: "library", name: tr("Home library"), description: tr("The family's books, comics, games and films: scan a barcode to add one, see where it is kept and who has it."), kind: "builtin", icon: Library, colors: ["#fbbf24", "#d97706"], open: "/library", toggle: { url: "/api/library/settings", field: "off", off: true } },
  { id: "parental", name: tr("Parental control"), description: tr("Internet time slots, a pause button and a content filter for the children's devices."), kind: "builtin", icon: Baby, colors: ["#f472b6", "#be185d"], open: "/system/parental" },
  { id: "music", name: tr("Music"), description: tr("The family's music library: playlists, favourites, a player on every screen and casting to the TV or the speakers."), kind: "builtin", icon: Music, colors: ["#a78bfa", "#6d28d9"], open: "/music", toggle: { url: "/api/music/settings", field: "off", off: true } },
  { id: "meals", name: tr("Meal planning"), description: tr("The week's meals from the family's recipes, and the shopping list that goes with them."), kind: "builtin", icon: UtensilsCrossed, colors: ["#fbbf24", "#ea580c"], open: "/meals", toggle: { url: "/api/meals/settings", field: "off", off: true } },
  { id: "school", name: tr("Homework and school"), description: tr("Each child's timetable, homework to tick and school trips, also in the Agenda."), kind: "builtin", icon: GraduationCap, colors: ["#a78bfa", "#7c3aed"], open: "/school", toggle: { url: "/api/school/settings", field: "off", off: true } },
  { id: "passwords", name: tr("Passwords"), description: tr("The family's password vault, with the Bitwarden apps"), kind: "builtin", icon: KeyRound, colors: ["#38bdf8", "#1d4ed8"], open: "/passwords", catalog: "vaultwarden" },
  { id: "assistant", name: tr("Assistant"), description: tr("Answers questions about this NAS in plain words and helps with the settings."), kind: "builtin", icon: Bot, colors: ["#818cf8", "#4f46e5"], open: "/assistant" },
  { id: "stt", name: tr("Speech to text"), description: tr("Subtitles and transcripts of your videos and voice notes, made on the NAS."), kind: "builtin", icon: Mic, colors: ["#34d399", "#059669"], component: "stt", open: "/system/settings", hash: "settings-stt" },
  { id: "ocr", name: tr("Text recognition (OCR)"), description: tr("Finds the text of scanned documents and photos, for the search."), kind: "builtin", icon: ScanText, colors: ["#fbbf24", "#d97706"], component: "ocr" },
  { id: "docpreview", name: tr("Document previews"), description: tr("Previews of Word, Excel and PowerPoint files in Files."), kind: "builtin", icon: FileText, colors: ["#38bdf8", "#0284c7"], component: "docpreview" },
  { id: "surveillance", name: tr("Surveillance"), description: tr("Records your IP cameras, with motion detection and alerts."), kind: "builtin", icon: Cctv, colors: ["#f87171", "#b91c1c"], open: "/surveillance", level: "advanced", feature: "surveillance" },
  { id: "antivirus", name: tr("Antivirus"), description: tr("Scans your shared folders for viruses (ClamAV)."), kind: "builtin", icon: ShieldCheck, colors: ["#22c55e", "#15803d"], open: "/system/antivirus", level: "advanced", feature: "antivirus" },
  { id: "vms", name: tr("Virtual machines"), description: tr("Runs Windows, Linux or another system on the NAS."), kind: "builtin", icon: Monitor, colors: ["#8b5cf6", "#6d28d9"], open: "/vms", level: "advanced", feature: "vms" },
  { id: "jellyfin", name: "Jellyfin", description: tr("Your films, series, music and photos on every screen, free and open source. Set up for you: libraries, accounts, graphics card."), kind: "package", icon: Film, colors: ["#a855f7", "#0ea5e9"], component: "jellyfin", catalog: "jellyfin", setup: true, license: "GPL-2.0-only", open: "/apps/media-servers", hash: "mediaserver-jellyfin" },
  { id: "plex", name: "Plex", description: tr("The well-known media server, with apps on every TV. Needs a free Plex account; some features are paid."), kind: "package", icon: MonitorPlay, colors: ["#facc15", "#ca8a04"], component: "plex", catalog: "plex", setup: true, license: "proprietary", open: "/apps/media-servers", hash: "mediaserver-plex" },
  { id: "syncthing", name: "Syncthing", description: tr("Keeps folders of the NAS and of your phones and computers the same, directly between them, without a cloud. Set up for you: only the shared folders you choose."), kind: "package", icon: FolderSync, colors: ["#38bdf8", "#0369a1"], component: "syncthing", catalog: "syncthing", setup: true, license: "MPL-2.0", open: "/apps/syncthing" },
  { id: "mail", name: tr("Mail server"), description: tr("Your own e-mail addresses on your domain, kept on the NAS: a mailbox per account, spam filter, webmail. Set up for you."), kind: "package", icon: Mail, colors: ["#38bdf8", "#4f46e5"], component: "mail", setup: true, open: "/apps/mail" },
  { id: "kodi", name: "Kodi", description: tr("The media center for the TV plugged into the NAS (HDMI)."), kind: "package", icon: Tv, colors: ["#38bdf8", "#1e3a8a"], component: "kodi", open: "/system/settings", hash: "settings-tv-apps" },
  { id: "retroarch", name: tr("RetroArch (retro games)"), description: tr("Retro games on the TV plugged into the NAS, with a gamepad."), kind: "package", icon: Gamepad2, colors: ["#a3a3a3", "#404040"], component: "retroarch", open: "/system/settings", hash: "settings-tv-apps" },
  { id: "android", name: tr("Android apps (experimental)"), description: tr("Android apps (Waydroid) on the TV plugged into the NAS. Needs a recent processor and enough memory."), kind: "package", icon: Smartphone, colors: ["#4ade80", "#15803d"], component: "android", open: "/system/settings", hash: "settings-tv-apps" },
  { id: "flathub", name: tr("Apps from Flathub (Flatpak)"), description: tr("Kodi, VLC, Moonlight, Steam Link, Spotify and other programs for the TV plugged into the NAS, from Flathub."), kind: "package", icon: Package, colors: ["#60a5fa", "#1d4ed8"], component: "flatpak", open: "/system/settings", hash: "settings-tv-flathub" },
];

