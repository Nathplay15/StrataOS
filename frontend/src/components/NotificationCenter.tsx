import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Bell, CheckCheck, Info, Trash2, XCircle } from "lucide-react";
import { api } from "../lib/api";
import type { Me, Overview } from "../lib/types";
import { ago, cx } from "../lib/format";
import { srv, srvKey, tr } from "../lib/i18n";
import { useDismiss } from "../lib/a11y";
import { AlertKnownButton, KnownBadge } from "./AlertKnown";
import { DetailedText, itemFullText, summary, SummaryIcon, toneText } from "./StatusBanner";

// The bell: what is wrong now (the alerts of the overview) and the history
// of the NAS notifications (GET /api/notifications, administrators), grouped
// by kind, with a direct action that opens the right page or window.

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

/** Groups the notifications by kind, the group with the newest one first. */
function groups(items: Note[]): [string, Note[]][] {
  const m = new Map<string, Note[]>();
  for (const n of items) {
    const k = n.kind && KINDS[n.kind] ? n.kind : "system";
    m.set(k, [...(m.get(k) ?? []), n]);
  }
  return [...m.entries()];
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
            <span className="flex-1 text-[12px] font-medium text-muted">{tr("Notifications")}</span>
            {admin && notes.length > 0 && (
              <>
                <button type="button" onClick={markRead} className="flex items-center gap-1 rounded-md px-2 py-1 text-[12px] text-muted hover:bg-panel-2 hover:text-fg"><CheckCheck size={13} /> {" "}{tr("Mark all read")}</button>
                <button type="button" onClick={clear} className="flex items-center gap-1 rounded-md px-2 py-1 text-[12px] text-muted hover:bg-panel-2 hover:text-fg"><Trash2 size={13} /> {" "}{tr("Clear all")}</button>
              </>
            )}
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
            {admin && groups(notes).map(([kind, list]) => (
              <section key={kind} aria-label={KINDS[kind]}>
                <h3 className="px-2 pb-1 pt-3 text-[11px] font-semibold uppercase tracking-wider text-muted">{KINDS[kind]}</h3>
                <ul>
                  {list.map((n) => (
                    <li key={n.id} className={cx("flex items-start gap-2 rounded-lg px-2 py-2 text-[13px]", n.id > seen && "bg-accent-soft/60")}>
                      <LevelIcon level={n.level} />
                      <div className="min-w-0 flex-1">
                        <div className="flex items-baseline gap-2">
                          <span className="min-w-0 flex-1 truncate font-medium">{noteTexts(n).subject}</span>
                          <time className="shrink-0 text-[11px] text-muted" dateTime={n.time}>{ago(n.time)}</time>
                        </div>
                        <div className="line-clamp-3 whitespace-pre-line text-[12.5px] text-muted"><DetailedText text={noteTexts(n).message} /></div>
                        {n.action && n.link && (
                          <button type="button" onClick={() => go(n.link!)} className="mt-1 rounded-md bg-panel-2 px-2 py-0.5 text-[12px] font-medium text-accent hover:bg-accent-soft">
                            {ACTIONS[n.action] ?? ACTIONS.open}
                          </button>
                        )}
                      </div>
                      {n.id > seen && <span className="mt-1.5 h-2 w-2 shrink-0 rounded-full bg-accent" aria-label={tr("Unread")} />}
                    </li>
                  ))}
                </ul>
              </section>
            ))}
            {admin && q.data && notes.length === 0 && <div className="px-2 py-4 text-center text-[12.5px] text-muted">{tr("No notifications")}</div>}
          </div>
        </div>
      )}
    </div>
  );
}
