// What the window does for the shell (src-tauri): the tray icon's state and
// menu, the tray's commands, and the actions coming from outside (file
// manager menus, pairing links).
import { useEffect, useRef } from "react";
import { invoke } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import { getCurrentWindow } from "@tauri-apps/api/window";
import { writeText } from "@tauri-apps/plugin-clipboard-manager";
import { enable as autostartOn } from "@tauri-apps/plugin-autostart";
import { agent, nas } from "./agent";
import { pref, setPref } from "./prefs";
import { notify, useApp } from "./state";
import { usePlayer } from "./player";
import { backupLine, useBackup } from "../pages/Computer";
import { t, tk } from "./i18n";
import type { Account, AgentState, BadgeSummary } from "./types";
import { ago, bytes } from "@nas/lib/format";
import type { PageId } from "../pages";
import type { ShareLink } from "@nas/lib/types";
import { inDays, expiresISO } from "@nas/components/ShareLinkModal";

type Summary = { state: "idle" | "syncing" | "paused" | "error"; text: string };

/** The state of the tray icon and its status line, over every account. */
export function summary(st: AgentState | undefined): Summary {
  const accs = (st?.accounts ?? []).filter((a) => a.paired);
  if (!accs.length) return { state: "paused", text: tk("summary.notpaired") };
  if (accs.some((a) => a.status.signedOut)) return { state: "error", text: tk("summary.signedout") };
  const pairs = accs.flatMap((a) => a.status.pairs ?? []);
  if (accs.every((a) => a.status.paused || !(a.status.pairs ?? []).length) && pairs.length && accs.every((a) => a.status.paused)) {
    return { state: "paused", text: tk("state.paused") };
  }
  if (pairs.some((p) => p.state === "brake")) return { state: "error", text: tk("state.brake") };
  if (pairs.some((p) => p.state === "error")) return { state: "error", text: tk("summary.error") };
  const busy = pairs.filter((p) => p.state === "syncing").reduce((n, p) => n + Math.max(1, p.pending - p.done), 0);
  if (busy > 0) return { state: "syncing", text: tk("summary.syncing", busy) };
  return { state: "idle", text: tk("state.uptodate") };
}

export const allPaused = (accs: Account[]) => accs.length > 0 && accs.every((a) => a.status.paused);

/** The NAS public address of a share link. */
export const linkURL = (server: string | undefined, id: string) => `${server ?? ""}/s/${id}`;

/** Problems of the NAS shown on the tray and the app icon (none when the
 *  user turned the badge off). */
export function badgeCount(st: AgentState | undefined): number {
  if (pref("badge") === "off") return 0;
  return (st?.accounts ?? []).filter((a) => a.paired && a.badge?.enabled).reduce((n, a) => n + (a.badge?.count ?? 0), 0);
}

/** The NAS in one line for the tray (NAS 0.21): "2.1 TB free · RAID OK ·
 *  NAS backed up 3 h ago". RAID and backup only for administrators (the
 *  NAS sends them to them only); "" without a summary. */
export function nasLine(s: BadgeSummary | undefined): string {
  if (!s) return "";
  const parts: string[] = [];
  if (s.total > 0) parts.push(t("{0} free", bytes(s.free)));
  const raid: Record<string, string> = { ok: t("RAID OK"), rebuilding: t("RAID rebuilding"), degraded: t("RAID degraded"), failed: t("RAID failed") };
  if (s.raid && raid[s.raid]) parts.push(raid[s.raid]);
  if (s.raid) parts.push(s.lastBackup ? t("NAS backed up {0}", ago(s.lastBackup)) : t("No NAS backup yet"));
  return parts.join(" · ");
}

/** The lines of the tray for every paired NAS (its name first when there
 *  are several). */
export function nasLines(st: AgentState | undefined): string {
  const accs = (st?.accounts ?? []).filter((a) => a.paired && a.badge?.summary);
  return accs
    .map((a) => {
      const line = nasLine(a.badge?.summary);
      return line && accs.length > 1 ? `${a.config.nasName || a.config.server || "NAS"}: ${line}` : line;
    })
    .filter(Boolean)
    .join("\n");
}

