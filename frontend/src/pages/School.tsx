// The School app (api/h_school.go): each child's weekly timetable, homework
// with its due date and a "done" tick, and the school events and trips
// (things to bring, a permission slip to sign), which also go into the
// Agenda. A parent adds a child and chooses who in the family sees it; the
// child's own account gets a simple, friendly view where it ticks its
// homework.
import { useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Backpack, BookOpen, CalendarDays, CalendarPlus, Check, ClipboardCheck, Clock, GraduationCap, MapPin, NotebookPen, Pencil, Plus, Settings, Share2, Smile, Sparkles, Trash2, UserRound, Users,
} from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { cx } from "../lib/format";
import { locale, srv, tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import {
  addDays, groupHomework, lastDay, lessonsOf, nextLesson, nextSchoolDay, past, shownDays, slipsToSign, subjectHue, subjects, toDoBy, today as localToday, upcoming, weekday,
  type Homework, type HomeworkGroup, type SchoolEvent, type Slot,
} from "../lib/school";
import { Badge, Button, Checkbox, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";

interface Child {
  id: string;
  owner: string;
  name: string;
  grade?: string;
  school?: string;
  color?: string;
  account?: string;
  noAgenda?: boolean;
  share: { users: string[]; groups: string[]; edit?: boolean };
  slots: Slot[];
  homework: Homework[];
  events: SchoolEvent[];
  rev: number;
  mine: boolean;
  canEdit: boolean;
  canTick: boolean;
  isMe: boolean;
  inAgenda: boolean;
}

interface SchoolList { children: Child[]; today: string; agenda: boolean }

const COLORS = ["#8b5cf6", "#3b82f6", "#10b981", "#f59e0b", "#ef4444", "#ec4899", "#14b8a6", "#64748b"];
// Soft colours of the subjects (the same subject, the same colour).
const SUBJECT_COLORS = ["#60a5fa", "#34d399", "#fbbf24", "#f472b6", "#a78bfa", "#fb923c", "#2dd4bf", "#f87171", "#a3e635", "#38bdf8"];
const subjectColor = (s: string) => SUBJECT_COLORS[subjectHue(s, SUBJECT_COLORS.length)];

const KINDS: { id: string; label: string }[] = [
  { id: "event", label: tr("School event") },
  { id: "trip", label: tr("School trip") },
  { id: "meeting", label: tr("Parents' meeting") },
  { id: "exam", label: tr("School test") },
  { id: "holiday", label: tr("Holidays") },
];
const kindLabel = (k: string) => KINDS.find((x) => x.id === k)?.label ?? KINDS[0].label;

const fmtDay = (d: string) => (d ? new Date(d + "T12:00:00").toLocaleDateString(locale, { weekday: "long", day: "numeric", month: "long" }) : "");
const fmtShort = (d: string) => (d ? new Date(d + "T12:00:00").toLocaleDateString(locale, { weekday: "short", day: "numeric", month: "short" }) : "");
// 1 January 2024 was a Monday: day n of the week is 2024-01-0n.
const dayName = (n: number, style: "long" | "short" = "long") => new Date(Date.UTC(2024, 0, n, 12)).toLocaleDateString(locale, { weekday: style, timeZone: "UTC" });

const invalidate = (qc: ReturnType<typeof useQueryClient>) => void qc.invalidateQueries({ queryKey: ["school"] });

/** The due date in words: today, tomorrow, the day. */
function dueLabel(due: string, day: string): string {
  if (due === day) return tr("for today");
  if (due === addDays(day, 1)) return tr("for tomorrow");
  return tr("for {0}", fmtShort(due));
}

function SubjectTag({ s }: { s?: string }) {
  if (!s) return null;
  return <span className="inline-flex shrink-0 items-center rounded-md px-1.5 py-0.5 text-[11.5px] font-medium text-white" style={{ background: subjectColor(s) }}>{s}</span>;
}

/* ---------- Child profile ---------- */

function ChildModal({ child, onClose, onSaved }: { child: Child | null; onClose: () => void; onSaved: (id: string) => void }) {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const mine = !child || child.mine;
  const people = useQuery({ queryKey: ["school-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/school/people"), enabled: mine });
  const [f, setF] = useState({ name: child?.name ?? "", grade: child?.grade ?? "", school: child?.school ?? "", color: child?.color || COLORS[0], account: child?.account ?? "", noAgenda: !!child?.noAgenda });
  const [sharing, setSharing] = useState(false);
  const save = useAction(async () => {
    const body = { ...f, name: f.name.trim() };
    return child ? api.put<Child>(`/api/school/${child.id}`, { ...body, rev: child.rev }) : api.post<Child>("/api/school", body);
  }, { success: child ? tr("Saved") : tr("Child added"), onDone: (c) => { invalidate(qc); onSaved(c.id); onClose(); } });
  const del = useAction(() => api.del(`/api/school/${child!.id}`), { success: tr("Child removed"), onDone: () => { invalidate(qc); onClose(); } });
  const askDelete = async () => {
    if (await confirm({ title: tr("Remove {0}?", child!.name), text: tr("The timetable, the homework and the school events of {0} are deleted, and leave the Agenda. This cannot be undone.", child!.name), confirm: tr("Delete"), danger: true })) del.mutate();
  };
  return (
    <>
      <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><GraduationCap size={16} />{child ? child.name : tr("Add a child")}</span>} footer={<>
        {child?.mine && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={() => void askDelete()}>{tr("Delete")}</Button>}
        {child?.mine && <Button icon={<Share2 size={14} />} onClick={() => setSharing(true)}>{tr("Share")}</Button>}
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!f.name.trim()} loading={save.isPending} onClick={() => save.mutate()}>{child ? tr("Save") : tr("Add")}</Button>
      </>}>
        <div className="space-y-4 text-[13.5px]">
          <div className="grid gap-3 sm:grid-cols-3">
            <Field label={tr("First name")} className="sm:col-span-3">
              <Input autoFocus={!child} value={f.name} maxLength={60} placeholder={tr("Léa")} onChange={(e) => setF({ ...f, name: e.target.value })} />
            </Field>
            <Field label={tr("Class")}>
              <Input value={f.grade} maxLength={60} placeholder={tr("Year 5")} onChange={(e) => setF({ ...f, grade: e.target.value })} />
            </Field>
            <Field label={tr("School")} className="sm:col-span-2">
              <Input value={f.school} maxLength={60} placeholder={tr("Jules Ferry school")} onChange={(e) => setF({ ...f, school: e.target.value })} />
            </Field>
          </div>
          <Field label={tr("Colour")}>
            <div className="flex flex-wrap gap-2" role="radiogroup" aria-label={tr("Colour")}>
              {COLORS.map((c) => (
                <button key={c} type="button" role="radio" aria-checked={f.color === c} aria-label={c} onClick={() => setF({ ...f, color: c })}
                  className={cx("h-7 w-7 rounded-full border-2 transition", f.color === c ? "border-fg scale-110" : "border-transparent")} style={{ background: c }} />
              ))}
            </div>
          </Field>
          {mine && (
            <Field label={tr("The child's own account (optional)")} hint={tr("With its own account, the child sees its timetable, homework and events in a simple view, and ticks its homework when it is done. It cannot change anything else.")}>
              <Select value={f.account} onChange={(e) => setF({ ...f, account: e.target.value })}>
                <option value="">{tr("No account")}</option>
                {(people.data?.users ?? (f.account ? [f.account] : [])).map((u) => <option key={u} value={u}>{u}</option>)}
              </Select>
            </Field>
          )}
          <Switch checked={!f.noAgenda} onChange={(v) => setF({ ...f, noAgenda: !v })} label={tr("Show the school events in the Agenda")}
            hint={tr("They go into a calendar \"School · {0}\" seen by the same people, and on their phones.", f.name.trim() || "…")} />
          {child && !child.mine && <Notice>{tr("{0} added this child and chooses who sees it.", child.owner)}</Notice>}
          <ErrorBox error={save.error ?? del.error} />
        </div>
      </Modal>
      {sharing && child && <ShareModal child={child} onClose={() => setSharing(false)} />}
    </>
  );
}

