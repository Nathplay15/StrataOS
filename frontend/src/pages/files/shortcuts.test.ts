import { describe, expect, it } from "vitest";
import { isMac, shortcutFor, shortcutLabel, typingTarget, type FileAction } from "./shortcuts";

describe("Files shortcuts", () => {
  it("maps the keys on Windows and Linux", () => {
    expect(shortcutFor({ key: "c", ctrlKey: true }, false)).toBe("copy");
    expect(shortcutFor({ key: "C", ctrlKey: true }, false)).toBe("copy"); // caps lock
    expect(shortcutFor({ key: "x", ctrlKey: true }, false)).toBe("cut");
    expect(shortcutFor({ key: "v", ctrlKey: true }, false)).toBe("paste");
    expect(shortcutFor({ key: "a", ctrlKey: true }, false)).toBe("selectAll");
    expect(shortcutFor({ key: "F2" }, false)).toBe("rename");
    expect(shortcutFor({ key: "Delete" }, false)).toBe("delete");
    expect(shortcutFor({ key: "Enter" }, false)).toBe("open");
    expect(shortcutFor({ key: "Enter", altKey: true }, false)).toBe("properties");
  });
  it("uses ⌘ on a Mac, and never the other modifier", () => {
    expect(shortcutFor({ key: "c", metaKey: true }, true)).toBe("copy");
    expect(shortcutFor({ key: "c", ctrlKey: true }, true)).toBeNull();
    expect(shortcutFor({ key: "c", metaKey: true }, false)).toBeNull();
    expect(shortcutFor({ key: "Backspace", metaKey: true }, true)).toBe("delete");
    expect(shortcutFor({ key: "Backspace", ctrlKey: true }, false)).toBeNull();
  });
  it("ignores plain letters, Shift and other combinations", () => {
    expect(shortcutFor({ key: "c" }, false)).toBeNull();
    expect(shortcutFor({ key: "c", ctrlKey: true, shiftKey: true }, false)).toBeNull();
    expect(shortcutFor({ key: "c", ctrlKey: true, altKey: true }, false)).toBeNull();
    expect(shortcutFor({ key: "Enter", ctrlKey: true }, false)).toBeNull();
    expect(shortcutFor({ key: "Backspace" }, false)).toBeNull();
  });
  it("writes every shortcut for both keyboards", () => {
    const all: FileAction[] = ["open", "copy", "cut", "paste", "rename", "delete", "properties", "selectAll"];
    for (const a of all) {
      expect(shortcutLabel(a, false)).not.toBe("");
      expect(shortcutLabel(a, true)).not.toBe("");
    }
    expect(shortcutLabel("copy", false)).toBe("Ctrl+C");
    expect(shortcutLabel("copy", true)).toBe("⌘C");
    expect(shortcutLabel("properties", false)).toBe("Alt+Enter");
  });
  it("tells a Mac from its platform string", () => {
    expect(isMac("MacIntel")).toBe(true);
    expect(isMac("Linux x86_64")).toBe(false);
    expect(isMac("Win32")).toBe(false);
  });
  it("leaves keys typed in fields alone", () => {
    expect(typingTarget({ tagName: "INPUT" } as unknown as EventTarget)).toBe(true);
    expect(typingTarget({ tagName: "INPUT", type: "search" } as unknown as EventTarget)).toBe(true);
    expect(typingTarget({ tagName: "INPUT", type: "checkbox" } as unknown as EventTarget)).toBe(false); // a row's tick box
    expect(typingTarget({ tagName: "TEXTAREA" } as unknown as EventTarget)).toBe(true);
    expect(typingTarget({ tagName: "DIV", isContentEditable: true } as unknown as EventTarget)).toBe(true);
    expect(typingTarget({ tagName: "DIV" } as unknown as EventTarget)).toBe(false);
    expect(typingTarget(null)).toBe(false);
  });
});
