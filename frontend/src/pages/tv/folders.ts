// What OK does in the Folders of the TV (kept apart from the page: no DOM).

export type Entry = { name: string; path: string; kind: "folder" | "video" | "audio" | "image"; size?: number };

/** What OK does on an entry of a folder: open it, or play from it (the
 * songs and pictures of the folder follow each other). */
export function folderAction(entries: Entry[], i: number): { kind: "open" | "video" | "music" | "pictures"; index: number; list: Entry[] } {
  const e = entries[i];
  if (!e || e.kind === "folder") return { kind: "open", index: i, list: [] };
  if (e.kind === "video") return { kind: "video", index: 0, list: [e] };
  const list = entries.filter((x) => x.kind === e.kind);
  return { kind: e.kind === "audio" ? "music" : "pictures", index: list.indexOf(e), list };
}