function ShareModal({ child, onClose }: { child: Child; onClose: () => void }) {
  const qc = useQueryClient();
  const people = useQuery({ queryKey: ["school-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/school/people") });
  const [users, setUsers] = useState<string[]>(child.share.users);
  const [groups, setGroups] = useState<string[]>(child.share.groups);
  const [edit, setEdit] = useState(!!child.share.edit);
  const save = useAction(() => api.put(`/api/school/${child.id}/share`, { users, groups, edit }), {
    success: tr("Sharing saved"),
    onDone: () => { invalidate(qc); onClose(); },
  });
  const toggle = (l: string[], set: (v: string[]) => void, x: string) => set(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  const others = (people.data?.users ?? []).filter((u) => u !== child.account);
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Who sees {0}'s school life?", child.name)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Children's data stays private: only you see it, and the child's own account if you linked one. Choose here the other members of the family who may see it too.")}</p>
          <Field label={tr("People")}>
            {others.length ? (
              <div className="flex flex-wrap gap-x-4 gap-y-2">{others.map((u) => <Checkbox key={u} checked={users.includes(u)} onChange={() => toggle(users, setUsers, u)} label={u} />)}</div>
            ) : <p className="text-muted text-[12.5px]">{tr("No other account on this NAS yet.")}</p>}
          </Field>
          {(people.data?.groups.length ?? 0) > 0 && (
            <Field label={tr("Groups")}>
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data!.groups.map((g) => <Checkbox key={g} checked={groups.includes(g)} onChange={() => toggle(groups, setGroups, g)} label={<span><Users size={12} className="mr-1 inline" />{g}</span>} />)}</div>
            </Field>
          )}
          <Field label={tr("They can")}>
            <Select value={edit ? "edit" : "read"} disabled={none} onChange={(e) => setEdit(e.target.value === "edit")}>
              <option value="read">{tr("See only")}</option>
              <option value="edit">{tr("See and change the timetable, homework and events")}</option>
            </Select>
          </Field>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Homework ---------- */

function HomeworkModal({ child, hw, day, onClose }: { child: Child; hw: Homework | null; day: string; onClose: () => void }) {
  const qc = useQueryClient();
  const [subject, setSubject] = useState(hw?.subject ?? "");
  const [text, setText] = useState(hw?.text ?? "");
  const [due, setDue] = useState(hw?.due ?? nextSchoolDay(child.slots, day));
  const next = nextLesson(child.slots, subject, day);
  const save = useAction(() => {
    const body = { subject, text, due };
    return hw ? api.put(`/api/school/${child.id}/homework/${hw.id}`, body) : api.post(`/api/school/${child.id}/homework`, body);
  }, { success: hw ? tr("Saved") : tr("Homework added"), onDone: () => { invalidate(qc); onClose(); } });
  const del = useAction(() => api.del(`/api/school/${child.id}/homework/${hw!.id}`), { success: tr("Homework deleted"), onDone: () => { invalidate(qc); onClose(); } });
  const presets: { label: string; date: string }[] = [{ label: tr("Tomorrow"), date: addDays(day, 1) }];
  if (next) presets.push({ label: tr("Next {0} lesson", subject.trim()), date: next });
  presets.push({ label: tr("In a week"), date: addDays(day, 7) });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><NotebookPen size={16} />{hw ? tr("Homework") : tr("New homework for {0}", child.name)}</span>} footer={<>
      {hw && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={() => del.mutate()}>{tr("Delete")}</Button>}
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!text.trim() || !due} loading={save.isPending} onClick={() => save.mutate()}>{hw ? tr("Save") : tr("Add")}</Button>
    </>}>
      <div className="space-y-4 text-[13.5px]">
        <Field label={tr("Subject")}>
          <Input value={subject} maxLength={60} list="school-subjects" placeholder={tr("Maths")} onChange={(e) => setSubject(e.target.value)} />
          <datalist id="school-subjects">{subjects(child.slots).map((s) => <option key={s} value={s} />)}</datalist>
        </Field>
        <Field label={tr("What to do")}>
          <textarea className="input min-h-[80px] w-full" autoFocus={!hw} value={text} maxLength={1000} placeholder={tr("Exercise 3 page 12, learn the poem…")} onChange={(e) => setText(e.target.value)} />
        </Field>
        <Field label={tr("For")} hint={due ? fmtDay(due) : undefined}>
          <div className="mb-2 flex flex-wrap gap-2">
            {presets.map((p) => (
              <button key={p.label} type="button" onClick={() => setDue(p.date)}
                className={cx("rounded-full border px-3 py-1 text-[12.5px] transition", due === p.date ? "border-accent bg-accent/10 text-accent" : "border-line hover:border-accent/50")}>{p.label}</button>
            ))}
          </div>
          <Input type="date" value={due} aria-label={tr("For")} onChange={(e) => setDue(e.target.value)} />
        </Field>
        <ErrorBox error={save.error ?? del.error} />
      </div>
    </Modal>
  );
}

