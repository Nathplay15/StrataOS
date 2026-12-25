import { describe, expect, it } from "vitest";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { WebAppIcon, webAppColors } from "./WebAppIcon";

// An App Center icon is never a blank tile: without a picture (or when it fails
// to load, same branch) it is a coloured tile with a glyph.
describe("WebAppIcon", () => {
  it("draws a glyph on a coloured tile when the app has no picture", () => {
    const html = renderToStaticMarkup(createElement(WebAppIcon, { app: { id: "homepage", name: "Homepage", icon: "", url: "http://nas:3000" } }));
    expect(html).toContain("data-icon-fallback");
    expect(html).toContain("linear-gradient");
    expect(html.match(/<svg/g)?.length).toBeGreaterThanOrEqual(2); // the glyph and the external-link badge
  });
  it("shows the picture when there is one", () => {
    const html = renderToStaticMarkup(createElement(WebAppIcon, { app: { id: "x", name: "X", icon: "https://example.com/x.svg", url: "http://nas:1" } }));
    expect(html).toContain('<img src="https://example.com/x.svg"');
    expect(html).not.toContain("data-icon-fallback");
  });
  it("picks the same colours for the same name", () => {
    expect(webAppColors("Homepage")).toEqual(webAppColors("Homepage"));
    expect(webAppColors("")).toHaveLength(2);
  });
});
