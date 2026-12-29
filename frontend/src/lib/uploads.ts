import { useSyncExternalStore } from "react";

// Uploads started from this browser (Files), listed in the Uploads tab of the
// Task Center while the page stays open. The NAS does not know them as tasks:
// they live here only, the last 20 kept.

export interface Upload {
  id: number;
  name: string;
  /** 0 to 100. */
  progress: number;
  status: "running" | "success" | "failed";
  started: string;
  error?: string;
}

let list: Upload[] = [];
let next = 1;
const subs = new Set<() => void>();
const emit = () => subs.forEach((f) => f());

function patch(id: number, p: Partial<Upload>) {
  list = list.map((u) => (u.id === id ? { ...u, ...p } : u));
  emit();
}

/** Records an upload; the returned functions report its progress and its end. */
export function startUpload(name: string, now: Date = new Date()) {
  const id = next++;
  list = [{ id, name, progress: 0, status: "running" as const, started: now.toISOString() }, ...list].slice(0, 20);
  emit();
  return {
    progress: (pct: number) => patch(id, { progress: Math.max(0, Math.min(100, pct)) }),
    done: () => patch(id, { progress: 100, status: "success" }),
    fail: (error?: string) => patch(id, { status: "failed", error }),
  };
}

/** The uploads now, newest first. */
export const uploads = (): Upload[] => list;

/** Forgets the finished uploads (the running ones stay). */
export function clearFinishedUploads() {
  list = list.filter((u) => u.status === "running");
  emit();
}

function subscribe(f: () => void) {
  subs.add(f);
  return () => {
    subs.delete(f);
  };
}

/** The uploads, re-rendered when they change. */
export function useUploads(): Upload[] {
  return useSyncExternalStore(subscribe, uploads, uploads);
}
