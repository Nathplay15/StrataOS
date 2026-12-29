import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Bell, CheckCheck, ChevronDown, ChevronRight, Cctv, Container, DatabaseBackup, Download, FileText, HardDrive, Info, Monitor, Network, Plug, Server, Settings, ShieldCheck, Trash2, XCircle, type LucideIcon } from "lucide-react";
import { api } from "../lib/api";
import type { Me, Overview } from "../lib/types";
import { ago, cx } from "../lib/format";
import { srv, srvKey, tr } from "../lib/i18n";
import { useDismiss } from "../lib/a11y";
import { AlertKnownButton, KnownBadge } from "./AlertKnown";
import { DetailedText, itemFullText, summary, SummaryIcon, toneText } from "./StatusBanner";
import { groupNotes, kindsOf, type NoteGroup } from "../lib/notifGroups";
import { requestTab } from "../pages/system/cp/tabs";
import { useOpenPage } from "./AppLink";

// The bell: what is wrong now (the alerts of the overview) and the history
// of the NAS notifications (GET /api/notifications, administrators), grouped
// by kind (one row per kind with its count, the time and the newest line; a
// click unfolds it), with a direct action that opens the right page or
// window, a gear to the notification settings and "See all" to the full list
// (NotificationHistory, Control Panel › Notifications › All notifications).

type Note = { id: number; time: string; level: string; subject: string; message: string; kind?: string; action?: string; link?: string; subjectEn?: string; messageEn?: string; messageKey?: string; args?: string[] };

/** A notification in the reader's language: from its key and arguments, or
 *  its English text; one recorded before 0.19 from its stored text. */
export function noteTexts(n: Pick<Note, "subject" | "message" | "subjectEn" | "messageEn" | "messageKey" | "args">): { subject: string; message: string } {
  const lines = (t: string) => t.split("\n").map((l) => srv(l)).join("\n");
  return {
    subject: srv(n.subjectEn || n.subject),
    message: n.messageKey ? srvKey(n.messageKey, n.args ?? []) : lines(n.messageEn || n.message),
  };
}
type Notes = { items: Note[]; unread: number; read: number };

const KINDS: Record<string, string> = {
  update: tr("Updates"),
  storage: tr("Storage"),
  backup: tr("Backups"),
  security: tr("Security"),
  vm: tr("Virtual machines"),
  docker: tr("Containers"),
  surveillance: tr("Surveillance"),
  network: tr("Network"),
  power: tr("Power"),
  report: tr("Reports"),
  system: tr("System"),
};

const ACTIONS: Record<string, string> = {
  update: tr("Update"),
  disk: tr("Open disk"),
  backup: tr("Open backup task"),
  sync: tr("Open cloud sync"),
  review: tr("Review"),
  open: tr("Open"),
};

function LevelIcon({ level }: { level: string }) {
  if (level === "error") return <XCircle size={15} className="mt-0.5 shrink-0 text-danger" aria-label={tr("Error")} />;
  if (level === "warning") return <AlertTriangle size={15} className="mt-0.5 shrink-0 text-warn" aria-label={tr("Warning")} />;
  return <Info size={15} className="mt-0.5 shrink-0 text-accent" aria-label={tr("Information")} />;
}

const KIND_ICONS: Record<string, LucideIcon> = {
  update: Download, storage: HardDrive, backup: DatabaseBackup, security: ShieldCheck, vm: Monitor, docker: Container,
  surveillance: Cctv, network: Network, power: Plug, report: FileText, system: Server,
};

const knownKind = (k: string) => !!KINDS[k];

/** The round picture of a kind, with the number of notifications in it. */
function KindBadge({ kind, count, level }: { kind: string; count: number; level: string }) {
  const Icon = KIND_ICONS[kind] ?? Server;
  return (
    <span className={cx("relative flex h-9 w-9 shrink-0 items-center justify-center rounded-full", level === "error" ? "bg-danger/15 text-danger" : level === "warning" ? "bg-warn/15 text-warn" : "bg-accent-soft text-accent")}>
      <Icon size={17} />
      <span className="absolute -right-1 -top-1 min-w-[17px] rounded-full bg-panel px-1 text-center text-[10.5px] font-semibold leading-[17px] text-fg shadow ring-1 ring-line">{count > 99 ? "99+" : count}</span>
    </span>
  );
}

