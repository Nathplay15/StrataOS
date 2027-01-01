import { describe, expect, it } from "vitest";
import { addExcludes, DEFAULT_EXCLUDES } from "./excludes";

describe("backup exclusions", () => {
  it("adds what is typed once", () => {
    expect(addExcludes(["*.tmp"], " cache/ , *.tmp\nnode_modules,,")).toEqual(["*.tmp", "cache/", "node_modules"]);
    expect(addExcludes([], "*.{iso,img}")).toEqual(["*.{iso,img}"]);
  });
  it("starts with names every kind of backup accepts", () => {
    for (const e of DEFAULT_EXCLUDES) expect(e).not.toMatch(/^-|[\n\0,{}]/); // never an option, never a separator
    expect(addExcludes([], DEFAULT_EXCLUDES.join("\n"))).toEqual(DEFAULT_EXCLUDES);
  });
});