const GROUP_LABELS: Record<HomeworkGroup, string> = {
  late: tr("Late"), today: tr("For today"), tomorrow: tr("For tomorrow"), week: tr("This week"), later: tr("Later"), done: tr("Done"),
};

function useTick(child: Child) {
  const qc = useQueryClient();
  const { toast } = useUI();
  return async (h: Homework, done: boolean) => {
    try {
      await api.put(`/api/school/${child.id}/homework/${h.id}/done`, { done });
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
    invalidate(qc);
  };
}

function HomeworkRow({ h, child, day, big, onOpen }: { h: Homework; child: Child; day: string; big?: boolean; onOpen?: () => void }) {
  const tick = useTick(child);
  const late = !h.done && h.due < day;
  return (
    <div className={cx("flex items-start gap-3 rounded-xl border border-line bg-panel p-3", h.done && "opacity-60")}>
      <button type="button" disabled={!child.canTick} onClick={() => void tick(h, !h.done)} role="checkbox" aria-checked={!!h.done} aria-label={h.done ? tr("Not done after all") : tr("Done!")}
        className={cx("flex shrink-0 items-center justify-center rounded-full border-2 transition", big ? "h-9 w-9" : "h-6 w-6",
          h.done ? "border-ok bg-ok text-white" : "border-line hover:border-ok", !child.canTick && "cursor-default")}>
        {h.done && <Check size={big ? 20 : 14} strokeWidth={3} />}
      </button>
      <button type="button" className="min-w-0 flex-1 text-left" onClick={onOpen} disabled={!onOpen}>
        <div className="flex flex-wrap items-center gap-2">
          <SubjectTag s={h.subject} />
          <span className={cx("text-[12px]", late ? "text-danger font-medium" : "text-muted")}>{dueLabel(h.due, day)}</span>
        </div>
        <div className={cx("mt-1 whitespace-pre-wrap break-words", big ? "text-[15px]" : "text-[13.5px]", h.done && "line-through")}>{h.text}</div>
      </button>
    </div>
  );
}

function HomeworkTab({ child, day, onAdd, onOpen }: { child: Child; day: string; onAdd: () => void; onOpen: (h: Homework) => void }) {
  const groups = groupHomework(child.homework, day);
  if (!child.homework.length) {
    return <Empty icon={<NotebookPen />} title={tr("No homework")} text={tr("Write here the homework from the school diary or the school's website, with the day it is for: everyone sees what is left to do.")}
      action={child.canEdit ? <Button variant="primary" icon={<Plus size={15} />} onClick={onAdd}>{tr("Add homework")}</Button> : undefined} />;
  }
  return (
    <div className="space-y-4">
      {groups.map((g) => {
        const list = <div className="grid gap-2 md:grid-cols-2">{g.items.map((h) => <HomeworkRow key={h.id} h={h} child={child} day={day} onOpen={child.canEdit ? () => onOpen(h) : undefined} />)}</div>;
        return g.group === "done"
          ? <Details key={g.group} label={`${GROUP_LABELS.done} (${g.items.length})`}>{list}</Details>
          : (
            <section key={g.group} className="space-y-2">
              <h3 className={cx("text-[13px] font-semibold", g.group === "late" ? "text-danger" : "text-muted")}>{GROUP_LABELS[g.group]} <span className="font-normal">{g.items.length}</span></h3>
              {list}
            </section>
          );
      })}
    </div>
  );
}

/* ---------- Timetable ---------- */

function LessonModal({ child, slot, onClose }: { child: Child; slot: Slot | null; onClose: () => void }) {
  const qc = useQueryClient();
  const [f, setF] = useState<Slot>(slot ?? { id: "", day: 1, start: "08:30", end: "09:30", subject: "", room: "", teacher: "" });
  const [days, setDays] = useState<number[]>([slot?.day ?? 1]);
  const put = (slots: Slot[]) => api.put(`/api/school/${child.id}/timetable`, { slots });
  const save = useAction(() => {
    if (slot) return put(child.slots.map((s) => (s.id === slot.id ? f : s)));
    // A new lesson can be added on several days at once.
    return put([...child.slots, ...days.map((d) => ({ ...f, id: "", day: d }))]);
  }, { success: tr("Timetable saved"), onDone: () => { invalidate(qc); onClose(); } });
  const del = useAction(() => put(child.slots.filter((s) => s.id !== slot!.id)), { success: tr("Lesson removed"), onDone: () => { invalidate(qc); onClose(); } });
  const valid = f.subject.trim() !== "" && f.start < f.end && (slot ? true : days.length > 0);
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Clock size={16} />{slot ? f.subject || tr("Lesson") : tr("Add a lesson")}</span>} footer={<>
      {slot && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={() => del.mutate()}>{tr("Delete")}</Button>}
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={() => save.mutate()}>{slot ? tr("Save") : tr("Add")}</Button>
    </>}>
      <div className="space-y-4 text-[13.5px]">
        <Field label={tr("Subject")}>
          <Input autoFocus={!slot} value={f.subject} maxLength={60} list="school-lesson-subjects" placeholder={tr("Maths")} onChange={(e) => setF({ ...f, subject: e.target.value })} />
          <datalist id="school-lesson-subjects">{subjects(child.slots).map((s) => <option key={s} value={s} />)}</datalist>
        </Field>
        {slot ? (
          <Field label={tr("Day")}>
            <Select value={String(f.day)} onChange={(e) => setF({ ...f, day: Number(e.target.value) })}>
              {[1, 2, 3, 4, 5, 6, 7].map((d) => <option key={d} value={d}>{dayName(d)}</option>)}
            </Select>
          </Field>
        ) : (
          <Field label={tr("Days")}>
            <div className="flex flex-wrap gap-2">
              {[1, 2, 3, 4, 5, 6, 7].map((d) => (
                <button key={d} type="button" aria-pressed={days.includes(d)} onClick={() => setDays(days.includes(d) ? days.filter((x) => x !== d) : [...days, d])}
                  className={cx("rounded-full border px-3 py-1 text-[12.5px] capitalize transition", days.includes(d) ? "border-accent bg-accent/10 text-accent" : "border-line hover:border-accent/50")}>{dayName(d, "short")}</button>
              ))}
            </div>
          </Field>
        )}
        <div className="grid grid-cols-2 gap-3">
          <Field label={tr("From")}><Input type="time" value={f.start} onChange={(e) => setF({ ...f, start: e.target.value })} /></Field>
          <Field label={tr("To")} hint={f.end <= f.start ? <span className="text-danger">{tr("After the start")}</span> : undefined}><Input type="time" value={f.end} onChange={(e) => setF({ ...f, end: e.target.value })} /></Field>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <Field label={tr("Room (optional)")}><Input value={f.room ?? ""} maxLength={60} onChange={(e) => setF({ ...f, room: e.target.value })} /></Field>
          <Field label={tr("Teacher (optional)")}><Input value={f.teacher ?? ""} maxLength={60} onChange={(e) => setF({ ...f, teacher: e.target.value })} /></Field>
        </div>
        <ErrorBox error={save.error ?? del.error} />
      </div>
    </Modal>
  );
}

