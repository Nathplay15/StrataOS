import { AppWindow, DatabaseBackup, FolderOpen, House, Settings, Users, type LucideIcon } from "lucide-react";
import { tr } from "./i18n";

// Simple mode: the whole interface in six places, the way a beginner thinks
// of a NAS. Each place holds a few entries; an entry gathers pages that
// show as tabs on top of the page (the space analyzer and the duplicates are
// tabs of Storage, Migration one of Backup, the Monitor one of Hardware).
// The classic menu, the desktop's launcher and the search all read it; the
// advanced mode keeps the full menu. Pages are classic routes: a page this
// user does not see (rights, simple mode) is left out by the caller.

export interface MenuGroup {
  id: string;
  label: string;
  /** Pages of the entry, the first one opened by default. */
  paths: string[];
}

export interface MenuSection {
  id: string;
  label: string;
  icon: LucideIcon;
  groups: MenuGroup[];
}

export const SIMPLE_MENU: MenuSection[] = [
  {
    id: "home", label: tr("Home"), icon: House,
    groups: [
      { id: "overview", label: tr("Overview"), paths: ["/", "/activity"] },
      { id: "assistant", label: tr("Assistant"), paths: ["/assistant"] },
      { id: "help", label: tr("Help"), paths: ["/help"] },
    ],
  },
  {
    id: "files", label: tr("Files and photos"), icon: FolderOpen,
    groups: [
      { id: "files", label: tr("Files"), paths: ["/files"] },
      { id: "photos", label: tr("Photos"), paths: ["/photos"] },
      { id: "albums", label: tr("Family albums"), paths: ["/albums"] },
      { id: "journal", label: tr("Journal"), paths: ["/journal"] },
      { id: "familytree", label: tr("Family tree"), paths: ["/familytree"] },
      { id: "media", label: tr("Videos"), paths: ["/media"] },
      { id: "downloads", label: tr("Downloads"), paths: ["/downloads"] },
    ],
  },
  {
    id: "sharing", label: tr("Sharing and users"), icon: Users,
    groups: [
      { id: "shares", label: tr("Shared folders"), paths: ["/shares", "/system/fileservices"] },
      { id: "users", label: tr("Users"), paths: ["/users", "/system/directory", "/system/sso"] },
      { id: "parental", label: tr("Parental control"), paths: ["/system/parental"] },
      { id: "links", label: tr("Shared links"), paths: ["/links"] },
      { id: "vpn", label: tr("My VPN devices"), paths: ["/vpn"] },
    ],
  },
  {
    id: "backup", label: tr("Backup"), icon: DatabaseBackup,
    groups: [{ id: "backup", label: tr("Backup"), paths: ["/backup", "/migration", "/cloudsync", "/cloudmounts", "/tiering"] }],
  },
  {
    id: "apps", label: tr("Applications"), icon: AppWindow,
    groups: [
      { id: "appcenter", label: tr("App Center"), paths: ["/apps"] },
      { id: "agenda", label: tr("Agenda"), paths: ["/agenda"] },
      { id: "dashboard", label: tr("Family dashboard"), paths: ["/family-dashboard"] },
      { id: "notes", label: tr("Notes"), paths: ["/notes"] },
      { id: "lists", label: tr("Lists"), paths: ["/lists"] },
      { id: "recipes", label: tr("Recipes"), paths: ["/recipes"] },
      { id: "meals", label: tr("Meal planning"), paths: ["/meals"] },
      { id: "budget", label: tr("Budget"), paths: ["/budget"] },
      { id: "warranty", label: tr("Warranties and invoices"), paths: ["/warranty"] },
      { id: "papers", label: tr("My papers"), paths: ["/papers"] },
      { id: "loans", label: tr("Loans"), paths: ["/loans"] },
      { id: "upkeep", label: tr("Upkeep"), paths: ["/upkeep"] },
      { id: "kitty", label: tr("Kitty"), paths: ["/kitty"] },
      { id: "emergency", label: tr("Emergency vault"), paths: ["/emergency"] },
      { id: "pets", label: tr("Pets"), paths: ["/pets"] },
      { id: "guests", label: tr("Guests"), paths: ["/guests"] },
      { id: "health", label: tr("Health record"), paths: ["/healthbook"] },
      { id: "parcels", label: tr("Parcels"), paths: ["/parcels"] },
      { id: "garden", label: tr("Plants and garden"), paths: ["/garden"] },
      { id: "subscriptions", label: tr("Subscriptions"), paths: ["/subscriptions"] },
      { id: "chat", label: tr("Chat"), paths: ["/chat"] },
      { id: "news", label: tr("News"), paths: ["/news"] },
      { id: "library", label: tr("Home library"), paths: ["/library"] },
      { id: "music", label: tr("Music"), paths: ["/music"] },
      { id: "school", label: tr("Homework and school"), paths: ["/school"] },
      { id: "passwords", label: tr("Passwords"), paths: ["/passwords"] },
      { id: "containers", label: tr("Containers"), paths: ["/docker/containers", "/docker/overview", "/docker/stacks", "/docker/images", "/docker/networks", "/docker/log", "/docker/settings"] },
      { id: "vms", label: tr("Virtual machines"), paths: ["/vms"] },
      { id: "surveillance", label: tr("Surveillance"), paths: ["/surveillance"] },
    ],
  },
  {
    id: "settings", label: tr("NAS settings"), icon: Settings,
    groups: [
      { id: "general", label: tr("General"), paths: ["/system/settings", "/system/schedules", "/system/routines", "/system/services", "/system/logs", "/system/terminal", "/fleet", "/system/ha"] },
      { id: "storage", label: tr("Storage"), paths: ["/storage/volumes", "/storage/disks", "/storage/analyzer", "/storage/duplicates", "/storage/raid", "/storage/zfs", "/storage/lvm", "/storage/iscsi", "/storage/ceph", "/storage/trends", "/storage/media"] },
      { id: "network", label: tr("Network"), paths: ["/system/network", "/system/remote"] },
      { id: "security", label: tr("Security"), paths: ["/system/security", "/system/guard", "/system/antivirus"] },
      { id: "updates", label: tr("Updates"), paths: ["/system/updates"] },
      { id: "hardware", label: tr("Hardware"), paths: ["/system/monitor", "/system/hardware", "/system/energy", "/system/ups"] },
    ],
  },
];

/** The menu with only the pages this user sees (sections and entries left empty go). */
export function visibleMenu(visible: (path: string) => boolean): MenuSection[] {
  return SIMPLE_MENU.map((s) => ({
    ...s,
    groups: s.groups.map((g) => ({ ...g, paths: g.paths.filter(visible) })).filter((g) => g.paths.length > 0),
  })).filter((s) => s.groups.length > 0);
}

/** The place of a page in the menu ("/" also holds the paths below no other entry).
 *  A sub-page is placed with its parent (/backup/sync with /backup). */
export function placeOf(menu: MenuSection[], path: string): { section: MenuSection; group: MenuGroup } | undefined {
  path = path.split("#")[0].split("?")[0];
  for (let p = path; ; p = p.slice(0, p.lastIndexOf("/"))) {
    for (const section of menu) {
      for (const group of section.groups) if (group.paths.includes(p)) return { section, group };
    }
    if (p.lastIndexOf("/") <= 0) return undefined;
  }
}

/** "NAS settings › Storage": where a page is in the menu, for the search. */
export function crumb(path: string): string | undefined {
  const p = placeOf(SIMPLE_MENU, path);
  if (!p) return undefined;
  return p.section.groups.length === 1 || p.group.label === p.section.label ? p.section.label : `${p.section.label} › ${p.group.label}`;
}
