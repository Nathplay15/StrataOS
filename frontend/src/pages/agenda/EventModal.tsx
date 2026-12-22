import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bell, Link as LinkIcon, Plus, Trash2, X } from "lucide-react";
import { Link } from "react-router-dom";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { locale, tr } from "../../lib/i18n";
import { addDays, dayKey, fromLocalInput, parseDay, toLocalInput, WEEKDAYS, type AgendaCalendar, type AgendaEvent, type Repeat } from "../../lib/agenda";
import type { Me } from "../../lib/types";
import { Button, Checkbox, ErrorBox, Field, Input, Modal, Notice, Select, Spinner, useUI } from "../../components/ui";

/** What the dialog opens: an event (id), or a new one on a day. */
export interface EventTarget {
  calendar: string;
  id?: string;
  /** The time of a repeated event that was clicked (RFC 3339 or day). */
  occurrence?: string;
  day?: string;
  hour?: number;
}

const REMINDERS = (): [number, string][] => [
  [0, tr("At the start")],
  [5, tr("5 minutes before")],
  [15, tr("15 minutes before")],
  [30, tr("30 minutes before")],
  [60, tr("1 hour before")],
  [120, tr("2 hours before")],
  [1440, tr("1 day before")],
  [2880, tr("2 days before")],
  [10080, tr("1 week before")],
];

type Ends = "never" | "count" | "until";

interface Form {
  title: string;
  calendar: string;
  allDay: boolean;
  start: string; // datetime-local or day
  end: string;
  location: string;
  notes: string;
  freq: "" | Repeat["freq"] | "CUSTOM";
  interval: number;
  byDay: string[];
  ends: Ends;
  count: number;
  until: string;
  reminders: number[];
  custom?: Repeat;
}

function blank(t: EventTarget): Form {
  const day = t.day ? parseDay(t.day) : new Date();
  const h = t.hour ?? 9;
  const s = new Date(day.getFullYear(), day.getMonth(), day.getDate(), h, 0);
  return {
    title: "", calendar: t.calendar, allDay: false, start: toLocalInput(s), end: toLocalInput(new Date(s.getTime() + 3600000)),
    location: "", notes: "", freq: "", interval: 1, byDay: [], ends: "never", count: 10, until: dayKey(addDays(day, 90)), reminders: [15],
  };
}

function toForm(ev: AgendaEvent, calendar: string): Form {
  const r = ev.repeat;
  return {
    title: ev.title, calendar, allDay: !!ev.allDay,
    start: ev.allDay ? ev.start : toLocalInput(new Date(ev.start)),
    end: ev.allDay ? ev.end : toLocalInput(new Date(ev.end)),
    location: ev.location ?? "", notes: ev.notes ?? "",
    freq: r ? (r.custom ? "CUSTOM" : r.freq) : "",
    interval: r?.interval || 1, byDay: r?.byDay ?? [],
    ends: r?.count ? "count" : r?.until ? "until" : "never", count: r?.count || 10, until: r?.until ?? dayKey(addDays(new Date(), 90)),
    reminders: ev.reminders ?? [], custom: r?.custom ? r : undefined,
  };
}

function toEvent(f: Form): AgendaEvent {
  let repeat: Repeat | null = null;
  if (f.freq === "CUSTOM" && f.custom) repeat = f.custom;
  else if (f.freq && f.freq !== "CUSTOM") {
    repeat = { freq: f.freq, interval: f.interval > 1 ? f.interval : undefined, byDay: f.freq === "WEEKLY" && f.byDay.length ? f.byDay : undefined };
    if (f.ends === "count") repeat.count = f.count;
    if (f.ends === "until") repeat.until = f.until;
  }
  return {
    title: f.title, location: f.location, notes: f.notes, allDay: f.allDay,
    start: f.allDay ? f.start : fromLocalInput(f.start),
    end: f.allDay ? f.end || f.start : fromLocalInput(f.end),
    repeat, reminders: f.reminders,
  };
}

