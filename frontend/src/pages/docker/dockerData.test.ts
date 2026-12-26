import { describe, expect, it } from "vitest";
import { SYSTEM_TARGET, defaultTarget, estimateMinutes, moveTargets, oldCopySize, volumeName, type DockerData } from "./dockerData";

const base: DockerData = {
  installed: true, root: "/var/lib/docker", rootVolume: "", appsVolume: "/srv/strata/data",
  apps: [{ from: "/srv/strata/data/apps/nextcloud", stacks: ["nextcloud"] }],
  volumes: [{ path: "/srv/strata/data", name: "data", free: 100 }, { path: "/srv/strata/ssd", name: "ssd", free: 500 }],
  oldCopy: [], moving: false,
};

describe("docker data move", () => {
  it("offers every volume while Docker is on the system disk", () => {
    expect(moveTargets(base).map((v) => v.path)).toEqual(["/srv/strata/data", "/srv/strata/ssd"]);
    expect(defaultTarget(base)).toBe("/srv/strata/ssd");
  });
  it("leaves out the volume that already holds everything", () => {
    const d = { ...base, root: "/srv/strata/data/.strata-docker", rootVolume: "/srv/strata/data" };
    expect(moveTargets(d).map((v) => v.path)).toEqual(["/srv/strata/ssd"]);
  });
  it("keeps Docker's volume when an app folder is elsewhere", () => {
    const d = { ...base, root: "/srv/strata/ssd/.strata-docker", rootVolume: "/srv/strata/ssd" };
    expect(moveTargets(d).map((v) => v.path)).toEqual(["/srv/strata/data", "/srv/strata/ssd"]);
    expect(defaultTarget(d)).toBe("/srv/strata/data");
  });
  it("has nothing to offer with one volume holding everything", () => {
    const d = { ...base, root: "/srv/strata/data/.strata-docker", rootVolume: "/srv/strata/data", volumes: [base.volumes[0]] };
    expect(moveTargets(d)).toEqual([]);
    expect(defaultTarget(d)).toBe("");
  });
  it("names volumes and rounds the estimate", () => {
    expect(volumeName(base, "/srv/strata/ssd")).toBe("ssd");
    expect(volumeName(base, "")).toBe("");
    expect(estimateMinutes(0)).toBe(2);
    expect(estimateMinutes(601)).toBe(11);
    expect(oldCopySize({ ...base, oldCopy: [{ path: "a", size: 3 }, { path: "b", size: 4 }] })).toBe(7);
  });
});

describe("docker data back to the system disk", () => {
  const onVol: DockerData = {
    ...base, root: "/srv/strata/ssd/.strata-docker", rootVolume: "/srv/strata/ssd", appsVolume: "/srv/strata/ssd",
    apps: [{ from: "/srv/strata/ssd/apps/nextcloud", stacks: ["nextcloud"] }],
    systemRoot: "/var/lib/docker", systemFree: 900, defaultAppsVolume: "/srv/strata/data",
  };
  it("offers the system disk when Docker's folder is on a volume, never first", () => {
    expect(moveTargets(onVol).map((v) => v.path)).toEqual(["/srv/strata/data", SYSTEM_TARGET]);
    expect(moveTargets(onVol).find((v) => v.system)?.free).toBe(900);
    expect(defaultTarget(onVol)).toBe("/srv/strata/data");
  });
  it("proposes the system disk when it is the only way", () => {
    const d = { ...onVol, volumes: [onVol.volumes[1]] };
    expect(moveTargets(d).map((v) => v.path)).toEqual([SYSTEM_TARGET]);
    expect(defaultTarget(d)).toBe(SYSTEM_TARGET);
  });
  it("does not offer it when Docker is already there, nor in the App Center", () => {
    expect(moveTargets({ ...base, systemRoot: "/var/lib/docker", systemFree: 900 }).some((v) => v.system)).toBe(false);
    expect(moveTargets(onVol, true).some((v) => v.system)).toBe(false);
    expect(defaultTarget(onVol, true)).toBe("/srv/strata/data");
  });
});
