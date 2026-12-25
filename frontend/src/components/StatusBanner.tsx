import { useState } from "react";
import { AlertTriangle, CheckCircle2, Info, Rocket, XCircle } from "lucide-react";
import type { HomeStatus, Overview, StatusItem } from "../lib/types";
import { cx } from "../lib/format";
import { srv, srvKey, tr, trn } from "../lib/i18n";
import { splitSerials } from "../lib/serials";

// "Is everything OK?" (api/status.go): one answer, the same words on the
// Overview, in the desktop widget and in the bell — green "Everything is
// fine", orange "2 things to look at" with the first cause in a sentence,
// red when data is at risk now (a disk missing, a volume unavailable,
// almost no space left).

/** A status item in the reader's language, with its serial numbers. */
export const itemFullText = (it: StatusItem) => (it.args?.length ? srvKey(it.key, it.args) : srv(it.key));

/** A status item in the reader's language, without disk serial numbers. */
export const itemText = (it: StatusItem) => splitSerials(itemFullText(it)).text;

/** A sentence whose disk serial numbers wait under "Details". */
export function DetailedText({ text }: { text: string }) {
  const [open, setOpen] = useState(false);
  const { text: t, detail } = splitSerials(text);
  if (!detail) return <>{text}</>;
  return (
    <>
      {t}{" "}
      <button type="button" className="text-[11.5px] text-muted underline underline-offset-2 hover:text-accent" aria-expanded={open} onClick={(e) => { e.stopPropagation(); setOpen(!open); }}>{tr("Details")}</button>
      {open && <span className="mono mt-0.5 block text-[11.5px] text-muted">{detail}</span>}
    </>
  );
}

export type Summary = { tone: "ok" | "warn" | "danger" | "setup"; title: string; cause: string };

/** The one-line answer; noStorage: the NAS has no data volume yet. */
export function summary(st: HomeStatus | undefined, noStorage = false): Summary | null {
  if (!st) return null;
  const counted = st.items.filter((i) => !i.known);
  if (counted.length === 0 && st.level === "ok") {
    return noStorage ? { tone: "setup", title: tr("To set up"), cause: tr("No storage yet") } : { tone: "ok", title: tr("Everything is fine"), cause: st.notes?.[0] ? itemText(st.notes[0]) : "" };
  }
  const n = Math.max(counted.length, 1);
  return {
    tone: st.level === "error" ? "danger" : "warn",
    title: trn(n, "{0} thing to look at", "{0} things to look at"),
    cause: counted[0] ? itemText(counted[0]) : st.level === "error" ? tr("Almost no space left, or a volume is unavailable") : "",
  };
}

export const toneText = { ok: "text-ok", warn: "text-warn", danger: "text-danger", setup: "text-accent" } as const;

export function SummaryIcon({ tone, size = 18 }: { tone: Summary["tone"]; size?: number }) {
  if (tone === "ok") return <CheckCircle2 size={size} className="shrink-0" />;
  if (tone === "setup") return <Rocket size={size} className="shrink-0" />;
  if (tone === "danger") return <XCircle size={size} className="shrink-0" />;
  return <AlertTriangle size={size} className="shrink-0" />;
}

/** The banner on top of the Overview: the answer, then each thing with its "See" button. */
export function StatusBanner({ ov, onOpen, extra }: { ov: Overview; onOpen: (path: string) => void; extra?: (it: StatusItem) => React.ReactNode }) {
  const st = ov.status;
  const s = summary(st, ov.volumes.filter((v) => !v.usb).length === 0);
  if (!st || !s) return null;
  const box = s.tone === "ok" ? "border-ok/30 bg-ok/10" : s.tone === "danger" ? "border-danger/30 bg-danger/10" : s.tone === "setup" ? "border-accent/30 bg-accent-soft" : "border-warn/30 bg-warn/10";
  return (
    <section aria-label={tr("Status of the NAS")} data-status={st.level} className={cx("mb-5 rounded-xl border px-4 py-3", box)}>
      <div className={cx("flex items-center gap-2.5 text-[14.5px] font-semibold", toneText[s.tone])}>
        <SummaryIcon tone={s.tone} />
        <span>{s.title}</span>
      </div>
      {st.items.length > 0 && (
        <ul className="mt-2 space-y-1.5">
          {st.items.map((it, i) => (
            <li key={`${it.key}-${i}`} className={cx("flex flex-wrap items-center gap-2 text-[13px]", it.known && "opacity-75")}>
              {it.level === "error" ? <XCircle size={15} className="shrink-0 text-danger" /> : <AlertTriangle size={15} className="shrink-0 text-warn" />}
              <span className="min-w-0 flex-1"><DetailedText text={itemFullText(it)} /></span>
              {extra?.(it)}
              {it.action && <button type="button" onClick={() => onOpen(it.action!)} className="shrink-0 rounded-lg border border-current/40 px-2.5 py-0.5 text-[12.5px] font-medium text-accent hover:bg-panel-2">{tr("See")}</button>}
            </li>
          ))}
        </ul>
      )}
      {(st.notes ?? []).length > 0 && (
        <ul className="mt-2 space-y-1.5" data-status-notes>
          {st.notes!.map((it, i) => (
            <li key={`${it.key}-${i}`} className="flex flex-wrap items-center gap-2 text-[13px] text-fg">
              <Info size={15} className="shrink-0 text-accent" />
              <span className="min-w-0 flex-1">{itemFullText(it)}</span>
              {it.action && <button type="button" onClick={() => onOpen(it.action!)} className="shrink-0 rounded-lg border border-current/40 px-2.5 py-0.5 text-[12.5px] font-medium text-accent hover:bg-panel-2">{tr("See")}</button>}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
