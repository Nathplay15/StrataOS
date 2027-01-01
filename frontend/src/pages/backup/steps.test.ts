import { describe, expect, it } from "vitest";
import type { BackupTask } from "../../lib/types";
import { editorSteps, hasDestination, reachable, type StepState } from "./steps";

const all: StepState = { typed: true, sources: true, dest: true, fits: true, name: "Photos" };
const task = (o: Partial<BackupTask>) => ({ id: "", name: "", kind: "rsync", sources: [], destType: "local", destPath: "", cron: "", enabled: true, history: [], ...o }) as BackupTask;

describe("steps of the backup editor", () => {
  it("end on the summary, without the type when editing", () => {
    expect(editorSteps(false)).toEqual(["type", "what", "where", "when", "summary"]);
    expect(editorSteps(true)).toEqual(["what", "where", "when", "summary"]);
  });
  it("open one after the other", () => {
    const s = editorSteps(false);
    expect(reachable(s, { ...all, typed: false })).toBe(0);
    expect(reachable(s, { ...all, sources: false })).toBe(1);
    expect(reachable(s, { ...all, dest: false })).toBe(2);
    expect(reachable(s, { ...all, fits: false })).toBe(2);
    expect(reachable(s, { ...all, name: " " })).toBe(4);
    expect(reachable(s, all)).toBe(4);
  });
  it("know when the destination is filled in", () => {
    expect(hasDestination(task({}))).toBe(false);
    expect(hasDestination(task({ destPath: "/srv/strata/usb/x" }))).toBe(true);
    expect(hasDestination(task({ kind: "restic", destType: "datastore" }))).toBe(false);
    expect(hasDestination(task({ kind: "restic", destType: "datastore", datastore: "d1" }))).toBe(true);
    expect(hasDestination(task({ kind: "sync", destPath: "/x" }))).toBe(false);
  });
});
