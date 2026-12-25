import { describe, expect, it } from "vitest";
import { timeZoneChoices } from "./timezones";

describe("timeZoneChoices", () => {
  it("keeps the list when the current zone is in it", () => {
    expect(timeZoneChoices(["Africa/Abidjan", "Europe/Paris"], "Europe/Paris")).toEqual(["Africa/Abidjan", "Europe/Paris"]);
  });
  it("puts a zone the list leaves out (UTC) first, so the list shows what will be sent", () => {
    expect(timeZoneChoices(["Africa/Abidjan", "Europe/Paris"], "UTC")[0]).toBe("UTC");
  });
  it("never returns an empty list", () => {
    expect(timeZoneChoices([], "")).toEqual(["Europe/Paris"]);
  });
});