/** "2 things to look at", the words of the NAS status ("" at zero). */
export function attentionText(count: number): string {
  if (!count) return "";
  return count === 1 ? t("{0} thing to look at", 1) : t("{0} things to look at", count);
}

/** The global shortcut of the assistant window ("" = none, the default). */
export const assistantShortcut = () => pref("assistant-shortcut") ?? "";
export async function setAssistantShortcut(accel: string) {
  await invoke("set_assistant_shortcut", { accel });
  setPref("assistant-shortcut", accel || null);
}

/** Opens a page of the NAS web interface in a window of the app. */
export async function openWeb(account: string, path = "/", title = "StrataOS") {
  const r = await agent.post<{ url: string }>(`/v1/accounts/${encodeURIComponent(account)}/web`, { path });
  await invoke("open_web_window", { url: r.url, title, key: account });
}

type Bridge = { go: (page: PageId, params?: Record<string, string>) => void; pair: (link: string) => void };

type Action = { kind: "shareLink"; path: string } | { kind: "openOnNas"; path: string } | { kind: "lockOnNas"; path: string } | { kind: "pin"; path: string; pinned: boolean } | { kind: "deepLink"; url: string };

/** The items of the file manager menu, in the user's language (src-tauri integration.rs). */
export function fileMenuLabels() {
  return { share: t("Copy a StrataOS share link"), open: t("Open on the NAS"), lock: t("Lock or unlock on the NAS"), keep: t("Keep on this device"), free: t("Free up space") };
}

/** Where "Lock or unlock on the NAS" opens: the folder of the item in
 *  Files, the item chosen, its lock dialog open (lock changes each time,
 *  so asking again for the same file opens the dialog again). */
export function lockTarget(remote: string, now = Date.now()): Record<string, string> {
  const folder = remote.slice(0, remote.lastIndexOf("/")) || remote;
  return { path: folder, select: remote, lock: String(now) };
}

