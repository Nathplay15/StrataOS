import { beforeEach, describe, expect, it } from "vitest";
import { ASK_EVERY_MS, askNow, availableVersion, resetAsk } from "./updateCheck";

describe("update check on open", () => {
  beforeEach(resetAsk);

  it("asks once, then not again for a while", () => {
    const t = 1_000_000;
    expect(askNow(t)).toBe(true);
    expect(askNow(t + 1000)).toBe(false);
    expect(askNow(t + ASK_EVERY_MS - 1)).toBe(false);
    expect(askNow(t + ASK_EVERY_MS)).toBe(true);
  });

  it("asks again when the clock went back", () => {
    expect(askNow(5_000_000)).toBe(true);
    expect(askNow(4_000_000)).toBe(true);
  });

  it("finds the version to install", () => {
    const v = { running: "0.26.0", installed: "0.26.0", candidate: "0.26.1", repository: true };
    expect(availableVersion(v)).toBe("0.26.1");
    expect(availableVersion({ ...v, candidate: "0.26.0" })).toBe("");
    expect(availableVersion({ ...v, candidate: "(none)" })).toBe("");
    expect(availableVersion({ ...v, candidate: "" })).toBe("");
    expect(availableVersion(undefined)).toBe("");
  });
});
