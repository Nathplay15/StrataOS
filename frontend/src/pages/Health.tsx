// The Health record app (api/h_healthbook.go): one record per person of the
// family with their allergies, vaccines, appointments, prescriptions and
// check-ups, reminders, and scans attached to each entry. A record is
// private to the account that made it; its owner chooses explicitly who
// else manages it (the other parent) or sees it — administrators included.
import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlarmClock, CalendarDays, CheckCircle2, Download, FileText, HeartPulse, Info, Lock, Paperclip, Pencil, Pill, Plus, Settings, Share2, ShieldAlert, Stethoscope, Syringe, Trash2, UserRound, Users,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { bytes, cx } from "../lib/format";
import { lang, locale, srv, tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { addYears, age, daysTo, dueState, entriesOf, KINDS, localDay, reminderDate, upcoming, type DueState, type EntryKind, type HEntry } from "../lib/healthbook";
import { Badge, Button, Checkbox, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";

interface HFile { id: string; entry: string; name: string; type: string; size: number; added: string; by: string }

interface Access { managers: string[]; readers: string[]; groups: string[] }

interface HRecord {
  id: string;
  name: string;
  birth: string;
  account: string;
  bloodType: string;
  doctor: string;
  notes: string;
  owner: string;
  mine: boolean;
  self: boolean;
  canEdit: boolean;
  shared: boolean;
  access: Access;
  entries: HEntry[];
  files: HFile[];
  rev: number;
  updated: string;
  updatedBy: string;
}

interface RecordList { records: HRecord[]; space: { used: number; limit: number } }
interface HealthSettings { off: boolean; quotaMb: number; fileMb: number; count: number }

const QK = ["healthbook"];
const BLOOD = ["", "A+", "A-", "B+", "B-", "AB+", "AB-", "O+", "O-"];

const fileURL = (id: string, fid: string, extra = "") => `/api/healthbook/${id}/files/${fid}${extra}`;

/** Sends a file (a scan) to a record, attached to an entry. */
async function uploadFile(id: string, entry: string, f: File): Promise<HFile> {
  const res = await fetch(`/api/healthbook/${id}/files?entry=${encodeURIComponent(entry)}&name=${encodeURIComponent(f.name)}`, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as HFile;
}

const fmtDay = (d?: string) => (d ? new Date(d + "T12:00:00").toLocaleDateString(locale, { day: "numeric", month: "long", year: "numeric" }) : "");

const kindLabel = (k: EntryKind) => ({
  vaccine: tr("Vaccines"), appointment: tr("Appointments"), prescription: tr("Prescriptions"), checkup: tr("Check-ups"), allergy: tr("Allergies"),
})[k];

const kindOne = (k: EntryKind) => ({
  vaccine: tr("Vaccine"), appointment: tr("Appointment"), prescription: tr("Prescription"), checkup: tr("Check-up"), allergy: tr("Allergy"),
})[k];

function KindIcon({ kind, size = 15 }: { kind: EntryKind; size?: number }) {
  switch (kind) {
    case "vaccine": return <Syringe size={size} />;
    case "appointment": return <CalendarDays size={size} />;
    case "prescription": return <Pill size={size} />;
    case "checkup": return <Stethoscope size={size} />;
    default: return <ShieldAlert size={size} />;
  }
}

const severityLabel = (s?: string) => ({ mild: tr("Mild"), moderate: tr("Moderate"), severe: tr("Severe") } as Record<string, string>)[s ?? ""] ?? "";

function ageText(birth: string): string {
  const a = age(birth, new Date());
  if (!a) return "";
  return a.years < 2 ? trn(a.months, "{0} month", "{0} months", a.months) : trn(a.years, "{0} year old", "{0} years old", a.years);
}

/** The badge of what an entry reminds of. */
function DueBadge({ e }: { e: HEntry }) {
  const st: DueState = dueState(e, new Date());
  const day = reminderDate(e);
  const d = daysTo(day, new Date()) ?? 0;
  const next = e.kind === "appointment" ? "" : e.kind === "prescription" ? tr("Renew") : tr("Next");
  switch (st) {
    case "none": case "done": return null;
    case "late": return <Badge tone="danger"><AlarmClock size={11} className="mr-1 inline" />{tr("{0}: late since {1}", next, fmtDay(day))}</Badge>;
    case "soon": return <Badge tone="warn"><AlarmClock size={11} className="mr-1 inline" />{d === 0 ? tr("Today") : trn(d, "In {0} day", "In {0} days", d)}{next && ` · ${next}`}</Badge>;
    default: return <Badge tone="neutral">{next ? tr("{0}: {1}", next, fmtDay(day)) : fmtDay(day)}</Badge>;
  }
}

/* ---------- Entry form ---------- */

interface EForm {
  kind: EntryKind; title: string; date: string; time: string; due: string; who: string; place: string; dose: string; lot: string;
  severity: string; notes: string; paper: string; remindDays: number; done: boolean;
}

function formOf(e: HEntry | null, kind: EntryKind): EForm {
  return {
    kind: e?.kind ?? kind, title: e?.title ?? "", date: e?.date ?? (e ? "" : kind === "allergy" ? "" : localDay(new Date())), time: e?.time ?? "", due: e?.due ?? "",
    who: e?.who ?? "", place: e?.place ?? "", dose: e?.dose ?? "", lot: e?.lot ?? "", severity: e?.severity ?? "", notes: e?.notes ?? "",
    paper: e?.paper ?? "", remindDays: e?.remindDays ?? 0, done: !!e?.done,
  };
}

function EntryFiles({ rec, entry }: { rec: HRecord; entry: HEntry }) {
  const qc = useQueryClient();
  const { toast, confirm } = useUI();
  const input = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const files = rec.files.filter((f) => f.entry === entry.id);
  const send = async (list: FileList | null) => {
    if (!list?.length) return;
    setBusy(true);
    try {
      for (const f of Array.from(list)) await uploadFile(rec.id, entry.id, f);
      toast(trn(list.length, "{0} file added", "{0} files added", list.length));
    } catch (e) {
      toast(srv((e as Error).message), "error");
    } finally {
      setBusy(false);
      if (input.current) input.current.value = "";
      void qc.invalidateQueries({ queryKey: QK });
    }
  };
  const remove = async (f: HFile) => {
    if (!(await confirm({ title: tr("Delete this file?"), text: f.name, confirm: tr("Delete"), danger: true }))) return;
    try {
      await api.del(fileURL(rec.id, f.id));
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
    void qc.invalidateQueries({ queryKey: QK });
  };
  return (
    <div className="rounded-xl border border-line p-3">
      <div className="mb-2 flex items-center gap-2">
        <Paperclip size={15} className="text-muted" />
        <span className="flex-1 font-medium">{tr("Scans and documents")}</span>
        {rec.canEdit && (
          <>
            <input ref={input} type="file" multiple accept="image/*,application/pdf" className="hidden" onChange={(e) => void send(e.target.files)} />
            <Button size="sm" icon={<Plus size={14} />} loading={busy} onClick={() => input.current?.click()}>{tr("Add")}</Button>
          </>
        )}
      </div>
      {!files.length ? <p className="text-muted text-[12.5px]">{tr("A photo or a PDF of the prescription, of the vaccination page, of a report. On a phone, take the picture directly.")}</p> : (
        <ul className="space-y-1">
          {files.map((f) => (
            <li key={f.id} className="flex items-center gap-2 text-[13px]">
              <FileText size={14} className="shrink-0 text-muted" />
              <a className="min-w-0 flex-1 truncate text-accent hover:underline" href={fileURL(rec.id, f.id)} target="_blank" rel="noopener noreferrer">{f.name}</a>
              <span className="text-muted text-[12px]">{bytes(f.size)}</span>
              <a className="text-muted hover:text-fg" title={tr("Download")} aria-label={tr("Download")} href={fileURL(rec.id, f.id, "?download=1")} download><Download size={14} /></a>
              {rec.canEdit && <IconButton title={tr("Delete")} onClick={() => void remove(f)}><Trash2 size={13} /></IconButton>}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function EntryModal({ rec, entry, kind, simple, onClose, onCreated }: { rec: HRecord; entry: HEntry | null; kind: EntryKind; simple: boolean; onClose: () => void; onCreated: (e: HEntry) => void }) {
  const { confirm } = useUI();
  const [f, setF] = useState<EForm>(() => formOf(entry, kind));
  const set = <K extends keyof EForm>(k: K, v: EForm[K]) => setF((x) => ({ ...x, [k]: v }));
  const ro = !rec.canEdit;
  const k = f.kind;
  const valid = f.title.trim() !== "" && (k !== "appointment" || !!f.date);
  const body = () => ({
    kind: f.kind, title: f.title, date: f.date, time: k === "appointment" ? f.time : "", due: k === "appointment" || k === "allergy" ? "" : f.due,
    who: f.who, place: f.place, dose: f.dose, lot: f.lot, severity: k === "allergy" ? f.severity : "", notes: f.notes, paper: f.paper,
    remindDays: f.remindDays, done: f.done,
  });
  const save = useAction(() => (entry
    ? api.put<HEntry>(`/api/healthbook/${rec.id}/entries/${entry.id}`, { ...body(), rev: entry.rev })
    : api.post<HEntry>(`/api/healthbook/${rec.id}/entries`, body())), {
    success: entry ? tr("Saved") : tr("Added: you can now attach a scan"),
    onDone: (e) => (entry ? onClose() : onCreated(e)),
  });
  const del = useAction(() => api.del(`/api/healthbook/${rec.id}/entries/${entry!.id}`), { success: tr("Deleted"), onDone: onClose });
  const askDelete = async () => {
    if (await confirm({ title: tr("Delete this entry?"), text: tr("\"{0}\" and its scans are deleted. This cannot be undone.", entry!.title), confirm: tr("Delete"), danger: true })) del.mutate();
  };
  const titleLabel = { vaccine: tr("Which vaccine?"), appointment: tr("What for?"), prescription: tr("Which medicine?"), checkup: tr("Which check-up?"), allergy: tr("Allergic to") }[k];
  const placeholder = { vaccine: tr("Measles, mumps, rubella"), appointment: tr("Pediatrician"), prescription: tr("Amoxicillin"), checkup: tr("Eyes, teeth, hearing…"), allergy: tr("Peanuts, penicillin, pollen…") }[k];
  const dateLabel = { vaccine: tr("Given on"), appointment: tr("Day"), prescription: tr("Prescribed on"), checkup: tr("Last done on"), allergy: tr("Known since") }[k];
  const dueLabel = { vaccine: tr("Next booster"), prescription: tr("Renew by"), checkup: tr("Next check-up") } as Record<string, string>;
  const hasDetails = !!(entry && (entry.place || entry.lot || entry.notes || entry.paper));
  const details = (
    <div className="grid gap-3 sm:grid-cols-2">
      {k !== "allergy" && <Field label={tr("Place")}><Input value={f.place} disabled={ro} maxLength={200} onChange={(e) => set("place", e.target.value)} placeholder={k === "vaccine" ? tr("Doctor's office, pharmacy, school…") : ""} /></Field>}
      {k === "vaccine" && <Field label={tr("Batch number")} hint={tr("On the sticker in the vaccination booklet.")}><Input value={f.lot} disabled={ro} maxLength={200} onChange={(e) => set("lot", e.target.value)} /></Field>}
      <Field label={tr("Notes")} className="sm:col-span-2">
        <textarea className="input min-h-[70px] w-full" value={f.notes} disabled={ro} maxLength={4000} onChange={(e) => set("notes", e.target.value)} />
      </Field>
      <Field label={tr("Document in My papers (optional)")} hint={tr("The reference of a document already kept in the My papers app, if you use it.")}>
        <Input value={f.paper} disabled={ro} maxLength={64} onChange={(e) => set("paper", e.target.value.replace(/[^A-Za-z0-9_-]/g, ""))} />
      </Field>
      {entry?.paper && <a className="self-end text-accent text-[13px] hover:underline" href={`/papers?doc=${encodeURIComponent(entry.paper)}`}>{tr("Open in My papers")}</a>}
    </div>
  );
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><KindIcon kind={k} size={16} />{entry ? entry.title : tr("Add: {0}", kindOne(k))}<span className="text-muted text-[13px] font-normal">· {rec.name}</span></span>} footer={<>
      {entry && !ro && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={() => void askDelete()}>{tr("Delete")}</Button>}
      <Button onClick={onClose}>{ro ? tr("Close") : tr("Cancel")}</Button>
      {!ro && <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={() => save.mutate()}>{entry ? tr("Save") : tr("Add")}</Button>}
    </>}>
      <div className="space-y-4 text-[13.5px]">
        {ro && <Notice>{tr("{0} shares this record with you: you can see it, not change it.", rec.owner)}</Notice>}
        <div className="grid gap-3 sm:grid-cols-2">
          {!entry && (
            <Field label={tr("Kind")}>
              <Select value={k} onChange={(e) => set("kind", e.target.value as EntryKind)}>
                {KINDS.map((x) => <option key={x} value={x}>{kindOne(x)}</option>)}
              </Select>
            </Field>
          )}
          <Field label={titleLabel} className={entry ? "sm:col-span-2" : ""}>
            <Input autoFocus={!entry} value={f.title} disabled={ro} maxLength={200} placeholder={placeholder} onChange={(e) => set("title", e.target.value)} />
          </Field>
          <Field label={dateLabel}>
            <Input type="date" value={f.date} disabled={ro} onChange={(e) => set("date", e.target.value)} />
          </Field>
          {k === "appointment" && <Field label={tr("Time")}><Input type="time" value={f.time} disabled={ro} onChange={(e) => set("time", e.target.value)} /></Field>}
          {k === "allergy" && (
            <Field label={tr("Severity")}>
              <Select value={f.severity} disabled={ro} onChange={(e) => set("severity", e.target.value)}>
                <option value="">{tr("Unknown")}</option>
                <option value="mild">{tr("Mild")}</option>
                <option value="moderate">{tr("Moderate")}</option>
                <option value="severe">{tr("Severe")}</option>
              </Select>
            </Field>
          )}
          {dueLabel[k] && (
            <Field label={dueLabel[k]} hint={k === "vaccine" && f.date && !f.due ? (
              <span className="flex flex-wrap gap-2">{[1, 5, 10].map((y) => <button key={y} type="button" className="text-accent hover:underline" disabled={ro} onClick={() => set("due", addYears(f.date, y))}>{trn(y, "in {0} year", "in {0} years", y)}</button>)}</span>
            ) : undefined}>
              <Input type="date" value={f.due} disabled={ro} onChange={(e) => set("due", e.target.value)} />
            </Field>
          )}
          {k !== "allergy" && (
            <Field label={k === "prescription" ? tr("Prescribed by") : k === "vaccine" ? tr("Given by") : tr("With")}>
              <Input value={f.who} disabled={ro} maxLength={200} placeholder={tr("Dr Martin")} onChange={(e) => set("who", e.target.value)} />
            </Field>
          )}
          {(k === "vaccine" || k === "prescription") && (
            <Field label={k === "vaccine" ? tr("Dose") : tr("Dosage")}>
              <Input value={f.dose} disabled={ro} maxLength={200} placeholder={k === "vaccine" ? tr("1st dose, booster…") : tr("1 tablet morning and evening, 7 days")} onChange={(e) => set("dose", e.target.value)} />
            </Field>
          )}
          {k !== "allergy" && (reminderDate(f) || k === "appointment") && (
            <Field label={tr("Remind me")} hint={tr("By email, to you and to the people who manage this record.")}>
              <Select value={String(f.remindDays)} disabled={ro} onChange={(e) => set("remindDays", Number(e.target.value))}>
                <option value="0">{k === "appointment" ? tr("The day before") : tr("Two weeks before")}</option>
                <option value="3">{tr("Three days before")}</option>
                <option value="30">{tr("One month before")}</option>
                <option value="-1">{tr("No reminder")}</option>
              </Select>
            </Field>
          )}
          {entry && k !== "allergy" && reminderDate(f) && (
            <div className="flex items-end">
              <Checkbox checked={f.done} disabled={ro} onChange={(v) => set("done", v)} label={k === "appointment" ? tr("Took place or cancelled") : tr("Done: no more reminder")} />
            </div>
          )}
        </div>
        {simple && !hasDetails ? <Details label={tr("More details (place, batch number, notes…)")}>{details}</Details> : details}
        {entry ? <EntryFiles rec={rec} entry={entry} /> : <p className="text-muted text-[12.5px]">{tr("Once it is added, you can attach a scan or a photo.")}</p>}
        <ErrorBox error={save.error ?? del.error} />
      </div>
    </Modal>
  );
}

/* ---------- Record form and access ---------- */

function RecordModal({ rec, me, people, onClose, onCreated }: { rec: HRecord | null; me: Me; people: string[]; onClose: () => void; onCreated: (r: HRecord) => void }) {
  const { confirm } = useUI();
  const myName = me.fullName || me.username;
  const [f, setF] = useState({ name: rec?.name ?? myName, birth: rec?.birth ?? "", bloodType: rec?.bloodType ?? "", doctor: rec?.doctor ?? "", notes: rec?.notes ?? "", who: "self" as "self" | "child" | "other", account: "" });
  const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((x) => ({ ...x, [k]: v }));
  const ro = !!rec && !rec.canEdit;
  const body = { name: f.name, birth: f.birth, bloodType: f.bloodType, doctor: f.doctor, notes: f.notes };
  const save = useAction(() => (rec
    ? api.put<HRecord>(`/api/healthbook/${rec.id}`, { ...body, rev: rec.rev })
    : api.post<HRecord>("/api/healthbook", { ...body, account: f.who === "self" ? me.username : f.who === "other" ? f.account : "" })), {
    success: rec ? tr("Saved") : tr("Record created"),
    onDone: (r) => (rec ? onClose() : onCreated(r)),
  });
  const del = useAction(() => api.del(`/api/healthbook/${rec!.id}`), { success: tr("Record deleted"), onDone: onClose });
  const askDelete = async () => {
    if (await confirm({ title: tr("Delete this health record?"), text: tr("The record of {0}, all its entries and scans are deleted, for everyone who sees it. This cannot be undone.", rec!.name), confirm: tr("Delete"), danger: true })) del.mutate();
  };
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><UserRound size={16} />{rec ? rec.name : tr("New health record")}</span>} footer={<>
      {rec?.mine && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={() => void askDelete()}>{tr("Delete")}</Button>}
      <Button onClick={onClose}>{ro ? tr("Close") : tr("Cancel")}</Button>
      {!ro && <Button variant="primary" disabled={!f.name.trim() || (!rec && f.who === "other" && !f.account)} loading={save.isPending} onClick={() => save.mutate()}>{rec ? tr("Save") : tr("Create")}</Button>}
    </>}>
      <div className="space-y-4 text-[13.5px]">
        {!rec && (
          <Field label={tr("Whose record is it?")}>
            <div className="space-y-2">
              <label className="flex items-center gap-2"><input type="radio" checked={f.who === "self"} onChange={() => setF((x) => ({ ...x, who: "self", name: x.name || myName }))} />{tr("Mine")}</label>
              <label className="flex items-center gap-2"><input type="radio" checked={f.who === "child"} onChange={() => setF((x) => ({ ...x, who: "child", name: x.name === myName ? "" : x.name }))} />{tr("A child or a relative without an account on the NAS")}</label>
              {people.length > 0 && <label className="flex items-center gap-2"><input type="radio" checked={f.who === "other"} onChange={() => setF((x) => ({ ...x, who: "other", name: x.name === myName ? "" : x.name }))} />{tr("Someone with an account on the NAS")}</label>}
              {f.who === "other" && (
                <Select value={f.account} onChange={(e) => setF((x) => ({ ...x, account: e.target.value, name: x.name || e.target.value }))} aria-label={tr("Account")}>
                  <option value="">{tr("Choose…")}</option>
                  {people.map((u) => <option key={u} value={u}>{u}</option>)}
                </Select>
              )}
              {f.who === "other" && <p className="text-muted text-[12.5px]">{tr("This person will see their record. You manage it until you give it to them.")}</p>}
            </div>
          </Field>
        )}
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("Name")}><Input autoFocus value={f.name} disabled={ro} maxLength={80} placeholder={tr("Léa")} onChange={(e) => set("name", e.target.value)} /></Field>
          <Field label={tr("Date of birth")}><Input type="date" value={f.birth} disabled={ro} onChange={(e) => set("birth", e.target.value)} /></Field>
          <Field label={tr("Blood type")}>
            <Select value={f.bloodType} disabled={ro} onChange={(e) => set("bloodType", e.target.value)}>
              {BLOOD.map((b) => <option key={b} value={b}>{b || tr("Unknown")}</option>)}
            </Select>
          </Field>
          <Field label={tr("Family doctor")}><Input value={f.doctor} disabled={ro} maxLength={200} placeholder={tr("Dr Martin, 01 23 45 67 89")} onChange={(e) => set("doctor", e.target.value)} /></Field>
          <Field label={tr("Notes")} className="sm:col-span-2">
            <textarea className="input min-h-[60px] w-full" value={f.notes} disabled={ro} maxLength={4000} placeholder={tr("Long-term treatment, health insurance number…")} onChange={(e) => set("notes", e.target.value)} />
          </Field>
        </div>
        {!rec && <p className="text-muted text-[12.5px]"><Lock size={12} className="mr-1 inline" />{tr("Only you will see this record, administrators of the NAS included, until you choose to share it.")}</p>}
        <ErrorBox error={save.error ?? del.error} />
      </div>
    </Modal>
  );
}

function AccessModal({ rec, onClose }: { rec: HRecord; onClose: () => void }) {
  const people = useQuery({ queryKey: ["healthbook-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/healthbook/people") });
  const [managers, setManagers] = useState<string[]>(rec.access.managers);
  const [readers, setReaders] = useState<string[]>(rec.access.readers);
  const [groups, setGroups] = useState<string[]>(rec.access.groups);
  const [account, setAccount] = useState(rec.account);
  const [to, setTo] = useState("");
  const [keep, setKeep] = useState(true);
  const { confirm } = useUI();
  const save = useAction(() => api.put(`/api/healthbook/${rec.id}/access`, { managers, readers, groups, account }), { success: tr("Sharing saved"), onDone: onClose });
  const give = useAction(() => api.post(`/api/healthbook/${rec.id}/transfer`, { to, keep }), { success: tr("Record given to {0}", to), onDone: onClose });
  const askGive = async () => {
    const text = keep ? tr("{0} becomes the owner of this record. You keep managing it.", to) : tr("{0} becomes the owner of this record. You will no longer see it unless they share it with you.", to);
    if (await confirm({ title: tr("Give this record?"), text, confirm: tr("Give") })) give.mutate();
  };
  const role = (u: string) => (managers.includes(u) ? "manage" : readers.includes(u) ? "read" : "none");
  const setRole = (u: string, r: string) => {
    setManagers((l) => (r === "manage" ? [...l.filter((x) => x !== u), u] : l.filter((x) => x !== u)));
    setReaders((l) => (r === "read" ? [...l.filter((x) => x !== u), u] : l.filter((x) => x !== u)));
  };
  const users = people.data?.users ?? [];
  const none = managers.length + readers.length + groups.length === 0 && (!account || account === rec.owner);
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Who sees the record of {0}", rec.name)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Save")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Health data is private: nobody sees this record unless you choose them here, not even the administrators of the NAS. Managers keep it up to date with you (the other parent); readers only see it.")}</p>
          {users.length ? (
            <div className="divide-y divide-line rounded-xl border border-line">
              {users.map((u) => (
                <div key={u} className="flex items-center gap-2 px-3 py-2">
                  <span className="flex-1 truncate">{u}</span>
                  <Select className="w-auto" value={role(u)} aria-label={u} onChange={(e) => setRole(u, e.target.value)}>
                    <option value="none">{tr("Does not see it")}</option>
                    <option value="read">{tr("Sees it")}</option>
                    <option value="manage">{tr("Manages it with me")}</option>
                  </Select>
                </div>
              ))}
            </div>
          ) : <p className="text-muted text-[12.5px]">{tr("No other account on this NAS yet.")}</p>}
          {(people.data?.groups.length ?? 0) > 0 && (
            <Details label={tr("Show it to a whole group (read only)")}>
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data!.groups.map((g) => <Checkbox key={g} checked={groups.includes(g)} onChange={() => setGroups((l) => (l.includes(g) ? l.filter((x) => x !== g) : [...l, g]))} label={<span><Users size={12} className="mr-1 inline" />{g}</span>} />)}</div>
            </Details>
          )}
          {users.length > 0 && (
            <Field label={tr("Account of {0}", rec.name)} hint={tr("The person this record is about sees it with their own account (read only).")}>
              <Select value={account === rec.owner ? "" : account} onChange={(e) => setAccount(e.target.value)}>
                <option value="">{tr("None")}</option>
                {users.map((u) => <option key={u} value={u}>{u}</option>)}
              </Select>
            </Field>
          )}
          {users.length > 0 && (
            <Details label={tr("Give this record to someone (a grown-up child)")}>
              <div className="space-y-2">
                <Select value={to} onChange={(e) => setTo(e.target.value)} aria-label={tr("New owner")}>
                  <option value="">{tr("Choose…")}</option>
                  {users.map((u) => <option key={u} value={u}>{u}</option>)}
                </Select>
                <Checkbox checked={keep} onChange={setKeep} label={tr("Keep managing it")} />
                <Button disabled={!to} loading={give.isPending} onClick={() => void askGive()}>{tr("Give")}</Button>
              </div>
            </Details>
          )}
          <ErrorBox error={save.error ?? give.error} />
        </div>
      )}
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["healthbook-settings"], queryFn: () => api.get<HealthSettings>("/api/healthbook/settings") });
  const [f, setF] = useState<HealthSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/healthbook/settings", { off: f!.off, quotaMb: f!.quotaMb, fileMb: f!.fileMb }), { success: tr("Settings saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Health record settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("App turned on")} hint={tr("Turned off, it leaves the menus of the users; nothing is deleted.")} />
          <p className="text-muted">{trn(f.count, "{0} health record on this NAS.", "{0} health records on this NAS.", f.count)} {tr("As an administrator, you do not see the records of the others.")}</p>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Space per account (MB)")} hint={tr("Scans of the records of each account.")}>
              <Input type="number" min={1} value={f.quotaMb} onChange={(e) => setF({ ...f, quotaMb: Number(e.target.value) })} />
            </Field>
            <Field label={tr("Largest file (MB)")}>
              <Input type="number" min={1} max={1024} value={f.fileMb} onChange={(e) => setF({ ...f, fileMb: Number(e.target.value) })} />
            </Field>
          </div>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Page ---------- */

