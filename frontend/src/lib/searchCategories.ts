// Categories of the global search (its chips): which groups of results each
// one shows. No imports: tested alone.

export const CATEGORIES = ["all", "files", "apps", "settings", "help", "system"] as const;
export type Category = (typeof CATEGORIES)[number];

const OF: Record<string, Exclude<Category, "all">> = {
  shares: "files", files: "files", labeled: "files", content: "files",
  apps: "apps", appdata: "apps",
  settings: "settings",
  help: "help",
  vms: "system", docker: "system", users: "system",
};

/** The category of a group of results (an unknown group: system). */
export const categoryOf = (group: string): Exclude<Category, "all"> => OF[group] ?? "system";

/** Whether a group is shown under a category. */
export const inCategory = (group: string, cat: Category) => cat === "all" || categoryOf(group) === cat;

/** How many results of a group are listed: its own limit under All, more under its category. */
export const groupLimit = (max: number, cat: Category) => (cat === "all" ? max : Math.max(max, 30));

/** The chips offered: System only for administrators. */
export const categoriesFor = (admin: boolean): Category[] => CATEGORIES.filter((c) => admin || c !== "system");
