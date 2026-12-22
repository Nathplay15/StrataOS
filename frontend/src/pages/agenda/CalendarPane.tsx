import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { BellOff, Cake, ChevronLeft, ChevronRight, Download, MapPin, Pencil, Plus, Repeat as RepeatIcon, Upload } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { locale, tr, trn } from "../../lib/i18n";
import { addDays, addMonths, byDay, dayKey, layoutDay, monthGrid, occRange, startOfDay, startOfWeek, type AgendaCalendar, type Occurrence } from "../../lib/agenda";
import type { Me } from "../../lib/types";
import { Button, Card, ErrorBox, IconButton, Spinner, useUI } from "../../components/ui";
import { EventModal, type EventTarget } from "./EventModal";
import { CalendarModal } from "./CalendarModal";
import { readFileText } from "./files";

type View = "month" | "week" | "day" | "list";

const HOUR = 44; // pixels per hour in the week and day views
const BIRTHDAY_COLOR = "#ec4899";

const fmt = (o: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat(locale, o);
const timeFmt = fmt({ hour: "2-digit", minute: "2-digit" });

function loadHidden(): string[] {
  try {
    return JSON.parse(localStorage.getItem("strata-agenda-hidden") ?? "[]");
  } catch {
    return [];
  }
}

/** The calendar views: month, week, day and a list of what comes, with the
 * calendars to show on the side. */
export function CalendarPane({ me, calendars, onSync }: { me: Me; calendars: AgendaCalendar[]; onSync: () => void }) {
  const narrow = typeof window !== "undefined" && window.matchMedia?.("(max-width: 640px)").matches;
  const [view, setView] = useState<View>(() => (localStorage.getItem("strata-agenda-view") as View) || (narrow ? "list" : "month"));
  const [cursor, setCursor] = useState(() => startOfDay(new Date()));
  const [hidden, setHidden] = useState<string[]>(loadHidden);
  const [edit, setEdit] = useState<EventTarget | null>(null);
  const [calEdit, setCalEdit] = useState<AgendaCalendar | "new" | null>(null);
  const { toast } = useUI();

  useEffect(() => localStorage.setItem("strata-agenda-view", view), [view]);
  useEffect(() => localStorage.setItem("strata-agenda-hidden", JSON.stringify(hidden)), [hidden]);

  const [from, to] = useMemo((): [Date, Date] => {
    switch (view) {
      case "month": {
        const g = monthGrid(cursor);
        return [g[0][0], addDays(g[5][6], 1)];
      }
      case "week": {
        const s = startOfWeek(cursor);
        return [s, addDays(s, 7)];
      }
      case "day":
        return [cursor, addDays(cursor, 1)];
      default:
        return [cursor, addDays(cursor, 60)];
    }
  }, [view, cursor]);

  const events = useQuery({
    queryKey: ["agenda-events", dayKey(from), dayKey(to)],
    queryFn: () => api.get<Occurrence[]>(`/api/agenda/events${q({ start: dayKey(from), end: dayKey(to) })}`),
  });
  const colorOf = useMemo(() => {
    const m = new Map(calendars.map((c) => [c.id, c.color]));
    return (o: Occurrence) => (o.birthday ? BIRTHDAY_COLOR : m.get(o.calendar) ?? "#64748b");
  }, [calendars]);
  const shown = useMemo(() => (events.data ?? []).filter((o) => !hidden.includes(o.birthday ? "birthdays" : o.calendar)), [events.data, hidden]);
  const days = useMemo(() => byDay(shown), [shown]);

  const step = (n: number) => {
    if (view === "month") setCursor(addMonths(cursor, n));
    else if (view === "week") setCursor(addDays(cursor, 7 * n));
    else if (view === "day") setCursor(addDays(cursor, n));
    else setCursor(addDays(cursor, 30 * n));
  };
  const title =
    view === "month" ? fmt({ month: "long", year: "numeric" }).format(cursor)
    : view === "week" ? `${fmt({ day: "numeric", month: "short" }).format(from)} – ${fmt({ day: "numeric", month: "short", year: "numeric" }).format(addDays(to, -1))}`
    : view === "day" ? fmt({ weekday: "long", day: "numeric", month: "long", year: "numeric" }).format(cursor)
    : tr("Coming up");

  const open = (o: Occurrence) => {
    if (o.birthday) {
      toast(o.age ? tr("{0}: birthday ({1} years old)", o.title, o.age) : tr("{0}: birthday", o.title), "info");
      return;
    }
    setEdit({ calendar: o.calendar, id: o.id, occurrence: o.recurring ? o.start : undefined });
  };
  const create = (day: Date, hour?: number) => {
    const writable = calendars.filter((c) => !hidden.includes(c.id));
    const cal = writable[0]?.id ?? "personal";
    setEdit({ calendar: cal, day: dayKey(day), hour });
  };

  return (
    <div className="grid gap-5 lg:grid-cols-[230px_1fr]">
      <aside className="space-y-4 lg:order-none order-2">
        <Button variant="primary" className="w-full" icon={<Plus size={15} />} onClick={() => create(cursor, 9)}>{tr("New event")}</Button>
        <Card title={tr("Calendars")} pad={false} actions={<IconButton title={tr("New calendar")} onClick={() => setCalEdit("new")}><Plus size={15} /></IconButton>}>
          <ul className="py-1">
            {calendars.map((c) => (
              <CalendarRow key={c.id} cal={c} shown={!hidden.includes(c.id)} toggle={() => setHidden((h) => (h.includes(c.id) ? h.filter((x) => x !== c.id) : [...h, c.id]))} onEdit={() => setCalEdit(c)} />
            ))}
            <li className="flex items-center gap-2 px-4 py-1.5 text-[13px]">
              <input type="checkbox" className="h-4 w-4" style={{ accentColor: BIRTHDAY_COLOR }} checked={!hidden.includes("birthdays")} onChange={() => setHidden((h) => (h.includes("birthdays") ? h.filter((x) => x !== "birthdays") : [...h, "birthdays"]))} aria-label={tr("Birthdays")} />
              <Cake size={14} style={{ color: BIRTHDAY_COLOR }} />
              <span className="flex-1">{tr("Birthdays")}</span>
            </li>
          </ul>
        </Card>
        <button type="button" onClick={onSync} className="card flex w-full items-start gap-2 p-3 text-left text-[12.5px] text-muted hover:text-fg">
          <span>{tr("See these calendars on your phone: Sync with my phone.")}</span>
        </button>
      </aside>

      <div className="min-w-0">
        <div className="mb-3 flex flex-wrap items-center gap-2">
          <Button size="sm" onClick={() => setCursor(startOfDay(new Date()))}>{tr("Today")}</Button>
          <IconButton title={tr("Previous")} onClick={() => step(-1)}><ChevronLeft size={17} /></IconButton>
          <IconButton title={tr("Next")} onClick={() => step(1)}><ChevronRight size={17} /></IconButton>
          <h2 className="mr-auto text-[15px] font-semibold capitalize">{title}</h2>
          <div className="seg flex gap-1 rounded-xl border border-line bg-panel p-1" role="group" aria-label={tr("View")}>
            {([["month", tr("Month")], ["week", tr("Week")], ["day", tr("Day")], ["list", tr("List")]] as [View, string][]).map(([v, l]) => (
              <button key={v} type="button" aria-pressed={view === v} onClick={() => setView(v)} className={`seg-item rounded-lg px-2.5 py-1 text-[12.5px] font-medium ${view === v ? "bg-accent text-white" : "text-muted hover:text-fg"}`}>{l}</button>
            ))}
          </div>
        </div>
        <ErrorBox error={events.error} />
        {events.isLoading && !events.data ? <Spinner /> : (
          <>
            {view === "month" && <MonthView cursor={cursor} days={days} colorOf={colorOf} onOpen={open} onDay={(d) => { setCursor(d); setView("day"); }} onCreate={(d) => create(d, 9)} />}
            {view === "week" && <TimeGrid days={Array.from({ length: 7 }, (_, i) => addDays(from, i))} byDay={days} colorOf={colorOf} onOpen={open} onCreate={create} />}
            {view === "day" && <TimeGrid days={[cursor]} byDay={days} colorOf={colorOf} onOpen={open} onCreate={create} />}
            {view === "list" && <ListView from={from} days={days} colorOf={colorOf} onOpen={open} calendars={calendars} />}
          </>
        )}
      </div>

      {edit && <EventModal me={me} target={edit} calendars={calendars} onClose={() => setEdit(null)} />}
      {calEdit && <CalendarModal me={me} cal={calEdit === "new" ? null : calEdit} onClose={() => setCalEdit(null)} />}
    </div>
  );
}

function CalendarRow({ cal, shown, toggle, onEdit }: { cal: AgendaCalendar; shown: boolean; toggle: () => void; onEdit: () => void }) {
  const fileRef = useRef<HTMLInputElement>(null);
  const imp = useAction(async (f: File) => api.post<{ imported: number; skipped: number }>(`/api/agenda/calendars/${cal.id}/import`, { data: await readFileText(f) }), {
    success: (r) => trn(r.imported, "{0} event imported", "{0} events imported"),
  });
  const sub = cal.kind === "family" ? tr("Everyone on the NAS") : cal.kind === "shared" ? tr("Shared by {0}", cal.owner ?? "") : cal.kind === "mine" && (cal.everyone || cal.users?.length || cal.groups?.length) ? tr("Shared") : "";
  return (
    <li className="group flex items-center gap-2 px-4 py-1.5 text-[13px]">
      <input type="checkbox" className="h-4 w-4 shrink-0" style={{ accentColor: cal.color }} checked={shown} onChange={toggle} aria-label={cal.name} />
      <span className="h-2.5 w-2.5 shrink-0 rounded-full" style={{ background: cal.color }} />
      <span className="min-w-0 flex-1">
        <span className="block truncate">{cal.name}</span>
        {sub && <span className="block truncate text-[11px] text-muted">{sub}</span>}
      </span>
      {cal.muted && <BellOff size={13} className="text-muted" aria-label={tr("Reminders off")} />}
      <span className="flex opacity-60 group-hover:opacity-100">
        <IconButton title={tr("Import a .ics file")} className="h-7 w-7" onClick={() => fileRef.current?.click()}><Upload size={13} /></IconButton>
        <a className="inline-flex h-7 w-7 items-center justify-center rounded-lg text-muted hover:bg-panel-2 hover:text-fg" href={`/api/agenda/calendars/${cal.id}/export`} title={tr("Download (.ics)")} aria-label={tr("Download (.ics)")}><Download size={13} /></a>
        {cal.kind !== "personal" && <IconButton title={tr("Calendar settings")} className="h-7 w-7" onClick={onEdit}><Pencil size={13} /></IconButton>}
      </span>
      <input ref={fileRef} type="file" accept=".ics,text/calendar" className="hidden" onChange={(e) => { const f = e.target.files?.[0]; if (f) imp.mutate(f); e.target.value = ""; }} />
    </li>
  );
}

function Chip({ o, color, onOpen, compact }: { o: Occurrence; color: string; onOpen: (o: Occurrence) => void; compact?: boolean }) {
  const [a] = occRange(o);
  return (
    <button
      type="button"
      onClick={(e) => { e.stopPropagation(); onOpen(o); }}
      className="flex w-full min-w-0 items-center gap-1 truncate rounded-md px-1.5 py-0.5 text-left text-[11.5px] leading-tight hover:brightness-110"
      style={o.allDay ? { background: color, color: "white" } : { background: `${color}22`, color: "var(--fg)", borderLeft: `3px solid ${color}` }}
      title={o.title}
    >
      {o.birthday && <Cake size={11} className="shrink-0" />}
      {!o.allDay && !compact && <span className="shrink-0 tabular-nums opacity-70">{timeFmt.format(a)}</span>}
      <span className="truncate">{o.title}</span>
    </button>
  );
}

function MonthView({ cursor, days, colorOf, onOpen, onDay, onCreate }: { cursor: Date; days: Map<string, Occurrence[]>; colorOf: (o: Occurrence) => string; onOpen: (o: Occurrence) => void; onDay: (d: Date) => void; onCreate: (d: Date) => void }) {
  const grid = monthGrid(cursor);
  const today = dayKey(new Date());
  const wd = fmt({ weekday: "short" });
  return (
    <div className="card overflow-hidden" role="grid" aria-label={tr("Month")}>
      <div className="grid grid-cols-7 border-b border-line text-center text-[11.5px] font-medium text-muted">
        {grid[0].map((d) => <div key={dayKey(d)} className="py-1.5 capitalize">{wd.format(d)}</div>)}
      </div>
      {grid.map((row) => (
        <div key={dayKey(row[0])} className="grid grid-cols-7 border-b border-line last:border-b-0" role="row">
          {row.map((d) => {
            const k = dayKey(d);
            const list = days.get(k) ?? [];
            const other = d.getMonth() !== cursor.getMonth();
            return (
              <div key={k} role="gridcell" onClick={() => onCreate(d)} className={`min-h-[88px] cursor-pointer border-r border-line p-1 last:border-r-0 hover:bg-panel-2/50 ${other ? "opacity-45" : ""}`}>
                <button type="button" onClick={(e) => { e.stopPropagation(); onDay(d); }} className={`mb-0.5 flex h-6 w-6 items-center justify-center rounded-full text-[12px] ${k === today ? "bg-accent font-semibold text-white" : "hover:bg-panel-2"}`} aria-label={fmt({ dateStyle: "full" }).format(d)}>{d.getDate()}</button>
                <div className="space-y-0.5">
                  {list.slice(0, 3).map((o, i) => <Chip key={o.calendar + o.id + o.start + i} o={o} color={colorOf(o)} onOpen={onOpen} />)}
                  {list.length > 3 && <button type="button" className="px-1.5 text-[11px] text-muted hover:text-fg" onClick={(e) => { e.stopPropagation(); onDay(d); }}>{tr("+{0} more", list.length - 3)}</button>}
                </div>
              </div>
            );
          })}
        </div>
      ))}
    </div>
  );
}

function TimeGrid({ days, byDay: map, colorOf, onOpen, onCreate }: { days: Date[]; byDay: Map<string, Occurrence[]>; colorOf: (o: Occurrence) => string; onOpen: (o: Occurrence) => void; onCreate: (d: Date, hour?: number) => void }) {
  const scroller = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (scroller.current) scroller.current.scrollTop = 7.5 * HOUR;
  }, []);
  const today = dayKey(new Date());
  const head = fmt({ weekday: "short", day: "numeric" });
  const now = new Date();
  const cols = `48px repeat(${days.length}, minmax(0, 1fr))`;
  return (
    <div className="card overflow-hidden">
      <div className="grid border-b border-line" style={{ gridTemplateColumns: cols }}>
        <div />
        {days.map((d) => (
          <div key={dayKey(d)} className={`border-l border-line px-1 py-1.5 text-center text-[12px] capitalize ${dayKey(d) === today ? "font-semibold text-accent" : "text-muted"}`}>{head.format(d)}</div>
        ))}
      </div>
      <div className="grid border-b border-line" style={{ gridTemplateColumns: cols }}>
        <div className="py-1 pr-1 text-right text-[10.5px] text-muted">{tr("All day")}</div>
        {days.map((d) => (
          <div key={dayKey(d)} className="min-h-[26px] space-y-0.5 border-l border-line p-0.5">
            {(map.get(dayKey(d)) ?? []).filter((o) => o.allDay).map((o, i) => <Chip key={o.id + i} o={o} color={colorOf(o)} onOpen={onOpen} />)}
          </div>
        ))}
      </div>
      <div ref={scroller} className="relative max-h-[62vh] overflow-y-auto">
        <div className="grid" style={{ gridTemplateColumns: cols, height: 24 * HOUR }}>
          <div className="relative">
            {Array.from({ length: 24 }, (_, h) => (
              <div key={h} className="absolute right-1 -translate-y-1/2 text-[10.5px] tabular-nums text-muted" style={{ top: h * HOUR }}>{h > 0 ? timeFmt.format(new Date(2000, 0, 1, h)) : ""}</div>
            ))}
          </div>
          {days.map((d) => (
            <div key={dayKey(d)} className="relative border-l border-line" onClick={(e) => {
              const y = e.clientY - (e.currentTarget as HTMLElement).getBoundingClientRect().top;
              onCreate(d, Math.max(0, Math.min(23, Math.floor(y / HOUR))));
            }}>
              {Array.from({ length: 24 }, (_, h) => <div key={h} className="absolute inset-x-0 border-t border-line/60" style={{ top: h * HOUR }} />)}
              {dayKey(d) === today && <div className="absolute inset-x-0 z-10 h-0.5 bg-danger" style={{ top: ((now.getHours() * 60 + now.getMinutes()) / 60) * HOUR }} />}
              {layoutDay(map.get(dayKey(d)) ?? [], d).map((p, i) => {
                const color = colorOf(p.occ);
                const [a, b] = occRange(p.occ);
                return (
                  <button
                    key={p.occ.id + i}
                    type="button"
                    onClick={(e) => { e.stopPropagation(); onOpen(p.occ); }}
                    className="absolute overflow-hidden rounded-md px-1.5 py-0.5 text-left text-[11.5px] leading-tight hover:brightness-110"
                    style={{ top: (p.top / 60) * HOUR, height: Math.max(18, (p.height / 60) * HOUR - 2), left: `calc(${(p.col / p.cols) * 100}% + 2px)`, width: `calc(${100 / p.cols}% - 4px)`, background: `${color}2e`, borderLeft: `3px solid ${color}` }}
                  >
                    <span className="block truncate font-medium">{p.occ.title}</span>
                    <span className="block truncate text-[10.5px] text-muted">{timeFmt.format(a)} – {timeFmt.format(b)}</span>
                  </button>
                );
              })}
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

function ListView({ from, days, colorOf, onOpen, calendars }: { from: Date; days: Map<string, Occurrence[]>; colorOf: (o: Occurrence) => string; onOpen: (o: Occurrence) => void; calendars: AgendaCalendar[] }) {
  const keys = [...days.keys()].filter((k) => k >= dayKey(from)).sort();
  const names = new Map(calendars.map((c) => [c.id, c.name]));
  const head = fmt({ weekday: "long", day: "numeric", month: "long" });
  const today = dayKey(new Date());
  const tomorrow = dayKey(addDays(new Date(), 1));
  if (!keys.length) return <div className="card p-8 text-center text-[13px] text-muted">{tr("Nothing planned in the next two months.")}</div>;
  return (
    <div className="space-y-4">
      {keys.map((k) => {
        const [y, m, d] = k.split("-").map(Number);
        const label = k === today ? tr("Today") : k === tomorrow ? tr("Tomorrow") : head.format(new Date(y, m - 1, d));
        return (
          <section key={k}>
            <h3 className="mb-1.5 text-[12.5px] font-semibold capitalize text-muted">{label}</h3>
            <div className="card divide-y divide-line">
              {days.get(k)!.map((o, i) => {
                const [a, b] = occRange(o);
                return (
                  <button key={o.calendar + o.id + i} type="button" onClick={() => onOpen(o)} className="flex w-full items-center gap-3 px-4 py-2.5 text-left hover:bg-panel-2/50">
                    <span className="h-8 w-1 shrink-0 rounded-full" style={{ background: colorOf(o) }} />
                    <span className="w-24 shrink-0 text-[12px] tabular-nums text-muted">{o.allDay ? tr("All day") : `${timeFmt.format(a)} – ${timeFmt.format(b)}`}</span>
                    <span className="min-w-0 flex-1">
                      <span className="flex items-center gap-1.5 truncate text-[13.5px] font-medium">
                        {o.birthday && <Cake size={13} style={{ color: BIRTHDAY_COLOR }} />}
                        {o.birthday && o.age ? tr("{0} ({1} years old)", o.title, o.age) : o.title}
                        {o.recurring && <RepeatIcon size={12} className="text-muted" aria-label={tr("Repeats")} />}
                      </span>
                      <span className="flex items-center gap-1 truncate text-[11.5px] text-muted">
                        {o.birthday ? tr("Birthday") : names.get(o.calendar)}
                        {o.location && <><MapPin size={11} />{o.location}</>}
                      </span>
                    </span>
                  </button>
                );
              })}
            </div>
          </section>
        );
      })}
    </div>
  );
}
