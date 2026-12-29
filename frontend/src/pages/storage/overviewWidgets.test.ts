import { describe, expect, it } from "vitest";
import { addWidget, availableWidgets, DEFAULT_STORAGE_WIDGETS, parseWidgets, removeWidget } from "./overviewWidgets";

describe("storage overview widgets", () => {
  it("reads the saved list", () => {
    expect(parseWidgets(null)).toEqual(DEFAULT_STORAGE_WIDGETS);
    expect(parseWidgets("not json")).toEqual(DEFAULT_STORAGE_WIDGETS);
    expect(parseWidgets('{"a":1}')).toEqual(DEFAULT_STORAGE_WIDGETS);
    expect(parseWidgets("[]")).toEqual([]);
    expect(parseWidgets('["temps","nope","temps",3,"volumes"]')).toEqual(["temps", "volumes"]);
  });
  it("adds and removes", () => {
    expect(availableWidgets(["volumes", "external"])).toEqual(["temps", "backups"]);
    expect(availableWidgets(["volumes", "external", "temps", "backups"])).toEqual([]);
    expect(addWidget(["volumes"], "temps")).toEqual(["volumes", "temps"]);
    expect(addWidget(["volumes"], "volumes")).toEqual(["volumes"]);
    expect(removeWidget(["volumes", "temps"], "volumes")).toEqual(["temps"]);
  });
});
