import { useEffect } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "./api";

export type BadgeSummary = { free: number; total: number; raid?: "ok" | "rebuilding" | "degraded" | "failed" | "none"; lastBackup?: string; backups: number };
export type BadgeState = { enabled: boolean; count: number; level: "ok" | "warning" | "error"; problems: { kind: string; message: string }[]; summary: BadgeSummary };

// The number on the icon of the installed web app (Badging API): how many
// things need attention, the same number as the status of the Overview ("2
// things to look at"), refreshed while the app is open; the service worker
// updates it from push notifications. The Badging API shows only a number
// (or a dot): the summary of the answer (free space, RAID, last backup) is
// for the desktop and Android apps.
// Support: installed web apps on Chrome and Edge for desktop, Chrome on
// Android, and iOS/iPadOS 16.4+ for an app added to the Home Screen with
// notifications allowed. Elsewhere setAppBadge does not exist: nothing
// happens.
type BadgeNav = Navigator & { setAppBadge?: (n?: number) => Promise<void>; clearAppBadge?: () => Promise<void> };

export function AppBadge() {
  const nav = navigator as BadgeNav;
  const supported = typeof nav.setAppBadge === "function";
  const badge = useQuery({ queryKey: ["me-badge"], queryFn: () => api.get<BadgeState>("/api/me/badge"), enabled: supported, refetchInterval: 120000, staleTime: 60000 });
  const n = badge.data ? (badge.data.enabled ? badge.data.count : 0) : null;
  useEffect(() => {
    if (!supported || n === null) return;
    (n > 0 ? nav.setAppBadge!(n) : nav.clearAppBadge!()).catch(() => {});
  }, [n, supported, nav]);
  return null;
}
