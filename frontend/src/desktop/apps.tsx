import type { UIInfo } from "../lib/types";
import { appOff, assistantShown, shown } from "../lib/uilevel";
import type { AppDef } from "./appTypes";
import { coreApps } from "./appdefs/core";
import { filesApps } from "./appdefs/files";
import { photosApps } from "./appdefs/photos";
import { mediaApps } from "./appdefs/media";
import { familyApps } from "./appdefs/family";
import { systemApps } from "./appdefs/system";
import { storageApps } from "./suites/storage";
import { controlApps } from "./suites/control";
import { dockerApps } from "./suites/docker";
import { backupApps } from "./suites/backup";

export type { AppDef, Section, SectionTab, PageComponent } from "./appTypes";

// The registry of desktop apps. Each app is defined in the file of its
// area (desktop/appdefs/*.tsx for single windows, desktop/suites/*.tsx for
// the suites with a side menu), so that work on one area touches its own
// file only. This file only puts them together and holds the helpers.

/** Default order of the desktop icons and of the launcher (people who never
 *  moved an icon see them in this order). Apps not listed come after, in
 *  the order of their files. */
export const DEFAULT_ORDER = [
  "overview", "files", "photos", "albums", "notes", "lists", "recipes", "budget", "warranty", "journal", "familytree", "papers", "upkeep", "pets", "health", "parcels", "garden", "subscriptions", "chat", "news", "music", "meals", "media", "links", "agenda", "dashboard", "loans", "kitty", "emergency", "guests", "library", "school", "downloads", "assistant", "myvpn", "passwords",
  "storage", "control", "backup", "migration", "cloudsync", "cloudmounts", "tiering", "appcenter", "docker", "surveillance", "vms", "help", "fleet", "monitor", "logs", "terminal",
];

/** Puts the apps in DEFAULT_ORDER, the others after in their given order. */
export function orderApps(all: AppDef[], order: string[] = DEFAULT_ORDER): AppDef[] {
  const rank = new Map(order.map((id, i) => [id, i]));
  return all.map((a, i) => ({ a, r: rank.get(a.id) ?? order.length + i })).sort((x, y) => x.r - y.r).map((x) => x.a);
}

export const APPS: AppDef[] = orderApps([...coreApps, ...filesApps, ...photosApps, ...mediaApps, ...familyApps, ...storageApps, ...controlApps, ...backupApps, ...dockerApps, ...systemApps]);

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

/** The page behind a link (search shortcuts, Help's "Coming from…" table)
 *  belongs to an app that is not installed, or turned off for this user:
 *  left out like in the menus (appOff). */
export function pageOff(ui: UIInfo, path: string, admin: boolean): boolean {
  return appOff(ui, appForPath(path)?.app.app, admin);
}

/** Classic route of an app window (of its section for a suite). */
export function pathOfApp(id: string, section?: string): string | undefined {
  const app = appById(id);
  if (!app) return undefined;
  if (!app.sections) return app.path;
  return (app.sections.find((s) => s.id === section) ?? app.sections[0]).path;
}

export { AppIcon } from "./AppIcon";