function LessonCard({ s, onOpen }: { s: Slot; onOpen?: () => void }) {
  return (
    <button type="button" disabled={!onOpen} onClick={onOpen} className="w-full rounded-lg border-l-4 bg-panel-2 px-2.5 py-1.5 text-left transition enabled:hover:brightness-105" style={{ borderColor: subjectColor(s.subject) }}>
      <div className="text-muted text-[11.5px] tabular-nums">{s.start} – {s.end}</div>
      <div className="truncate text-[13px] font-medium">{s.subject}</div>
      {(s.room || s.teacher) && <div className="text-muted truncate text-[11.5px]">{[s.room, s.teacher].filter(Boolean).join(" · ")}</div>}
    </button>
  );
}

function TimetableTab({ child, day, onAdd, onOpen }: { child: Child; day: string; onAdd: () => void; onOpen: (s: Slot) => void }) {
  if (!child.slots.length) {
    return <Empty icon={<Clock />} title={tr("No timetable yet")} text={tr("Copy the weekly timetable once, lesson by lesson: the child sees each morning what the day holds, and the homework form suggests the next lesson of a subject.")}
      action={child.canEdit ? <Button variant="primary" icon={<Plus size={15} />} onClick={onAdd}>{tr("Add a lesson")}</Button> : undefined} />;
  }
  const wd = weekday(day);
  return (
    <div className="grid gap-3 sm:grid-cols-3 lg:grid-cols-5">
      {shownDays(child.slots).map((d) => (
        <div key={d} className={cx("card space-y-2 p-2.5", d === wd && "ring-2 ring-accent/50")}>
          <div className="flex items-center justify-between px-0.5">
            <span className="text-[13px] font-semibold capitalize">{dayName(d)}</span>
            {d === wd && <Badge tone="accent">{tr("Today")}</Badge>}
          </div>
          {lessonsOf(child.slots, d).map((s) => <LessonCard key={s.id} s={s} onOpen={child.canEdit ? () => onOpen(s) : undefined} />)}
          {!lessonsOf(child.slots, d).length && <p className="text-muted px-0.5 text-[12px]">{tr("No lessons")}</p>}
        </div>
      ))}
    </div>
  );
}

