import { describe, expect, it } from "vitest";
import { categoriesFor, categoryOf, groupLimit, inCategory } from "./searchCategories";

describe("search categories", () => {
  it("maps every group of results to a chip", () => {
    expect(categoryOf("files")).toBe("files");
    expect(categoryOf("content")).toBe("files");
    expect(categoryOf("shares")).toBe("files");
    expect(categoryOf("appdata")).toBe("apps");
    expect(categoryOf("settings")).toBe("settings");
    expect(categoryOf("help")).toBe("help");
    expect(categoryOf("users")).toBe("system");
    expect(categoryOf("unknown")).toBe("system");
  });

  it("shows every group under All and only its own under a chip", () => {
    expect(inCategory("docker", "all")).toBe(true);
    expect(inCategory("docker", "files")).toBe(false);
    expect(inCategory("labeled", "files")).toBe(true);
  });

  it("lists more under a chip than under All", () => {
    expect(groupLimit(6, "all")).toBe(6);
    expect(groupLimit(6, "apps")).toBe(30);
  });

  it("offers System to administrators only", () => {
    expect(categoriesFor(false)).not.toContain("system");
    expect(categoriesFor(true)).toContain("system");
    expect(categoriesFor(true)[0]).toBe("all");
  });
});
