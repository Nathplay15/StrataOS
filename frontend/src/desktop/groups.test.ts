import { describe, expect, it } from "vitest";
import { addToGroup, desktopEntries, dissolveGroup, groupsOrDefault, makeGroup, nextGroupName, removeFromGroup, renameGroup, type IconGroup } from "./groups";
import { setWidgetOpt, visibleWidgets } from "./widgetList";
import { barShown } from "./topbar";

const shown = (g: IconGroup) => g.name || (g.id === "family" ? "Family" : "Group");

describe("desktop icon groups", () => {
  it("starts with the family apps together", () => {
    expect(groupsOrDefault(null, ["notes", "lists"])).toEqual([{ id: "family", name: "", apps: ["notes", "lists"] }]);
    expect(groupsOrDefault(null, [])).toEqual([]);
    expect(groupsOrDefault([], ["notes"])).toEqual([]);
  });

  it("makes a group from two icons, with a free name", () => {
    const start = groupsOrDefault(null, ["notes", "lists"]);
    const name = nextGroupName(start, "Group", shown);
    expect(name).toBe("Group");
    const { groups, id } = makeGroup(start, "files", "notes", name);
    expect(id).toBe("g1");
    expect(groups).toEqual([{ id: "family", name: "", apps: ["lists"] }, { id: "g1", name: "Group", apps: ["files", "notes"] }]);
    expect(nextGroupName(groups, "Group", shown)).toBe("Group 1");
    expect(makeGroup(groups, "a", "b", "x").id).toBe("g2");
  });

  it("moves icons between groups and drops empty groups", () => {
    let g: IconGroup[] = [{ id: "family", name: "", apps: ["notes"] }, { id: "g1", name: "", apps: ["files"] }];
    g = addToGroup(g, "g1", "notes");
    expect(g).toEqual([{ id: "g1", name: "", apps: ["files", "notes"] }]);
    expect(addToGroup(g, "nope", "x")).toBe(g);
    g = removeFromGroup(g, "files");
    expect(g).toEqual([{ id: "g1", name: "", apps: ["notes"] }]);
    expect(removeFromGroup(g, "notes")).toEqual([]);
    expect(dissolveGroup(g, "g1")).toEqual([]);
    expect(renameGroup(g, "g1", "  My   apps ")).toEqual([{ id: "g1", name: "My apps", apps: ["notes"] }]);
  });

  it("lists the desktop entries in order", () => {
    const groups = [{ id: "family", name: "", apps: ["notes", "lists"] }];
    expect(desktopEntries(["overview", "files", "notes", "storage", "lists", "help"], groups, ["help"])).toEqual(["overview", "files", "group:family", "storage"]);
    // A group with no icon shown here (simple mode, app switched off) is not drawn.
    expect(desktopEntries(["overview"], groups, [])).toEqual(["overview"]);
  });
});

describe("widget options and top bar", () => {
  it("keeps only what differs from the defaults", () => {
    expect(setWidgetOpt(undefined, "device", { size: "l" })).toEqual({ device: { size: "l" } });
    expect(setWidgetOpt({ device: { size: "l" } }, "device", { size: "m" })).toEqual({});
    expect(setWidgetOpt({ device: { size: "l" } }, "device", { pinned: true })).toEqual({ device: { size: "l", pinned: true } });
    expect(visibleWidgets(["device", "status"], { status: { pinned: true } }, false)).toEqual(["status"]);
    expect(visibleWidgets(["device", "status"], {}, true)).toEqual(["device", "status"]);
  });

  it("has no clock by default", () => {
    expect(barShown(undefined, "clock")).toBe(false);
    expect(barShown({ clock: true }, "clock")).toBe(true);
    expect(barShown(undefined, "gauges")).toBe(true);
    expect(barShown({ gauges: false }, "gauges")).toBe(false);
  });
});