/* ---------- Events ---------- */

function EventModal({ child, ev, day, agendaOn, onClose }: { child: Child; ev: SchoolEvent | null; day: string; agendaOn: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [f, setF] = useState<SchoolEvent>(ev ?? { id: "", kind: "trip", title: "", day: addDays(day, 7), until: "", start: "", end: "", place: "", notes: "", bring: "", slip: false, signed: false, remind: true });
  const [many, setMany] = useState(!!ev?.until);
  const [timed, setTimed] = useState(!!ev?.start);
  const set = <K extends keyof SchoolEvent>(k: K, v: SchoolEvent[K]) => setF((x) => ({ ...x, [k]: v }));
  const body = () => ({ ...f, until: many ? f.until : "", start: timed ? f.start : "", end: timed ? f.end : "" });
  const save = useAction(() => (ev ? api.put(`/api/school/${child.id}/events/${ev.id}`, body()) : api.post(`/api/school/${child.id}/events`, body())), {
    success: ev ? tr("Saved") : tr("Event added"), onDone: () => { invalidate(qc); onClose(); },
  });
  const del = useAction(() => api.del(`/api/school/${child.id}/events/${ev!.id}`), { success: tr("Event deleted"), onDone: () => { invalidate(qc); onClose(); } });
  const badUntil = many && !!f.until && f.until < f.day;
  const badTime = timed && !!f.end && !many && f.end <= (f.start ?? "");
  const valid = f.title.trim() !== "" && !!f.day && !badUntil && !badTime && (!timed || !!f.start) && (!many || !!f.until);
  const ro = !child.canEdit;
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><CalendarDays size={16} />{ev ? ev.title : tr("New school event for {0}", child.name)}</span>} footer={<>
      {ev && !ro && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={() => del.mutate()}>{tr("Delete")}</Button>}
      <Button onClick={onClose}>{ro ? tr("Close") : tr("Cancel")}</Button>
      {!ro && <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={() => save.mutate()}>{ev ? tr("Save") : tr("Add")}</Button>}
    </>}>
      <div className="space-y-4 text-[13.5px]">
        <div className="grid gap-3 sm:grid-cols-3">
          <Field label={tr("Kind")}>
            <Select value={f.kind} disabled={ro} onChange={(e) => set("kind", e.target.value)}>{KINDS.map((k) => <option key={k.id} value={k.id}>{k.label}</option>)}</Select>
          </Field>
          <Field label={tr("Title")} className="sm:col-span-2">
            <Input autoFocus={!ev} value={f.title} disabled={ro} maxLength={120} placeholder={tr("Visit to the science museum")} onChange={(e) => set("title", e.target.value)} />
          </Field>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={many ? tr("From") : tr("Date")}>
            <Input type="date" value={f.day} disabled={ro} onChange={(e) => set("day", e.target.value)} />
          </Field>
          {many && (
            <Field label={tr("To")} hint={badUntil ? <span className="text-danger">{tr("After the start")}</span> : undefined}>
              <Input type="date" value={f.until ?? ""} min={f.day} disabled={ro} onChange={(e) => set("until", e.target.value)} />
            </Field>
          )}
        </div>
        <div className="flex flex-wrap gap-x-6 gap-y-2">
          <Checkbox checked={many} disabled={ro} onChange={(v) => { setMany(v); if (v && !f.until) set("until", addDays(f.day, 1)); }} label={tr("Several days")} />
          <Checkbox checked={timed} disabled={ro} onChange={(v) => { setTimed(v); if (v && !f.start) setF((x) => ({ ...x, start: "08:30", end: "16:30" })); }} label={tr("At a set time")} />
        </div>
        {timed && (
          <div className="grid grid-cols-2 gap-3">
            <Field label={tr("Starts at")}><Input type="time" value={f.start ?? ""} disabled={ro} onChange={(e) => set("start", e.target.value)} /></Field>
            <Field label={tr("Ends at")} hint={badTime ? <span className="text-danger">{tr("After the start")}</span> : undefined}><Input type="time" value={f.end ?? ""} disabled={ro} onChange={(e) => set("end", e.target.value)} /></Field>
          </div>
        )}
        <Field label={tr("Where (optional)")}><Input value={f.place ?? ""} disabled={ro} maxLength={120} onChange={(e) => set("place", e.target.value)} /></Field>
        <Field label={tr("To bring (optional)")}>
          <Input value={f.bring ?? ""} disabled={ro} maxLength={1000} placeholder={tr("Packed lunch, water bottle, raincoat")} onChange={(e) => set("bring", e.target.value)} />
        </Field>
        <div className="space-y-2">
          <Checkbox checked={!!f.slip} disabled={ro} onChange={(v) => set("slip", v)} label={tr("A permission slip to sign")} />
          {f.slip && <div className="pl-6"><Checkbox checked={!!f.signed} disabled={ro} onChange={(v) => set("signed", v)} label={tr("Signed and given back")} /></div>}
          {agendaOn && !child.noAgenda && <Checkbox checked={!!f.remind} disabled={ro} onChange={(v) => set("remind", v)} label={tr("Remind us the evening before (6 pm)")} />}
        </div>
        <Field label={tr("Notes (optional)")}>
          <textarea className="input min-h-[60px] w-full" value={f.notes ?? ""} disabled={ro} maxLength={2000} onChange={(e) => set("notes", e.target.value)} />
        </Field>
        {agendaOn && !child.noAgenda && <p className="text-muted text-[12.5px]">{tr("It also shows in the Agenda, in the calendar \"School · {0}\".", child.name)}</p>}
        <ErrorBox error={save.error ?? del.error} />
      </div>
    </Modal>
  );
}

