import { describe, expect, it, vi } from "vitest";

vi.mock("../lib/i18n", () => ({ tr: (s: string) => s }));
const { APPS, DEFAULT_ORDER, orderApps, appForPath, pathOfApp } = await import("./apps");

describe("desktop app registry", () => {
  it("keeps the default order and unique ids", () => {
    const ids = APPS.map((a) => a.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect(new Set(DEFAULT_ORDER).size).toBe(DEFAULT_ORDER.length);
    for (const id of DEFAULT_ORDER) expect(ids, id).toContain(id);
    expect(ids.slice(0, DEFAULT_ORDER.length)).toEqual(DEFAULT_ORDER);
  });

  it("puts apps missing from the order after the others, in their given order", () => {
    const mk = (id: string) => ({ id }) as never;
    const out = orderApps([mk("z"), mk("b"), mk("y"), mk("a")], ["a", "b"]).map((a: { id: string }) => a.id);
    expect(out).toEqual(["a", "b", "z", "y"]);
  });

  it("gives every page one route, and routes back to their window", () => {
    const paths = APPS.flatMap((a) => [...(a.path ? [a.path] : []), ...(a.sections ?? []).map((s) => s.path)]);
    expect(new Set(paths).size).toBe(paths.length);
    for (const a of APPS) {
      expect(!!a.component !== !!a.sections, a.id).toBe(true);
      if (a.path) expect(appForPath(a.path)?.app.id).toBe(a.id);
      for (const s of a.sections ?? []) {
        expect(appForPath(s.path)).toEqual({ app: a, section: s.id });
        expect(pathOfApp(a.id, s.id)).toBe(s.path);
      }
    }
  });

  it("keeps the routes the browser tests rely on", () => {
    for (const p of ["/backup", "/system/remote", "/docker/containers", "/apps", "/photos", "/files", "/storage/analyzer", "/shares", "/users"]) expect(appForPath(p), p).toBeDefined();
  });
});
