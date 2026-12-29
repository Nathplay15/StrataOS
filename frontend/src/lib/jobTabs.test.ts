import { describe, expect, it } from "vitest";
import { firstTab, tabOfJob } from "./jobTabs";
import { clearFinishedUploads, startUpload, uploads } from "./uploads";

describe("Task Center tabs", () => {
  it("puts file tasks in Files and the rest in Other", () => {
    expect(tabOfJob("files")).toBe("files");
    expect(tabOfJob("extract")).toBe("files");
    expect(tabOfJob("cloudsync")).toBe("files");
    expect(tabOfJob("backup")).toBe("other");
    expect(tabOfJob("apt")).toBe("other");
    expect(tabOfJob(undefined)).toBe("other");
    expect(tabOfJob("upload")).toBe("uploads");
  });

  it("opens on the tab with something running, else something listed, else Other", () => {
    const z = { running: 0, total: 0 };
    expect(firstTab({ uploads: z, files: z, other: z })).toBe("other");
    expect(firstTab({ uploads: z, files: { running: 0, total: 2 }, other: { running: 1, total: 1 } })).toBe("other");
    expect(firstTab({ uploads: { running: 0, total: 1 }, files: { running: 0, total: 2 }, other: z })).toBe("uploads");
    expect(firstTab({ uploads: { running: 0, total: 1 }, files: { running: 1, total: 2 }, other: z })).toBe("files");
  });
});

describe("uploads of this browser", () => {
  it("records progress, the end and failures, newest first", () => {
    clearFinishedUploads();
    const a = startUpload("a.txt", new Date(0));
    const b = startUpload("b.txt", new Date(1000));
    a.progress(150);
    expect(uploads().map((u) => u.name)).toEqual(["b.txt", "a.txt"]);
    expect(uploads()[1].progress).toBe(100);
    a.done();
    b.fail("Send failed");
    expect(uploads().map((u) => u.status)).toEqual(["failed", "success"]);
    clearFinishedUploads();
    expect(uploads()).toEqual([]);
  });

  it("keeps the last 20 only", () => {
    const all = Array.from({ length: 25 }, (_, i) => startUpload(`f${i}`));
    expect(uploads()).toHaveLength(20);
    expect(uploads()[0].name).toBe("f24");
    all.forEach((u) => u.done());
    clearFinishedUploads();
  });
});