function EventCard({ e, onOpen, compact }: { e: SchoolEvent; onOpen?: () => void; compact?: boolean }) {
  const when = e.until ? tr("{0} to {1}", fmtShort(e.day), fmtShort(e.until)) : fmtDay(e.day);
  return (
    <button type="button" onClick={onOpen} disabled={!onOpen} className="card w-full space-y-1.5 p-3 text-left transition enabled:hover:border-accent/50">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={e.kind === "trip" ? "accent" : e.kind === "exam" ? "warn" : "neutral"}>{kindLabel(e.kind)}</Badge>
        {e.slip && (e.signed ? <Badge tone="ok"><Check size={11} className="mr-1 inline" />{tr("Slip signed")}</Badge> : <Badge tone="danger"><ClipboardCheck size={11} className="mr-1 inline" />{tr("Slip to sign")}</Badge>)}
      </div>
      <div className="font-medium">{e.title}</div>
      <div className="text-muted text-[12.5px] first-letter:uppercase">{when}{e.start ? ` · ${e.start}${e.end ? "–" + e.end : ""}` : ""}</div>
      {e.place && !compact && <div className="text-muted flex items-center gap-1 text-[12.5px]"><MapPin size={12} />{e.place}</div>}
      {e.bring && <div className="flex items-start gap-1 text-[12.5px]"><Backpack size={13} className="mt-0.5 shrink-0 text-accent" />{e.bring}</div>}
    </button>
  );
}

function EventsTab({ child, day, onAdd, onOpen }: { child: Child; day: string; onAdd: () => void; onOpen: (e: SchoolEvent) => void }) {
  const next = upcoming(child.events, day);
  const done = past(child.events, day);
  if (!child.events.length) {
    return <Empty icon={<CalendarDays />} title={tr("No school events")} text={tr("School trips, shows, parents' meetings, tests, holidays: note them with what to bring and the permission slip to sign. They also show in the Agenda.")}
      action={child.canEdit ? <Button variant="primary" icon={<Plus size={15} />} onClick={onAdd}>{tr("Add an event")}</Button> : undefined} />;
  }
  return (
    <div className="space-y-4">
      {next.length ? (
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">{next.map((e) => <EventCard key={e.id} e={e} onOpen={() => onOpen(e)} />)}</div>
      ) : <p className="text-muted text-[13px]">{tr("Nothing coming up.")}</p>}
      {done.length > 0 && (
        <Details label={`${tr("Past")} (${done.length})`}>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">{done.map((e) => <EventCard key={e.id} e={e} compact onOpen={() => onOpen(e)} />)}</div>
        </Details>
      )}
    </div>
  );
}

/* ---------- The child's view ---------- */