/** One notification: level, subject, time, text and its action. */
function NoteRow({ n, unread, go }: { n: Note; unread: boolean; go: (path: string) => void }) {
  return (
    <li className={cx("flex items-start gap-2 rounded-lg px-2 py-2 text-[13px]", unread && "bg-accent-soft/60")}>
      <LevelIcon level={n.level} />
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline gap-2">
          <span className="min-w-0 flex-1 truncate font-medium">{noteTexts(n).subject}</span>
          <time className="shrink-0 text-[11px] text-muted" dateTime={n.time} title={new Date(n.time).toLocaleString()}>{ago(n.time)}</time>
        </div>
        <div className="line-clamp-3 whitespace-pre-line text-[12.5px] text-muted"><DetailedText text={noteTexts(n).message} /></div>
        {n.action && n.link && (
          <button type="button" onClick={() => go(n.link!)} className="mt-1 rounded-md bg-panel-2 px-2 py-0.5 text-[12px] font-medium text-accent hover:bg-accent-soft">
            {ACTIONS[n.action] ?? ACTIONS.open}
          </button>
        )}
      </div>
      {unread && <span className="mt-1.5 h-2 w-2 shrink-0 rounded-full bg-accent" aria-label={tr("Unread")} />}
    </li>
  );
}

/** A kind folded to one line (picture with the count, name, time, newest text); a click unfolds it. */
function KindGroup({ g, seen, go, defaultOpen }: { g: NoteGroup<Note>; seen: number; go: (path: string) => void; defaultOpen?: boolean }) {
  const [open, setOpen] = useState(!!defaultOpen);
  const newest = g.items[0];
  return (
    <section aria-label={KINDS[g.kind]} data-notif-group={g.kind} className="rounded-xl">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex w-full items-center gap-3 rounded-xl px-2 py-2 text-left hover:bg-panel-2">
        <KindBadge kind={g.kind} count={g.items.length} level={g.level} />
        <span className="min-w-0 flex-1">
          <span className="flex items-baseline gap-2">
            <span className="min-w-0 flex-1 truncate text-[13px] font-semibold">{KINDS[g.kind]}</span>
            <time className="shrink-0 text-[11px] text-muted" dateTime={newest.time}>{ago(newest.time)}</time>
          </span>
          <span className="block truncate text-[12.5px] text-muted">{noteTexts(newest).subject}</span>
        </span>
        {g.unread > 0 && <span className="h-2 w-2 shrink-0 rounded-full bg-accent" aria-label={tr("{0} unread", g.unread)} />}
        {open ? <ChevronDown size={15} className="shrink-0 text-muted" /> : <ChevronRight size={15} className="shrink-0 text-muted" />}
      </button>
      {open && <ul className="mb-1 ml-5 border-l border-line pl-2">{g.items.map((n) => <NoteRow key={n.id} n={n} unread={n.id > seen} go={go} />)}</ul>}
    </section>
  );
}

/** Opens Control Panel › Notifications on one of its tabs. */
function openNotificationsTab(tab: "channels" | "history", openPage: (path: string) => void) {
  requestTab("notifications", tab);
  openPage("/system/notifications");
}

