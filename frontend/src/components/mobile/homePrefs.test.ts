import { describe, expect, it } from "vitest";
import { homeApps, moveCard, shownCards, toggleCard, togglePinned, HOME_APP_SLOTS } from "./homePrefs";

describe("phone home apps", () => {
  const all = ["overview", "files", "photos", "albums", "notes", "music", "storage", "control", "backup", "appcenter", "media", "help"];
  it("starts with the defaults the person can open, never the home itself", () => {
    const l = homeApps(null, all);
    expect(l).toHaveLength(HOME_APP_SLOTS);
    expect(l.slice(0, 3)).toEqual(["files", "photos", "music"]);
    expect(l).not.toContain("overview");
  });
  it("fills up with other apps for a person with few defaults", () => {
    expect(homeApps(null, ["overview", "files", "help", "notes", "links"])).toEqual(["files", "notes", "help", "links"]);
  });
  it("keeps the saved choice, without apps gone or repeated", () => {
    expect(homeApps(["music", "gone", "files", "music"], all)).toEqual(["music", "files"]);
    expect(homeApps([], all)).toEqual([]);
  });
  it("pins and unpins", () => {
    expect(togglePinned(["a", "b"], "c", true)).toEqual(["a", "b", "c"]);
    expect(togglePinned(["a", "b"], "a", false)).toEqual(["b"]);
    expect(togglePinned(["a", "b"], "a", true)).toEqual(["b", "a"]);
  });
});

describe("phone home cards", () => {
  it("defaults, and hides the administrator's cards from others", () => {
    expect(shownCards(null, true)).toEqual(["storage", "protection", "updates", "resources"]);
    expect(shownCards(null, false)).toEqual(["storage", "resources"]);
    expect(shownCards(["access", "nope", "storage", "storage"], false)).toEqual(["storage"]);
  });
  it("moves and toggles", () => {
    expect(moveCard(["storage", "updates"], "updates", -1)).toEqual(["updates", "storage"]);
    expect(moveCard(["storage", "updates"], "storage", -1)).toEqual(["storage", "updates"]);
    expect(toggleCard(["storage"], "access", true)).toEqual(["storage", "access"]);
    expect(toggleCard(["storage", "access"], "storage", false)).toEqual(["access"]);
  });
});
