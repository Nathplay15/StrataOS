import { describe, expect, it } from "vitest";
import { ADMIN_WIDGETS, WIDGET_CATEGORY, WIDGET_IDS, galleryGroups, widgetLimit } from "./widgetList";

describe("widget gallery", () => {
  it("puts every widget in exactly one group, in the gallery of an administrator", () => {
    const ids = galleryGroups(true).flatMap((g) => g.ids);
    expect([...ids].sort()).toEqual([...WIDGET_IDS].sort());
    for (const id of WIDGET_IDS) expect(WIDGET_CATEGORY[id], id).toBeTruthy();
  });

  it("leaves the administrators' widgets and the empty groups out for other accounts", () => {
    const groups = galleryGroups(false);
    const ids = groups.flatMap((g) => g.ids);
    for (const id of ids) expect(ADMIN_WIDGETS.has(id), id).toBe(false);
    expect(groups.every((g) => g.ids.length > 0)).toBe(true);
    expect(groups.map((g) => g.category)).not.toContain("apps");
  });

  it("counts the widgets each account may add", () => {
    expect(widgetLimit(true)).toBe(WIDGET_IDS.length);
    expect(widgetLimit(false)).toBe(WIDGET_IDS.length - ADMIN_WIDGETS.size);
  });
});
