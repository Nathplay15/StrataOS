import type { BackupTask } from "../../lib/types";

// The numbered steps of the backup editor, and what each needs before the
// next one. Pure: unit tested in steps.test.ts.

export type StepId = "type" | "what" | "where" | "when" | "summary";

/** The type of an existing task never changes: editing starts at "what". */
export const editorSteps = (editing: boolean): StepId[] => (editing ? ["what", "where", "when", "summary"] : ["type", "what", "where", "when", "summary"]);

export interface StepState {
  /** A kind of backup is chosen. */
  typed: boolean;
  /** At least one folder, dataset, machine or remote folder. */
  sources: boolean;
  /** Where it goes is filled in. */
  dest: boolean;
  /** The copy fits on the USB disk. */
  fits: boolean;
  name: string;
}

export function stepReady(id: StepId, s: StepState): boolean {
  switch (id) {
    case "type": return s.typed;
    case "what": return s.sources;
    case "where": return s.dest && s.fits;
    case "when": return true;
    case "summary": return !!s.name.trim();
  }
}

/** The furthest step that can be opened: every one before it is complete. */
export function reachable(steps: StepId[], s: StepState): number {
  const i = steps.findIndex((id) => !stepReady(id, s));
  return i < 0 ? steps.length - 1 : i;
}

/** Whether the destination of a task is filled in. */
export function hasDestination(b: BackupTask): boolean {
  if (b.kind === "sync") return !!b.host && !!b.destPath;
  if (b.destType === "strataos") return !!b.vaultUrl || !!b.destPath;
  if (b.destType === "datastore") return !!b.datastore;
  return !!b.destPath;
}