export function EventModal({ target, calendars, onClose }: { me: Me; target: EventTarget; calendars: AgendaCalendar[]; onClose: () => void }) {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const existing = useQuery({
    queryKey: ["agenda-event", target.calendar, target.id],
    queryFn: () => api.get<{ calendar: string; id: string; etag: string; event: AgendaEvent }>(`/api/agenda/calendars/${target.calendar}/events/${encodeURIComponent(target.id!)}`),
    enabled: !!target.id,
    gcTime: 0,
  });
  const push = useQuery({ queryKey: ["me-push"], queryFn: () => api.get<{ enabled: boolean }>("/api/me/push"), staleTime: 60000 });
  const [f, setF] = useState<Form | null>(target.id ? null : blank(target));
  const [askDelete, setAskDelete] = useState(false);
  useEffect(() => {
    if (existing.data && !f) setF(toForm(existing.data.event, existing.data.calendar));
  }, [existing.data, f]);
  const set = (p: Partial<Form>) => setF((x) => (x ? { ...x, ...p } : x));
  const done = () => {
    qc.invalidateQueries({ queryKey: ["agenda-events"] });
    onClose();
  };

  const save = useAction(async () => {
    const ev = toEvent(f!);
    if (target.id) {
      return api.put(`/api/agenda/calendars/${target.calendar}/events/${encodeURIComponent(target.id)}`, { event: ev, etag: existing.data?.etag, calendar: f!.calendar });
    }
    return api.post(`/api/agenda/calendars/${f!.calendar}/events`, { event: ev });
  }, { success: tr("Saved"), onDone: done });

  const del = useAction(async (only: boolean) => {
    const base = `/api/agenda/calendars/${target.calendar}/events/${encodeURIComponent(target.id!)}`;
    return api.del(base + q({ etag: existing.data?.etag, occurrence: only ? target.occurrence : undefined }));
  }, { success: tr("Deleted"), onDone: done });

  const recurring = !!existing.data?.event.repeat;
  const remove = async () => {
    if (recurring && target.occurrence) {
      setAskDelete(true);
      return;
    }
    if (await confirm({ title: tr("Delete this event?"), text: tr("It is also removed from the phones that sync this calendar."), confirm: tr("Delete"), danger: true })) del.mutate(false);
  };

  const wd = new Intl.DateTimeFormat(locale, { weekday: "short" });
  const titleText = target.id ? tr("Event") : tr("New event");

  return (
    <Modal open wide onClose={onClose} title={titleText} footer={f && <>
      {target.id && <Button variant="danger" icon={<Trash2 size={14} />} className="mr-auto" loading={del.isPending} onClick={remove}>{tr("Delete")}</Button>}
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!f.title.trim()} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? (existing.error ? <ErrorBox error={existing.error} /> : <Spinner />) : (
        <div className="space-y-4">
          <Field label={tr("Title")}>
            <Input autoFocus value={f.title} maxLength={200} onChange={(e) => set({ title: e.target.value })} placeholder={tr("Dentist, football practice…")} />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={tr("Calendar")}>
              <Select value={f.calendar} onChange={(e) => set({ calendar: e.target.value })}>
                {calendars.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </Select>
            </Field>
            <div className="flex items-end pb-2">
              <Checkbox checked={f.allDay} onChange={(v) => {
                if (v) set({ allDay: true, start: f.start.slice(0, 10), end: f.end.slice(0, 10) || f.start.slice(0, 10) });
                else set({ allDay: false, start: `${f.start.slice(0, 10)}T09:00`, end: `${(f.end || f.start).slice(0, 10)}T10:00` });
              }} label={tr("All day")} />
            </div>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={tr("Starts")}>
              <Input type={f.allDay ? "date" : "datetime-local"} value={f.start} onChange={(e) => {
                const v = e.target.value;
                // Moving the start keeps the length.
                if (!f.allDay && f.start && f.end) {
                  const len = new Date(f.end).getTime() - new Date(f.start).getTime();
                  const ns = new Date(v);
                  if (!isNaN(ns.getTime()) && len >= 0) return set({ start: v, end: toLocalInput(new Date(ns.getTime() + len)) });
                }
                set({ start: v, end: f.allDay && f.end < v ? v : f.end });
              }} />
            </Field>
            <Field label={tr("Ends")}>
              <Input type={f.allDay ? "date" : "datetime-local"} value={f.end} min={f.start} onChange={(e) => set({ end: e.target.value })} />
            </Field>
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={tr("Repeat")}>
              <Select value={f.freq} onChange={(e) => set({ freq: e.target.value as Form["freq"] })}>
                <option value="">{tr("Does not repeat")}</option>
                <option value="DAILY">{tr("Every day")}</option>
                <option value="WEEKLY">{tr("Every week")}</option>
                <option value="MONTHLY">{tr("Every month")}</option>
                <option value="YEARLY">{tr("Every year")}</option>
                {f.custom && <option value="CUSTOM">{tr("As set on another device")}</option>}
              </Select>
            </Field>
            {f.freq && f.freq !== "CUSTOM" && (
              <Field label={tr("Every")}>
                <div className="flex items-center gap-2">
                  <Input type="number" min={1} max={99} className="w-20" value={f.interval} onChange={(e) => set({ interval: Math.max(1, Number(e.target.value) || 1) })} />
                  <span className="text-[13px] text-muted">{{ DAILY: tr("day(s)"), WEEKLY: tr("week(s)"), MONTHLY: tr("month(s)"), YEARLY: tr("year(s)") }[f.freq]}</span>
                </div>
              </Field>
            )}
          </div>
          {f.freq === "WEEKLY" && (
            <div className="flex flex-wrap gap-1.5" role="group" aria-label={tr("On these days")}>
              {[1, 2, 3, 4, 5, 6, 0].map((i) => {
                const code = WEEKDAYS[i];
                const on = f.byDay.includes(code);
                return (
                  <button key={code} type="button" aria-pressed={on} onClick={() => set({ byDay: on ? f.byDay.filter((x) => x !== code) : [...f.byDay, code] })}
                    className={`rounded-full border px-3 py-1 text-[12.5px] capitalize ${on ? "border-accent bg-accent text-white" : "border-line text-muted hover:text-fg"}`}>
                    {wd.format(new Date(2024, 0, 7 + i))}
                  </button>
                );
              })}
            </div>
          )}
          {f.freq && f.freq !== "CUSTOM" && (
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={tr("Ends")}>
                <Select value={f.ends} onChange={(e) => set({ ends: e.target.value as Ends })}>
                  <option value="never">{tr("Never")}</option>
                  <option value="count">{tr("After a number of times")}</option>
                  <option value="until">{tr("On a date")}</option>
                </Select>
              </Field>
              {f.ends === "count" && <Field label={tr("Times")}><Input type="number" min={1} max={999} value={f.count} onChange={(e) => set({ count: Math.max(1, Number(e.target.value) || 1) })} /></Field>}
              {f.ends === "until" && <Field label={tr("Last day")}><Input type="date" value={f.until} onChange={(e) => set({ until: e.target.value })} /></Field>}
            </div>
          )}

          <Field label={tr("Reminders")}>
            <div className="space-y-2">
              {f.reminders.map((m, i) => (
                <div key={i} className="flex items-center gap-2">
                  <Bell size={14} className="text-muted" />
                  <Select value={m} onChange={(e) => set({ reminders: f.reminders.map((x, j) => (j === i ? Number(e.target.value) : x)) })} className="flex-1">
                    {REMINDERS().map(([v, l]) => <option key={v} value={v}>{l}</option>)}
                    {!REMINDERS().some(([v]) => v === m) && <option value={m}>{tr("{0} minutes before", m)}</option>}
                  </Select>
                  <Button size="sm" variant="ghost" icon={<X size={14} />} aria-label={tr("Remove")} onClick={() => set({ reminders: f.reminders.filter((_, j) => j !== i) })} />
                </div>
              ))}
              {f.reminders.length < 3 && <Button size="sm" variant="ghost" icon={<Plus size={14} />} onClick={() => set({ reminders: [...f.reminders, f.reminders.includes(15) ? 60 : 15] })}>{tr("Add a reminder")}</Button>}
              {f.reminders.length > 0 && push.data && !push.data.enabled && (
                <Notice>
                  {tr("Reminders reach the phones that sync this calendar and the browsers where notifications are on.")}{" "}
                  <Link to="/me" className="inline-flex items-center gap-1 text-accent underline"><LinkIcon size={12} />{tr("Turn on notifications in this browser")}</Link>
                </Notice>
              )}
            </div>
          </Field>

          <Field label={tr("Place (optional)")}>
            <Input value={f.location} maxLength={200} onChange={(e) => set({ location: e.target.value })} />
          </Field>
          <Field label={tr("Notes (optional)")}>
            <textarea className="input h-24 w-full" maxLength={8000} value={f.notes} onChange={(e) => set({ notes: e.target.value })} />
          </Field>
          <ErrorBox error={save.error ?? del.error} />
        </div>
      )}
      <Modal open={askDelete} onClose={() => setAskDelete(false)} title={tr("Delete a repeated event")} footer={<>
        <Button onClick={() => setAskDelete(false)}>{tr("Cancel")}</Button>
        <Button variant="danger" onClick={() => { setAskDelete(false); del.mutate(false); }}>{tr("All the times")}</Button>
        <Button variant="primary" onClick={() => { setAskDelete(false); del.mutate(true); }}>{tr("Only this time")}</Button>
      </>}>
        <p className="text-[13.5px]">{tr("Delete only this time, or every time of this event?")}</p>
      </Modal>
    </Modal>
  );
}
