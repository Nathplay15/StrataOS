// The tabs of the Task Center (the tasks menu of the top bar): uploads made
// from this browser, file tasks of the NAS, and everything else. No imports:
// kept apart so it can be tested on its own.

export const TASK_TABS = ["uploads", "files", "other"] as const;
export type TaskTab = (typeof TASK_TABS)[number];

/** Job types of the NAS (jobs.Manager.Start in the backend) that work on files. */
const FILE_TYPES = new Set(["files", "extract", "duplicates", "recode", "acl", "cloudsync", "move", "analyzer", "fulltext", "upload"]);

/** The tab of a NAS job, from its type. */
export function tabOfJob(type: string | undefined): TaskTab {
  if (type === "upload") return "uploads";
  return type && FILE_TYPES.has(type) ? "files" : "other";
}

/** The tab shown when the menu opens: the first with something running, else the first with anything, else Other. */
export function firstTab(counts: Record<TaskTab, { running: number; total: number }>): TaskTab {
  return TASK_TABS.find((t) => counts[t].running > 0) ?? TASK_TABS.find((t) => counts[t].total > 0) ?? "other";
}
