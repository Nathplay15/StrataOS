import { useEffect } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "./api";

export type BadgeState = { enabled: boolean; count: number; problems: { kind: string; message: string }[] };

// The number on the icon of the installed web app (Badging API): how many
// problems need attention (disks, RAID, space, backups), refreshed while the
// app is open; the service worker updates it from push notifications.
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