function KidView({ child, day }: { child: Child; day: string }) {
  const wd = weekday(day);
  const lessons = lessonsOf(child.slots, wd);
  const tomorrow = nextSchoolDay(child.slots, day);
  const bag = subjects(lessonsOf(child.slots, weekday(tomorrow)));
  const todo = toDoBy(child.homework, tomorrow);
  const doneRecent = child.homework.filter((h) => h.done && h.due >= day && h.due <= tomorrow);
  const soon = upcoming(child.events, day, 3);
  const hour = new Date().getHours();
  return (
    <div className="space-y-4">
      <div className="card flex items-center gap-4 p-4" style={{ background: `linear-gradient(135deg, ${child.color || COLORS[0]}22, transparent)` }}>
        <div className="flex h-14 w-14 shrink-0 items-center justify-center rounded-2xl text-white" style={{ background: child.color || COLORS[0] }}><Smile size={30} /></div>
        <div>
          <div className="text-[20px] font-semibold">{hour < 18 ? tr("Hello {0}!", child.name) : tr("Good evening {0}!", child.name)}</div>
          <div className="text-muted first-letter:uppercase">{fmtDay(day)}</div>
        </div>
      </div>
      <div className="grid gap-4 lg:grid-cols-2">
        <section className="card space-y-3 p-4">
          <h3 className="flex items-center gap-2 text-[15px] font-semibold"><NotebookPen size={18} className="text-accent" />{tr("My homework")}</h3>
          {todo.length === 0 ? (
            <div className="flex items-center gap-3 rounded-xl bg-ok/10 p-3 text-ok"><Sparkles size={22} /><span className="font-medium">{doneRecent.length ? tr("All done! Well done.") : tr("No homework for now.")}</span></div>
          ) : (
            <div className="space-y-2">{todo.map((h) => <HomeworkRow key={h.id} h={h} child={child} day={day} big />)}</div>
          )}
          {doneRecent.length > 0 && todo.length > 0 && <p className="text-muted text-[12.5px]">{tr("{0} already done, keep going!", doneRecent.length)}</p>}
        </section>
        <section className="card space-y-3 p-4">
          <h3 className="flex items-center gap-2 text-[15px] font-semibold"><BookOpen size={18} className="text-accent" />{tr("Today at school")}</h3>
          {lessons.length ? <div className="space-y-1.5">{lessons.map((s) => <LessonCard key={s.id} s={s} />)}</div> : <p className="text-muted">{child.slots.length ? tr("No school today.") : tr("The timetable is not filled in yet.")}</p>}
          {bag.length > 0 && (
            <div className="rounded-xl bg-panel-2 p-3 text-[13px]">
              <div className="mb-1 flex items-center gap-1.5 font-medium"><Backpack size={15} className="text-accent" /><span className="first-letter:uppercase">{tr("For {0}, pack:", fmtDay(tomorrow))}</span></div>
              <div className="flex flex-wrap gap-1.5">{bag.map((s) => <SubjectTag key={s} s={s} />)}</div>
            </div>
          )}
        </section>
      </div>
      {soon.length > 0 && (
        <section className="space-y-2">
          <h3 className="flex items-center gap-2 text-[15px] font-semibold"><CalendarDays size={18} className="text-accent" />{tr("Coming up")}</h3>
          <div className="grid gap-3 md:grid-cols-3">{soon.map((e) => <EventCard key={e.id} e={e} compact />)}</div>
        </section>
      )}
    </div>
  );
}

/* ---------- Settings ---------- */