function EntryRow({ e, rec, onOpen }: { e: HEntry; rec: HRecord; onOpen: () => void }) {
  const files = rec.files.filter((f) => f.entry === e.id).length;
  const sub = [e.kind === "appointment" ? [fmtDay(e.date), e.time].filter(Boolean).join(" ") : fmtDay(e.date), e.who, e.dose, e.kind === "allergy" ? severityLabel(e.severity) : ""].filter(Boolean).join(" · ");
  return (
    <button type="button" onClick={onOpen} className={cx("flex w-full items-center gap-3 px-3 py-2.5 text-left transition hover:bg-panel-2", e.done && "opacity-70")}>
      <span className={cx("flex h-8 w-8 shrink-0 items-center justify-center rounded-lg", e.kind === "allergy" && e.severity === "severe" ? "bg-danger/15 text-danger" : "bg-accent/10 text-accent")}><KindIcon kind={e.kind} /></span>
      <span className="min-w-0 flex-1">
        <span className="block truncate font-medium">{e.title}</span>
        {sub && <span className="text-muted block truncate text-[12.5px]">{sub}</span>}
      </span>
      {files > 0 && <span className="text-muted flex items-center gap-0.5 text-[12px]" title={tr("Scans")}><Paperclip size={12} />{files}</span>}
      {e.done && e.kind !== "appointment" && <CheckCircle2 size={14} className="text-ok" />}
      <DueBadge e={e} />
    </button>
  );
}

