// Keyboard shortcuts of the Files app: what each key does, and how it is
// written in menus and tooltips (Ctrl on Windows and Linux, ⌘ on a Mac).

export type FileAction = "open" | "copy" | "cut" | "paste" | "rename" | "delete" | "properties" | "selectAll";

export type KeyLike = { key: string; ctrlKey?: boolean; metaKey?: boolean; altKey?: boolean; shiftKey?: boolean };

/** True on a Mac (or an iPad with a keyboard): ⌘ replaces Ctrl. */
export function isMac(platform = typeof navigator !== "undefined" ? navigator.platform || navigator.userAgent : ""): boolean {
  return /Mac|iPhone|iPad|iPod/i.test(platform);
}

/** The action of a key press in the file list, or null. */
export function shortcutFor(e: KeyLike, mac = isMac()): FileAction | null {
  if (e.shiftKey) return null;
  const mod = mac ? !!e.metaKey && !e.ctrlKey : !!e.ctrlKey && !e.metaKey;
  const key = e.key.length === 1 ? e.key.toLowerCase() : e.key;
  if (mod && !e.altKey) {
    switch (key) {
      case "c": return "copy";
      case "x": return "cut";
      case "v": return "paste";
      case "a": return "selectAll";
      case "Backspace": return mac ? "delete" : null;
    }
    return null;
  }
  if (e.ctrlKey || e.metaKey) return null;
  if (e.altKey) return key === "Enter" ? "properties" : null;
  switch (key) {
    case "Enter": return "open";
    case "F2": return "rename";
    case "Delete": return "delete";
  }
  return null;
}

/** How the shortcut of an action is written ("Ctrl+C", "⌘C"). */
export function shortcutLabel(a: FileAction, mac = isMac()): string {
  const mod = (k: string) => (mac ? `⌘${k}` : `Ctrl+${k}`);
  switch (a) {
    case "open": return mac ? "↩" : "Enter";
    case "copy": return mod("C");
    case "cut": return mod("X");
    case "paste": return mod("V");
    case "selectAll": return mod("A");
    case "rename": return "F2";
    case "delete": return mac ? "⌘⌫" : "Delete";
    case "properties": return mac ? "⌥↩" : "Alt+Enter";
  }
}

/** Keys typed in a field (search, rename…) are the field's, never the list's. */
export function typingTarget(t: EventTarget | null): boolean {
  const el = t as { tagName?: string; isContentEditable?: boolean; type?: string } | null;
  if (!el || !el.tagName) return false;
  if (el.tagName === "INPUT") return !/^(checkbox|radio|button|submit|reset)$/.test(el.type ?? "");
  return el.isContentEditable === true || /^(TEXTAREA|SELECT)$/.test(el.tagName);
}