function SettingsModal({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const s = useQuery({ queryKey: ["school-settings"], queryFn: () => api.get<{ off: boolean; count: number }>("/api/school/settings") });
  const [off, setOff] = useState<boolean | null>(null);
  useEffect(() => { if (s.data && off === null) setOff(s.data.off); }, [s.data, off]);
  const save = useAction(() => api.put("/api/school/settings", { off }), { success: tr("Settings saved"), onDone: () => { void qc.invalidateQueries({ queryKey: ["ui"] }); onClose(); } });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("School app settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={off === null} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {off === null ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!off} onChange={(v) => setOff(!v)} label={tr("App turned on")} hint={tr("Turned off, it leaves the menus of the users; nothing is deleted.")} />
          <p className="text-muted">{trn(s.data?.count ?? 0, "{0} child on this NAS.", "{0} children on this NAS.", s.data?.count ?? 0)}</p>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Page ---------- */

type View = "homework" | "timetable" | "events";

export default function SchoolPage({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const simple = simpleMode(ui);
  const list = useQuery({ queryKey: ["school"], queryFn: () => api.get<SchoolList>("/api/school") });
  const [sel, setSel] = useState<string>("");
  const [view, setView] = useState<View>("homework");
  const [kid, setKid] = useState<boolean | null>(null);
  const [profile, setProfile] = useState<{ id: string | null } | null>(null);
  const [hw, setHw] = useState<{ h: Homework | null } | null>(null);
  const [lesson, setLesson] = useState<{ s: Slot | null } | null>(null);
  const [ev, setEv] = useState<{ e: SchoolEvent | null } | null>(null);
  const [settings, setSettings] = useState(false);
  const admin = me.role === "admin";

  const children = useMemo(() => list.data?.children ?? [], [list.data]);
  const day = list.data?.today ?? localToday();
  const child = children.find((c) => c.id === sel) ?? children.find((c) => c.isMe) ?? children[0];
  // The child's own account opens on its simple view.
  const kidView = kid ?? !!child?.isMe;
  const canAdd = !children.some((c) => c.isMe) || children.some((c) => c.mine);

  const actions = <>
    {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={16} /></IconButton>}
    {child && <Button icon={kidView ? <UserRound size={15} /> : <Smile size={15} />} onClick={() => setKid(!kidView)}>{kidView ? tr("Full view") : tr("Child's view")}</Button>}
    {canAdd && <Button variant={children.length ? "secondary" : "primary"} icon={<Plus size={15} />} onClick={() => setProfile({ id: null })}>{tr("Add a child")}</Button>}
  </>;

  return (
    <div className="space-y-5">
      <PageHeader title={tr("Homework and school")} subtitle={tr("Each child's timetable, homework and school trips, in one place for the family.")} icon={<GraduationCap size={20} />} actions={actions} />
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !child ? (
        <Empty icon={<GraduationCap />} title={tr("No child yet")}
          text={tr("Add your children to follow their school life: the weekly timetable, the homework to tick when it is done, and the school trips with what to bring. You choose who in the family sees each child; nobody else does.")}
          action={<Button variant="primary" icon={<Plus size={15} />} onClick={() => setProfile({ id: null })}>{tr("Add a child")}</Button>} />
      ) : (
        <>
          {children.length > 1 && (
            <div className="flex flex-wrap gap-2" role="tablist" aria-label={tr("Children")}>
              {children.map((c) => (
                <button key={c.id} type="button" role="tab" aria-selected={c.id === child.id} onClick={() => setSel(c.id)}
                  className={cx("flex items-center gap-2 rounded-full border px-3 py-1.5 text-[13.5px] font-medium transition", c.id === child.id ? "border-accent bg-accent/10" : "border-line hover:border-accent/50")}>
                  <span className="h-3 w-3 rounded-full" style={{ background: c.color || COLORS[0] }} />{c.name}
                </button>
              ))}
            </div>
          )}
          {kidView ? <KidView child={child} day={day} /> : (
            <>
              <div className="card flex flex-wrap items-center gap-3 p-3">
                <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl text-white" style={{ background: child.color || COLORS[0] }}><GraduationCap size={20} /></div>
                <div className="min-w-0 flex-1">
                  <div className="font-semibold">{child.name}</div>
                  <div className="text-muted truncate text-[12.5px]">{[child.grade, child.school].filter(Boolean).join(" · ") || tr("Class and school not filled in")}</div>
                </div>
                {child.mine && (child.share.users.length + child.share.groups.length > 0 || child.account) && <span title={tr("Shared")}><Users size={15} className="text-muted" /></span>}
                {!child.mine && <Badge tone="accent">{child.owner}</Badge>}
                {child.inAgenda && !simple && <Badge tone="neutral"><CalendarDays size={11} className="mr-1 inline" />{tr("In the Agenda")}</Badge>}
                {child.canEdit && <IconButton title={tr("Edit the profile")} onClick={() => setProfile({ id: child.id })}><Pencil size={15} /></IconButton>}
              </div>
              <Alerts child={child} day={day} onOpen={(e) => setEv({ e })} />
              <div className="flex flex-wrap items-center gap-3">
                <div className="min-w-0 flex-1">
                  <Tabs<View> value={view} onChange={setView} tabs={[
                    { id: "homework", label: <span className="inline-flex items-center gap-1.5"><NotebookPen size={14} />{tr("Homework")} <span className="text-muted">{child.homework.filter((h) => !h.done).length}</span></span> },
                    { id: "timetable", label: <span className="inline-flex items-center gap-1.5"><Clock size={14} />{tr("Timetable")}</span> },
                    { id: "events", label: <span className="inline-flex items-center gap-1.5"><CalendarDays size={14} />{tr("Events and trips")} <span className="text-muted">{upcoming(child.events, day).length}</span></span> },
                  ]} />
                </div>
                {child.canEdit && (
                  view === "homework" ? <Button variant="primary" icon={<Plus size={15} />} onClick={() => setHw({ h: null })}>{tr("Add homework")}</Button>
                    : view === "timetable" ? <Button variant="primary" icon={<Plus size={15} />} onClick={() => setLesson({ s: null })}>{tr("Add a lesson")}</Button>
                      : <Button variant="primary" icon={<CalendarPlus size={15} />} onClick={() => setEv({ e: null })}>{tr("Add an event")}</Button>
                )}
              </div>
              {view === "homework" && <HomeworkTab child={child} day={day} onAdd={() => setHw({ h: null })} onOpen={(h) => setHw({ h })} />}
              {view === "timetable" && <TimetableTab child={child} day={day} onAdd={() => setLesson({ s: null })} onOpen={(s) => setLesson({ s })} />}
              {view === "events" && <EventsTab child={child} day={day} onAdd={() => setEv({ e: null })} onOpen={(e) => setEv({ e })} />}
            </>
          )}
        </>
      )}
      {profile && <ChildModal key={profile.id ?? "new"} child={profile.id ? children.find((c) => c.id === profile.id) ?? null : null} onClose={() => setProfile(null)} onSaved={(id) => setSel(id)} />}
      {hw && child && <HomeworkModal key={hw.h?.id ?? "new"} child={child} hw={hw.h} day={day} onClose={() => setHw(null)} />}
      {lesson && child && <LessonModal key={lesson.s?.id ?? "new"} child={child} slot={lesson.s} onClose={() => setLesson(null)} />}
      {ev && child && <EventModal key={ev.e?.id ?? "new"} child={child} ev={ev.e} day={day} agendaOn={!!list.data?.agenda} onClose={() => setEv(null)} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}

/** What needs the parents now: late homework, slips to sign. */
function Alerts({ child, day, onOpen }: { child: Child; day: string; onOpen: (e: SchoolEvent) => void }) {
  const late = child.homework.filter((h) => !h.done && h.due < day);
  const slips = slipsToSign(child.events, day);
  const soonTrip = upcoming(child.events, day).find((e) => e.bring && e.day <= addDays(day, 1) && lastDay(e) >= day);
  if (!late.length && !slips.length && !soonTrip) return null;
  return (
    <Notice tone="warn">
      <div className="space-y-1">
        {late.length > 0 && <div>{trn(late.length, "One piece of homework is late.", "{0} pieces of homework are late.", late.length)}</div>}
        {slips.map((e) => (
          <div key={e.id}>
            <button type="button" className="text-accent hover:underline" onClick={() => onOpen(e)}>{tr("Permission slip to sign: {0} ({1})", e.title, fmtShort(e.day))}</button>
          </div>
        ))}
        {soonTrip && <div className="flex items-start gap-1"><Backpack size={14} className="mt-0.5 shrink-0" />{tr("{0}: bring {1}", soonTrip.title, soonTrip.bring!)}</div>}
      </div>
    </Notice>
  );
}