export default function HealthPage({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const simple = simpleMode(ui);
  const list = useQuery({ queryKey: QK, queryFn: () => api.get<RecordList>("/api/healthbook") });
  const people = useQuery({ queryKey: ["healthbook-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/healthbook/people") });
  const [sel, setSel] = useState<string>("");
  const [tab, setTab] = useState<EntryKind>("vaccine");
  const [entry, setEntry] = useState<{ id: string | "new"; kind: EntryKind } | null>(null);
  const [recordForm, setRecordForm] = useState<"new" | "edit" | null>(null);
  const [sharing, setSharing] = useState(false);
  const [settings, setSettings] = useState(false);
  const admin = me.role === "admin";
  const today = new Date();

  const records = useMemo(() => list.data?.records ?? [], [list.data]);
  const rec = records.find((r) => r.id === sel) ?? records[0] ?? null;
  const coming = upcoming(records, today, 30);
  const allergies = rec ? rec.entries.filter((e) => e.kind === "allergy") : [];
  const shown = rec ? entriesOf(rec.entries, tab, today) : [];
  const current = rec && entry && entry.id !== "new" ? rec.entries.find((e) => e.id === entry.id) ?? null : null;
  const hasSelf = records.some((r) => r.self);

  const disclaimer = (
    <p className="text-muted flex items-start gap-1.5 text-[12px]"><Info size={13} className="mt-0.5 shrink-0" />{tr("This record helps the family keep track: it is not medical advice. Ask a doctor or a pharmacist; in an emergency, call the emergency number.")}</p>
  );

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("Health record")}
        subtitle={tr("Vaccines, appointments, prescriptions and allergies of each person of the family, with reminders. Private to each person.")}
        icon={<HeartPulse size={20} />}
        actions={<>
          {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={16} /></IconButton>}
          {records.length > 0 && <Button icon={<Plus size={15} />} onClick={() => setRecordForm("new")}>{tr("Add a person")}</Button>}
        </>}
      />
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !rec ? (
        <>
          <Empty icon={<HeartPulse />} title={tr("No health record yet")}
            text={tr("Create a record for yourself and for each child: their vaccines with the next boosters, appointments, prescriptions with their scans, allergies. StrataOS reminds you by email before a booster or a check-up. Only you see a record, until you share it with the other parent.")}
            action={<Button variant="primary" icon={<Plus size={15} />} onClick={() => setRecordForm("new")}>{tr("Create a record")}</Button>} />
          {disclaimer}
        </>
      ) : (
        <>
          <div className="-mx-1 flex gap-2 overflow-x-auto px-1 pb-1" role="tablist" aria-label={tr("People")}>
            {records.map((r) => (
              <button key={r.id} type="button" role="tab" aria-selected={r.id === rec.id} onClick={() => setSel(r.id)}
                className={cx("flex shrink-0 items-center gap-2 rounded-full border px-3 py-1.5 text-[13.5px] transition", r.id === rec.id ? "border-accent bg-accent/10 text-fg" : "border-line hover:border-accent/50")}>
                <UserRound size={14} />{r.name}
                {r.self && <span className="text-muted text-[11.5px]">({tr("me")})</span>}
                {!r.mine && !r.self && <span className="text-muted text-[11.5px]">· {r.owner}</span>}
              </button>
            ))}
            {!hasSelf && <button type="button" onClick={() => setRecordForm("new")} className="text-muted flex shrink-0 items-center gap-1 rounded-full border border-dashed border-line px-3 py-1.5 text-[13px] hover:text-fg"><Plus size={13} />{tr("Add a person")}</button>}
          </div>

          {coming.length > 0 && (
            <Notice tone="warn">
              <div className="font-medium">{trn(coming.length, "One thing to plan in the family:", "{0} things to plan in the family:", coming.length)}</div>
              <ul className="mt-1 space-y-0.5">
                {coming.slice(0, 6).map((u) => (
                  <li key={u.entry.id}>
                    <button type="button" className="text-accent hover:underline" onClick={() => { setSel(u.record.id); setTab(u.entry.kind); setEntry({ id: u.entry.id, kind: u.entry.kind }); }}>
                      {u.record.name} — {u.entry.title}
                    </button>{" "}
                    <span className="text-muted">({u.state === "late" ? tr("late since {0}", fmtDay(reminderDate(u.entry))) : u.days === 0 ? tr("today") : fmtDay(reminderDate(u.entry))})</span>
                  </li>
                ))}
              </ul>
            </Notice>
          )}

          <div className="card space-y-3 p-4">
            <div className="flex flex-wrap items-start gap-3">
              <div className="min-w-0 flex-1">
                <h2 className="text-[17px] font-semibold">{rec.name}</h2>
                <div className="text-muted text-[13px]">{[ageText(rec.birth), rec.birth && tr("born on {0}", fmtDay(rec.birth)), rec.bloodType && tr("blood type {0}", rec.bloodType)].filter(Boolean).join(" · ") || " "}</div>
                {rec.doctor && <div className="mt-0.5 text-[13px]"><Stethoscope size={13} className="mr-1 inline text-muted" />{rec.doctor}</div>}
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {rec.shared ? <Badge tone="accent"><Users size={11} className="mr-1 inline" />{tr("Shared")}</Badge> : <Badge tone="neutral"><Lock size={11} className="mr-1 inline" />{tr("Private")}</Badge>}
                {rec.mine && <Button size="sm" icon={<Share2 size={14} />} onClick={() => setSharing(true)}>{tr("Share")}</Button>}
                <Button size="sm" icon={<Pencil size={14} />} onClick={() => setRecordForm("edit")}>{rec.canEdit ? tr("Edit") : tr("Details")}</Button>
              </div>
            </div>
            {!rec.canEdit && <Notice>{tr("{0} shares this record with you: you can see it, not change it.", rec.owner)}</Notice>}
            {rec.canEdit && !rec.mine && <p className="text-muted text-[12.5px]">{tr("Record of {0}: you manage it with them.", rec.owner)}</p>}
            {rec.mine && rec.access.managers.length > 0 && <p className="text-muted text-[12.5px]">{tr("Managed with {0}.", rec.access.managers.join(", "))}</p>}
            {rec.notes && <p className="whitespace-pre-wrap text-[13px]">{rec.notes}</p>}
            <div>
              <div className="mb-1 text-[12.5px] font-medium text-muted">{tr("Allergies")}</div>
              {allergies.length ? (
                <div className="flex flex-wrap gap-1.5">
                  {allergies.map((a) => (
                    <button key={a.id} type="button" onClick={() => setEntry({ id: a.id, kind: "allergy" })}>
                      <Badge tone={a.severity === "severe" ? "danger" : "warn"}><ShieldAlert size={11} className="mr-1 inline" />{a.title}{a.severity && ` · ${severityLabel(a.severity)}`}</Badge>
                    </button>
                  ))}
                </div>
              ) : <p className="text-muted text-[12.5px]">{tr("No allergy noted.")}</p>}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <div className="min-w-0 flex-1">
              <Tabs<EntryKind> value={tab} onChange={setTab} tabs={KINDS.map((k) => ({ id: k, label: <span className="flex items-center gap-1.5"><KindIcon kind={k} size={14} />{kindLabel(k)}<span className="text-muted text-[11.5px]">{rec.entries.filter((e) => e.kind === k).length || ""}</span></span> }))} />
            </div>
            {rec.canEdit && <Button variant="primary" icon={<Plus size={15} />} onClick={() => setEntry({ id: "new", kind: tab })}>{tr("Add: {0}", kindOne(tab))}</Button>}
          </div>
          {!shown.length ? (
            <Empty icon={<KindIcon kind={tab} size={22} />} title={tr("Nothing here yet")} text={{
              vaccine: tr("Copy the vaccines from the vaccination booklet, with the date of the next booster: you get a reminder before it."),
              appointment: tr("Note the next appointments: you get a reminder the day before."),
              prescription: tr("Keep the prescriptions with a photo or a scan, and the day to renew them."),
              checkup: tr("Eyes, teeth, hearing, pediatrician: note when the next check-up is due."),
              allergy: tr("Note the allergies and how severe they are: they show at the top of the record."),
            }[tab]} />
          ) : (
            <div className="card divide-y divide-line overflow-hidden p-0">
              {shown.map((e) => <EntryRow key={e.id} e={e} rec={rec} onOpen={() => setEntry({ id: e.id, kind: e.kind })} />)}
            </div>
          )}
          {list.data && list.data.space.used > 0 && (
            <p className={cx("text-[12px]", list.data.space.used > list.data.space.limit * 0.9 ? "text-warn" : "text-muted")}>
              {tr("Scans: {0} of {1}", bytes(list.data.space.used), bytes(list.data.space.limit))}
            </p>
          )}
          {disclaimer}
        </>
      )}
      {rec && entry && (entry.id === "new" || current) && (
        <EntryModal key={entry.id} rec={rec} entry={entry.id === "new" ? null : current} kind={entry.kind} simple={simple}
          onClose={() => setEntry(null)} onCreated={(e) => setEntry({ id: e.id, kind: e.kind })} />
      )}
      {recordForm && (
        <RecordModal key={recordForm} rec={recordForm === "edit" ? rec : null} me={me} people={people.data?.users ?? []}
          onClose={() => setRecordForm(null)} onCreated={(r) => { setSel(r.id); setRecordForm(null); }} />
      )}
      {sharing && rec && <AccessModal rec={rec} onClose={() => setSharing(false)} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}