export function useShellBridge(b: Bridge) {
  const { state, setAccountId, accountId } = useApp();
  const player = usePlayer();
  const backup = useBackup(accountId).data;
  const ref = useRef({ b, state, setAccountId, player, backup });
  ref.current = { b, state, setAccountId, player, backup };

  // Tray: icon, status and texts of the menu; the number of problems.
  const sum = summary(state);
  const accs = (state?.accounts ?? []).filter((a) => a.paired);
  const paused = allPaused(accs);
  const count = badgeCount(state);
  const nasText = nasLines(state);
  const bline = backupLine(backup);
  const bpaused = !!backup?.config.paused;
  const song = player.current ? [player.current.title, player.current.artist].filter(Boolean).join(" · ") : "";
  useEffect(() => {
    void invoke("tray_update", {
      t: {
        state: sum.state, status: sum.text, paused, paired: accs.length > 0,
        pause: tk("action.pauseall"), resume: tk("action.resumeall"), sync: tk("action.syncnow"),
        web: tk("action.openweb"), open: t("Open StrataOS"), quit: t("Quit"),
        count, attention: attentionText(count), nas: nasText,
        backup: bline, backupNow: bline ? t("Back up now") : "", backupToggle: bline ? (bpaused ? t("Resume the backup") : t("Pause the backup")) : "",
        music: song, musicToggle: player.playing ? t("Pause") : t("Play"), musicNext: t("Next"),
      },
    }).catch(() => {});
  }, [sum.state, sum.text, paused, accs.length, count, nasText, bline, bpaused, song, player.playing]);

  useEffect(() => {
    const un = [
      listen<string>("tray", async (e) => {
        const { state: st, player: pl, backup: bk, b: br, setAccountId: setAcc } = ref.current;
        const paired = (st?.accounts ?? []).filter((a) => a.paired);
        try {
          if (e.payload === "problems") {
            // The page of the first problem, on its NAS.
            const a = paired.find((x) => (x.badge?.count ?? 0) > 0);
            if (a) setAcc(a.id);
            const kind = a?.badge?.problems?.[0]?.kind;
            br.go(kind === "backup" ? "backups" : kind === "update" ? "updates" : "storage");
          }
          if (e.payload === "backup-now") await agent.post("/v1/backup/run", {});
          if (e.payload === "backup-toggle") await agent.post("/v1/backup/pause", { on: !bk?.config.paused });
          if (e.payload === "music-toggle") pl.toggle();
          if (e.payload === "music-next") pl.next();
          if (e.payload === "pause") await agent.post("/v1/pause", { on: !allPaused(paired) });
          if (e.payload === "sync") await agent.post("/v1/sync-now", {});
          if (e.payload === "web" && paired[0]) await openWeb(paired[0].id);
        } catch (err) {
          void notify("StrataOS", String((err as Error).message ?? err));
        }
      }),
      listen("actions", () => void takeActions()),
      // The small assistant window opens a page here.
      listen<{ page: PageId; params?: Record<string, string>; account?: string }>("go", (e) => {
        const { b: br, setAccountId: setAcc } = ref.current;
        if (e.payload.account) setAcc(e.payload.account);
        br.go(e.payload.page, e.payload.params);
        const w = getCurrentWindow();
        void w.show().then(() => w.setFocus()).catch(() => {});
      }),
    ];
    void takeActions();
    // The file manager menu, when on, is written again in the current
    // language and with the items of this version (Lock or unlock, 0.22).
    void invoke<{ enabled: boolean }>("integration_status")
      .then((st) => (st.enabled ? invoke("integration_set", { on: true, labels: fileMenuLabels() }) : undefined))
      .catch(() => {});
    // The assistant's global shortcut, when the user chose one.
    if (assistantShortcut()) void invoke("set_assistant_shortcut", { accel: assistantShortcut() }).catch(() => {});
    // Start at login is on after the first launch, like the former tray app
    // (whose own entry the agent removes); Settings turns it off.
    if (!pref("autostart-init")) {
      setPref("autostart-init", "1");
      void autostartOn().catch(() => {});
    }
    return () => un.forEach((p) => void p.then((f) => f()));
  }, []);

  async function takeActions() {
    const list = await invoke<Action[]>("take_actions").catch(() => [] as Action[]);
    for (const a of list) await run(a);
  }

  async function run(a: Action) {
    const { b, state: st, setAccountId } = ref.current;
    try {
      if (a.kind === "deepLink") {
        b.pair(a.url);
        return;
      }
      if (a.kind === "pin") {
        // Files on demand (Linux menus): keep on this device / free up space.
        await agent.post("/v1/ondemand/pin", { path: a.path, pinned: a.pinned });
        return;
      }
      const r = await agent.post<{ account: string; remote: string; dir: boolean }>("/v1/resolve", { path: a.path });
      if (a.kind === "lockOnNas") {
        setAccountId(r.account);
        b.go("files", lockTarget(r.remote));
        return;
      }
      if (a.kind === "openOnNas") {
        setAccountId(r.account);
        const folder = r.dir ? r.remote : r.remote.slice(0, r.remote.lastIndexOf("/"));
        b.go("files", { path: folder, select: r.dir ? "" : r.remote });
        return;
      }
      const link = await nas(r.account).post<ShareLink>("/api/links", { path: r.remote, download: true, upload: false, expires: expiresISO(inDays(30)), maxDownloads: 0 });
      const server = st?.accounts.find((x) => x.id === r.account)?.config.server;
      const u = linkURL(server, link.id);
      await writeText(u);
      void notify(t("Link copied"), t("{0}: valid 30 days. Manage it in Share links.", r.remote.split("/").pop() ?? ""));
    } catch (err) {
      void notify("StrataOS", String((err as Error).message ?? err));
    }
  }
}