export function NotificationCenter({ me, ov, openPage, tray }: {
  me: Me;
  ov?: Overview;
  openPage: (path: string) => void;
  /** Styled for the desktop taskbar. */
  tray?: boolean;
}) {
  const admin = me.role === "admin";
  const alerts = ov?.alerts ?? [];
  // The same answer as the Overview and the widget (StatusBanner).
  const sum = summary(ov?.status, (ov?.volumes ?? []).filter((v) => !v.usb).length === 0);
  const items = ov?.status?.items ?? [];
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  useDismiss(ref, open, () => { setOpen(false); button.current?.focus(); });
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["notifications"], queryFn: () => api.get<Notes>("/api/notifications"), enabled: admin, refetchInterval: 30000 });
  const notes = useMemo(() => q.data?.items ?? [], [q.data]);
  const unread = q.data?.unread ?? 0;
  // What was unread when the panel opened stays marked while it is open.
  const [seen, setSeen] = useState(0);
  useEffect(() => {
    if (!open || !q.data) return;
    setSeen(q.data.read);
    if (q.data.unread > 0) api.post("/api/notifications/read", { upTo: notes[0]?.id ?? 0 }).then(() => qc.invalidateQueries({ queryKey: ["notifications"] }), () => {});
  }, [open]);
  const clear = () => api.post("/api/notifications/clear").then(() => qc.invalidateQueries({ queryKey: ["notifications"] }), () => {});
  const markRead = () => api.post("/api/notifications/read", {}).then(() => { setSeen(notes[0]?.id ?? 0); qc.invalidateQueries({ queryKey: ["notifications"] }); }, () => {});
  const go = (path: string) => {
    setOpen(false);
    openPage(path);
  };

  const label = unread > 0 ? tr("Notifications ({0} unread)", unread) : tr("Notifications");
  return (
    <div className="relative" ref={ref}>
      <button
        ref={button}
        title={label}
        aria-label={label}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={cx("relative flex h-9 w-9 items-center justify-center rounded-lg transition", tray ? "text-dk-fg/80 hover:bg-dk-hover hover:text-dk-fg" : "text-muted hover:bg-panel-2 hover:text-fg")}
      >
        <Bell size={17} />
        {unread > 0 ? (
          <span className="absolute -right-0.5 -top-0.5 min-w-[17px] rounded-full bg-danger px-1 text-center text-[10.5px] font-semibold leading-[17px] text-white">{unread > 99 ? "99+" : unread}</span>
        ) : sum && (sum.tone === "warn" || sum.tone === "danger") && <span className={cx("absolute right-1 top-1 h-2 w-2 rounded-full", sum.tone === "danger" ? "bg-danger" : "bg-warn")} />}
      </button>
      {open && (
        <div role="dialog" aria-label={tr("Notifications")} className="card absolute right-0 top-11 z-[9999] flex max-h-[min(640px,calc(100vh-80px))] w-[400px] max-w-[calc(100vw-1rem)] flex-col p-2 text-fg">
          <div className="flex items-center gap-1 px-2 py-1.5">
            <span className="flex-1 text-[13.5px] font-semibold">{tr("Notifications")}</span>
            {admin && notes.length > 0 && (
              <>
                <button type="button" onClick={markRead} title={tr("Mark all read")} aria-label={tr("Mark all read")} className="rounded-md p-1.5 text-muted hover:bg-panel-2 hover:text-fg"><CheckCheck size={15} /></button>
                <button type="button" onClick={clear} title={tr("Clear all")} aria-label={tr("Clear all")} className="rounded-md p-1.5 text-muted hover:bg-panel-2 hover:text-fg"><Trash2 size={15} /></button>
              </>
            )}
            {admin && <button type="button" onClick={() => { setOpen(false); openNotificationsTab("channels", openPage); }} title={tr("Notification settings")} aria-label={tr("Notification settings")} data-notif-settings className="rounded-md p-1.5 text-muted hover:bg-panel-2 hover:text-fg"><Settings size={15} /></button>}
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto">
            {sum && (
              <div className={cx("flex items-center gap-2 px-2 py-3 text-[13px] font-medium", toneText[sum.tone])}><SummaryIcon tone={sum.tone} size={16} /> {" "}{sum.title}</div>
            )}
            {items.length > 0 && (
              <section aria-label={tr("Current problems")} className="mb-1">
                {items.map((it, i) => {
                  const a = alerts.find((x) => x.message === it.key);
                  return (
                    <div key={`${it.key}-${i}`} className={cx("flex items-start gap-2 rounded-lg px-2 py-2 text-[13px]", it.known && "opacity-75")}>
                      <LevelIcon level={it.level} />
                      <div className="min-w-0 flex-1">
                        <DetailedText text={itemFullText(it)} />
                        <div className="mt-1 flex flex-wrap items-center gap-2">
                          {a && <KnownBadge alert={a} />}
                          {a && admin && a.id && <AlertKnownButton alert={a} className="text-muted" />}
                          {it.action && <button type="button" onClick={() => go(it.action!)} className="rounded-md bg-panel-2 px-2 py-0.5 text-[12px] font-medium text-accent hover:bg-accent-soft">{tr("See")}</button>}
                        </div>
                      </div>
                    </div>
                  );
                })}
              </section>
            )}
            {admin && groupNotes(notes, knownKind, seen).map((g, i, all) => <KindGroup key={g.kind} g={g} seen={seen} go={go} defaultOpen={all.length === 1 && i === 0} />)}
            {admin && q.data && notes.length === 0 && <div className="px-2 py-4 text-center text-[12.5px] text-muted">{tr("No notifications")}</div>}
          </div>
          {admin && (
            <div className="flex justify-center border-t border-line pt-2">
              <button type="button" data-notif-all onClick={() => { setOpen(false); openNotificationsTab("history", openPage); }} className="rounded-full bg-panel-2 px-4 py-1.5 text-[12.5px] font-medium text-accent hover:bg-accent-soft">{tr("See all")}</button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}

/** All the NAS notifications in one page (Control Panel › Notifications ›
 *  All notifications, reached by "See all" of the bell), filtered by kind. */
export function NotificationHistory() {
  const qc = useQueryClient();
  const openPage = useOpenPage();
  const q = useQuery({ queryKey: ["notifications"], queryFn: () => api.get<Notes>("/api/notifications"), refetchInterval: 30000 });
  const notes = useMemo(() => q.data?.items ?? [], [q.data]);
  const [kind, setKind] = useState<string | null>(null);
  const groupsNow = groupNotes(notes, knownKind, q.data?.read ?? 0);
  const shownNotes = kind ? groupsNow.find((g) => g.kind === kind)?.items ?? [] : notes;
  const read = q.data?.read ?? 0;
  const refresh = () => qc.invalidateQueries({ queryKey: ["notifications"] });
  const chip = (id: string | null, label: string, count: number) => (
    <button key={id ?? "all"} type="button" aria-pressed={kind === id} onClick={() => setKind(id)}
      className={cx("flex shrink-0 items-center gap-1.5 rounded-full border px-3 py-1 text-[12.5px] transition", kind === id ? "border-accent bg-accent-soft text-accent" : "border-line text-muted hover:text-fg")}>
      {label} <span className="tabular-nums opacity-70">{count}</span>
    </button>
  );
  return (
    <div className="card p-4" data-notif-history>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <div className="flex min-w-0 flex-1 gap-1.5 overflow-x-auto pb-1">
          {chip(null, tr("All"), notes.length)}
          {kindsOf(groupsNow).map((k) => chip(k, KINDS[k], groupsNow.find((g) => g.kind === k)!.items.length))}
        </div>
        {notes.length > 0 && (
          <>
            <button type="button" onClick={() => api.post("/api/notifications/read", {}).then(refresh, () => {})} className="flex items-center gap-1 rounded-md px-2 py-1 text-[12.5px] text-muted hover:bg-panel-2 hover:text-fg"><CheckCheck size={14} /> {" "}{tr("Mark all read")}</button>
            <button type="button" onClick={() => api.post("/api/notifications/clear").then(refresh, () => {})} className="flex items-center gap-1 rounded-md px-2 py-1 text-[12.5px] text-muted hover:bg-panel-2 hover:text-fg"><Trash2 size={14} /> {" "}{tr("Clear all")}</button>
          </>
        )}
      </div>
      {q.isLoading && <div className="py-6 text-center text-[13px] text-muted">{tr("Loading…")}</div>}
      {q.data && notes.length === 0 && <div className="py-6 text-center text-[13px] text-muted">{tr("No notifications")}</div>}
      <ul className="divide-y divide-line">
        {shownNotes.map((n) => <NoteRow key={n.id} n={n} unread={n.id > read} go={openPage} />)}
      </ul>
      {notes.length > 0 && <p className="mt-3 text-[12px] text-muted">{tr("The NAS keeps the last 200 notifications.")}</p>}
    </div>
  );
}
