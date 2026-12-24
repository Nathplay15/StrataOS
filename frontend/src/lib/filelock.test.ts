import { describe, expect, it, vi } from "vitest";
import type { FileLabel, FileLock } from "./filelock";

vi.mock("./i18n", () => ({
  lang: "en",
  locale: "en-GB",
  tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_m, i: string) => String(a[Number(i)])),
}));

const { labelState, labelsOf, lockText, lockTime, syncLock, syncLocks } = await import("./filelock");

const lock = (p: Partial<FileLock>): FileLock => ({ path: "/srv/strata/v/Docs/a.odt", owner: "alice", name: "Alice", since: "2026-12-24T10:02:00", expires: "2026-12-24T18:02:00", source: "web", mine: false, ...p });

describe("locks", () => {
  it("shows the time alone today, the date otherwise", () => {
    const now = new Date("2026-12-24T12:00:00");
    expect(lockTime("2026-12-24T10:02:00", now)).toMatch(/10.02/);
    expect(lockTime("2026-12-20T10:02:00", now)).toMatch(/20/);
  });
  it("names the owner, or you", () => {
    const now = new Date("2026-12-24T12:00:00");
    expect(lockText(lock({}), now)).toMatch(/^Locked by Alice since 10.02/);
    expect(lockText(lock({ name: "" }), now)).toContain("alice");
    expect(lockText(lock({ mine: true }), now)).toMatch(/^Locked by you/);
  });
});

describe("labels", () => {
  const all: FileLabel[] = [{ id: "a", name: "Urgent", color: "red" }, { id: "b", name: "Done", color: "green" }];
  it("keeps the order of the shared folder", () => {
    expect(labelsOf(["b", "a", "zz"], all).map((l) => l.name)).toEqual(["Urgent", "Done"]);
    expect(labelsOf(undefined, all)).toEqual([]);
  });
  it("tells whether a selection carries a label", () => {
    expect(labelState("a", [{ labels: ["a"] }, { labels: ["a", "b"] }])).toBe("all");
    expect(labelState("b", [{ labels: ["a"] }, { labels: ["a", "b"] }])).toBe("some");
    expect(labelState("b", [{}, { labels: [] }])).toBe("none");
  });
});

describe("locks of a followed folder (desktop app)", () => {
  const base = { owner: "bob", name: "Bob", since: "2026-12-24T10:02:00", expires: "2026-12-24T18:02:00", deep: false, mine: false };
  it("gives the NAS path", () => {
    expect(syncLock("/srv/strata/v/Docs", { ...base, path: "Plans/a.dwg" }).path).toBe("/srv/strata/v/Docs/Plans/a.dwg");
    expect(syncLock("/srv/strata/v/Docs/", { ...base, path: "" }).path).toBe("/srv/strata/v/Docs");
    expect(syncLock("/srv/strata/v/Docs", { ...base, path: "x", source: "webdav" }).source).toBe("webdav");
    expect(syncLock("/srv/strata/v/Docs", { ...base, path: "x" }).source).toBe("web");
  });
  it("lists the others' locks first", () => {
    const got = syncLocks("/v/D", [{ ...base, path: "b", mine: true }, { ...base, path: "c" }, { ...base, path: "a" }]);
    expect(got.map((l) => l.path)).toEqual(["/v/D/a", "/v/D/c", "/v/D/b"]);
    expect(syncLocks("/v/D", undefined)).toEqual([]);
  });
});
