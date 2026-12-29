import { describe, expect, it } from "vitest";
import type { ContainerStats, Stack } from "../../lib/types";
import { dockerDataSize, exampleCompose, imageParts, nasShare, netRates, projectCounts, stateTone, switchOn, withDataDir } from "./dockerCards";

const st = (rx: number, tx: number): ContainerStats => ({ cpuPercent: 0, memUsage: 0, memLimit: 0, netRx: rx, netTx: tx, blockRead: 0, blockWrite: 0, pids: 1 });

describe("imageParts", () => {
  it("splits name and version", () => {
    expect(imageParts("nginx")).toEqual({ name: "nginx", version: "latest" });
    expect(imageParts("nginx:1.27-alpine")).toEqual({ name: "nginx", version: "1.27-alpine" });
    expect(imageParts("docker.io/library/redis:7")).toEqual({ name: "redis", version: "7" });
    expect(imageParts("ghcr.io/org/app:2.0.1")).toEqual({ name: "org/app", version: "2.0.1" });
    expect(imageParts("localhost:5000/tool")).toEqual({ name: "tool", version: "latest" });
    expect(imageParts("registry.example:443/team/app:v3")).toEqual({ name: "team/app", version: "v3" });
    expect(imageParts("org/app@sha256:0123456789abcdef0123")).toEqual({ name: "org/app", version: "0123456789ab" });
    expect(imageParts("org/app:1.0@sha256:0123456789abcdef0123")).toEqual({ name: "org/app", version: "0123456789ab" });
    expect(imageParts("sha256:fedcba9876543210fedcba")).toEqual({ name: "fedcba987654", version: "" });
  });
});

describe("netRates", () => {
  it("gives bytes per second, 0 without history or after a restart", () => {
    expect(netRates(undefined, { a: st(100, 50) }, 5)).toEqual({ a: { rx: 0, tx: 0 } });
    expect(netRates({ a: st(100, 50) }, { a: st(600, 150) }, 5)).toEqual({ a: { rx: 100, tx: 20 } });
    expect(netRates({ a: st(600, 150) }, { a: st(10, 10) }, 5)).toEqual({ a: { rx: 0, tx: 0 } });
    expect(netRates({ a: st(1, 1) }, { a: st(5, 5), b: st(9, 9) }, 0)).toEqual({ a: { rx: 0, tx: 0 }, b: { rx: 0, tx: 0 } });
  });
});

describe("dockerDataSize", () => {
  it("adds images, volumes, containers and cache, without unmeasured sizes", () => {
    expect(dockerDataSize(undefined)).toBe(0);
    expect(dockerDataSize({ LayersSize: 1000, Volumes: [{ UsageData: { Size: 200 } }, { UsageData: { Size: -1 } }, {}], Containers: [{ SizeRw: 30 }, {}], BuildCache: null })).toBe(1230);
    expect(dockerDataSize({ Volumes: null, Containers: null, BuildCache: [{ Size: 7 }] })).toBe(7);
  });
});

describe("nasShare", () => {
  it("divides by the processors and stays within 0–100", () => {
    expect(nasShare(200, 4)).toBe(50);
    expect(nasShare(50, undefined)).toBe(50);
    expect(nasShare(900, 4)).toBe(100);
    expect(nasShare(-3, 2)).toBe(0);
  });
});

describe("cards", () => {
  it("counts projects and maps states", () => {
    const s = (status: Stack["status"]): Stack => ({ name: status, status, services: 1, running: 0, modifiedAt: "" });
    expect(projectCounts([s("running"), s("partial"), s("stopped")])).toEqual({ running: 2, total: 3 });
    expect(projectCounts([])).toEqual({ running: 0, total: 0 });
    expect([switchOn("running"), switchOn("paused"), switchOn("exited"), switchOn("created")]).toEqual([true, true, false, false]);
    expect([stateTone("running"), stateTone("paused"), stateTone("dead"), stateTone("exited")]).toEqual(["ok", "warn", "danger", "neutral"]);
  });
});

describe("new project", () => {
  it("adds DATA_DIR once", () => {
    expect(withDataDir("", "")).toBe("");
    expect(withDataDir("A=1", "")).toBe("A=1");
    expect(withDataDir("", "/srv/strata/d/x")).toBe("DATA_DIR=/srv/strata/d/x\n");
    expect(withDataDir("A=1", "/srv/strata/d/x")).toBe("A=1\nDATA_DIR=/srv/strata/d/x\n");
    expect(withDataDir("export DATA_DIR = /y", "/srv/strata/d/x")).toBe("export DATA_DIR = /y");
    expect(withDataDir("# DATA_DIR=/y", "/srv/strata/d/x")).toBe("# DATA_DIR=/y\nDATA_DIR=/srv/strata/d/x\n");
  });
  it("writes the example with the account and the folder", () => {
    const a = exampleCompose({ uid: 1001, gid: 100 }, "/srv/strata/d/web");
    expect(a).toContain("PUID=1001");
    expect(a).toContain("PGID=100");
    expect(a).toContain("${DATA_DIR}/html:/usr/share/nginx/html:ro");
    expect(a).toContain("${TZ:-UTC}");
    const b = exampleCompose(null, "");
    expect(b).toContain("PUID=1000");
    expect(b).toContain("/srv/strata/web/html:");
  });
});
