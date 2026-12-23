import { describe, expect, it } from "vitest";
import { chatParts, initials, onlyEmoji } from "./chatText";

describe("chatParts", () => {
  it("keeps text as text, HTML included", () => {
    expect(chatParts("<img src=x onerror=alert(1)>")).toEqual([{ t: "text", v: "<img src=x onerror=alert(1)>" }]);
  });
  it("links http(s) addresses only, without the final punctuation", () => {
    const p = chatParts("voir https://example.org/a?b=1. et javascript:alert(1) ou data:text/html,x");
    expect(p[1]).toEqual({ t: "link", v: "https://example.org/a?b=1", href: "https://example.org/a?b=1" });
    expect(p.filter((x) => x.t === "link")).toHaveLength(1);
    expect(p.map((x) => x.v).join("")).toBe("voir https://example.org/a?b=1. et javascript:alert(1) ou data:text/html,x");
  });
  it("keeps a parenthesis that belongs to the address", () => {
    expect(chatParts("https://fr.wikipedia.org/wiki/Paris_(ville)")[0].v).toBe("https://fr.wikipedia.org/wiki/Paris_(ville)");
    expect(chatParts("(https://example.org)")[1].v).toBe("https://example.org");
  });
});

describe("helpers", () => {
  it("emoji only", () => {
    expect(onlyEmoji("😀")).toBe(true);
    expect(onlyEmoji("👍🏽 ❤️")).toBe(true);
    expect(onlyEmoji("ok 😀")).toBe(false);
    expect(onlyEmoji("123")).toBe(false);
  });
  it("initials", () => {
    expect(initials("alice")).toBe("AL");
    expect(initials("jean.dupont")).toBe("JD");
  });
});
