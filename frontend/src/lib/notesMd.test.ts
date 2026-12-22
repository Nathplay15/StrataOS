import { describe, expect, it } from "vitest";
import { inline, parse, safeHref, taskCount, toggleTask, toHTML } from "./notesMd";

describe("notes markdown", () => {
  it("parses blocks", () => {
    const b = parse("# Titre\n\nUn **gras** et *italique*\nligne 2\n\n- [ ] lait\n- [x] pain\n  - sous\n\n1. un\n2. deux\n\n> cité\n\n---\n\n```\n<b>code</b>\n```");
    expect(b.map((x) => x.t)).toEqual(["h", "p", "list", "list", "quote", "hr", "code"]);
    const list = b[2];
    if (list.t !== "list") throw new Error("list");
    expect(list.items.map((i) => [i.task, i.done, i.line])).toEqual([[true, false, 5], [true, true, 6]]);
    expect(list.items[1].sub[0].t).toBe("list");
    expect(taskCount(b)).toEqual([2, 1]);
    const ol = b[3];
    expect(ol.t === "list" && ol.ordered && ol.items.length).toBe(2);
  });

  it("ticks the right line", () => {
    const src = "a\n- [ ] lait\n- [x] pain";
    expect(toggleTask(src, 1)).toBe("a\n- [x] lait\n- [x] pain");
    expect(toggleTask(src, 2)).toBe("a\n- [ ] lait\n- [ ] pain");
    expect(toggleTask(src, 0)).toBe(src);
    // Sub-items keep their source line.
    const b = parse("- un\n  - [ ] deux");
    const l = b[0];
    if (l.t !== "list") throw new Error("list");
    const sub = l.items[0].sub[0];
    expect(sub.t === "list" && sub.items[0].line).toBe(1);
  });

  it("never lets HTML or unsafe links through", () => {
    const html = toHTML(parse("<img src=x onerror=alert(1)> [x](javascript:alert(1)) ![a](https://tracker.example/p.png) ![b](/api/notes/abc/files/def)\n\n```\n<script>\n```"));
    expect(html).not.toContain("<img src=x");
    expect(html).toContain("&lt;img src=x onerror=alert(1)&gt;");
    expect(html).not.toContain("javascript:");
    expect(html).not.toContain("tracker.example");
    expect(html).toContain('<img src="/api/notes/abc/files/def" alt="b">');
    expect(html).toContain("&lt;script&gt;");
    expect(safeHref("JavaScript:alert(1)")).toBeNull();
    expect(safeHref("data:text/html,x")).toBeNull();
    expect(safeHref("https://example.org")).toBe("https://example.org");
    expect(html).not.toMatch(/<a href="[^"]*"[^>]*on/);
  });

  it("parses inline marks", () => {
    expect(inline("snake_case_name")).toEqual([{ t: "text", v: "snake_case_name" }]);
    expect(inline("a `**x**` b")[1]).toEqual({ t: "code", v: "**x**" });
    expect(inline("voir https://example.org.")[1]).toEqual({ t: "a", href: "https://example.org", c: [{ t: "text", v: "https://example.org" }] });
    expect(inline("~~barré~~")[0].t).toBe("s");
    expect(inline("\\*pas italique\\*")).toEqual([{ t: "text", v: "*pas italique*" }]);
  });
});
