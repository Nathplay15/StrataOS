// The Loans app (api/h_loans.go): the things the family lent or borrowed
// (books, tools, games…; not money), with whom, since when, the date they
// should come back with a reminder, a photo, and the history of the
// returned ones. Tabs Lent / Borrowed / History, a form, a "returned"
// button, sharing with the family.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlarmClock, ArrowDownLeft, ArrowUpRight, Bike, BookOpen, Camera, CookingPot, Disc3, Dices, HandHelping, History, Image as ImageIcon, Package, Plus, RotateCcw, Search, Settings, Share2, Shirt, Trash2, Undo2, Users, Wrench,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { bytes, cx } from "../lib/format";
import { lang, locale, srv, tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { daysBetween, dueFrom, elapsed, loanState, matches, presetOf, today as localToday, DUE_PRESETS } from "../lib/loans";
import { Badge, Button, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Stat, Switch, Tabs, useUI, Checkbox } from "../components/ui";
import { useItemIntent } from "../lib/intent";

type Dir = "lent" | "borrowed";

interface Loan {
  id: string;
  dir: Dir;
  what: string;
  kind: string;
  person: string;
  since: string;
  due: string;
  remindDays: number;
  notes: string;
  returned: string;
  returnNote: string;
  owner: string;
  mine: boolean;
  shared: boolean;
  canEdit: boolean;
  share: { users: string[]; groups: string[]; edit?: boolean };
  photo: string;
  daysLeft: number | null;
  rev: number;
  updated: string;
  updatedBy: string;
}

interface LoanList { loans: Loan[]; people: string[]; today: string; space: { used: number; limit: number } }
interface LoansSettings { off: boolean; quotaMb: number; fileMb: number; count: number }

const KINDS: { id: string; label: string; icon: ReactNode }[] = [
  { id: "book", label: tr("Book or comic"), icon: <BookOpen size={14} /> },
  { id: "game", label: tr("Game or toy"), icon: <Dices size={14} /> },
  { id: "video", label: tr("Film, music or video game"), icon: <Disc3 size={14} /> },
  { id: "tool", label: tr("Tool or DIY"), icon: <Wrench size={14} /> },
  { id: "sport", label: tr("Sport or outdoors"), icon: <Bike size={14} /> },
  { id: "kitchen", label: tr("Kitchen"), icon: <CookingPot size={14} /> },
  { id: "clothes", label: tr("Clothes"), icon: <Shirt size={14} /> },
  { id: "other", label: tr("Other"), icon: <Package size={14} /> },
];
const kindOf = (id: string) => KINDS.find((k) => k.id === id) ?? KINDS[KINDS.length - 1];

const photoURL = (l: Loan, thumb = false) => `/api/loans/${l.id}/photo?v=${l.photo}${thumb ? "&thumb=1" : ""}`;

/** Sends the photo of a loan (raw body, like the file uploads). */
async function uploadPhoto(id: string, f: File): Promise<Loan> {
  const res = await fetch(`/api/loans/${id}/photo`, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as Loan;
}

const fmtDay = (d: string) => (d ? new Date(d + "T12:00:00").toLocaleDateString(locale, { day: "numeric", month: "long", year: "numeric" }) : "");
const fmtShort = (d: string) => (d ? new Date(d + "T12:00:00").toLocaleDateString(locale, { day: "numeric", month: "short" }) : "");

/** "3 weeks" — how long it has been out. */
function howLong(days: number): string {
  const e = elapsed(days);
  switch (e.unit) {
    case "day": return e.n === 0 ? tr("today") : trn(e.n, "{0} day", "{0} days", e.n);
    case "week": return trn(e.n, "{0} week", "{0} weeks", e.n);
    case "month": return trn(e.n, "{0} month", "{0} months", e.n);
    default: return trn(e.n, "{0} year", "{0} years", e.n);
  }
}

/** The badge of the date a loan should come back. */
function DueBadge({ l, day }: { l: Loan; day: string }) {
  const st = loanState(l, day);
  const left = l.due ? daysBetween(day, l.due) : 0;
  switch (st) {
    case "returned": return <Badge tone="ok">{tr("Returned on {0}", fmtShort(l.returned))}</Badge>;
    case "open": return null;
    case "late": return <Badge tone="danger"><AlarmClock size={11} className="mr-1 inline" />{trn(-left, "Late by {0} day", "Late by {0} days", -left)}</Badge>;
    case "soon": return <Badge tone="warn"><AlarmClock size={11} className="mr-1 inline" />{left === 0 ? tr("Due back today") : trn(left, "Due back in {0} day", "Due back in {0} days", left)}</Badge>;
    default: return <Badge tone="neutral">{tr("Back by {0}", fmtShort(l.due))}</Badge>;
  }
}

/* ---------- Loan form ---------- */

interface Form { dir: Dir; what: string; kind: string; person: string; since: string; due: string; preset: string; remindDays: number; notes: string }

function formOf(l: Loan | null, dir: Dir, day: string, copy?: Loan | null): Form {
  if (l) return { dir: l.dir, what: l.what, kind: l.kind, person: l.person, since: l.since, due: l.due, preset: presetOf(l.since, l.due), remindDays: l.remindDays, notes: l.notes };
  const c = copy ?? null;
  return { dir: c?.dir ?? dir, what: c?.what ?? "", kind: c?.kind ?? "book", person: c?.person ?? "", since: day, due: dueFrom(day, "1m"), preset: "1m", remindDays: 0, notes: "" };
}

function LoanModal({ loan, dir, copy, day, people, simple, onClose }: { loan: Loan | null; dir: Dir; copy?: Loan | null; day: string; people: string[]; simple: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const { confirm, toast } = useUI();
  const [f, setF] = useState<Form>(() => formOf(loan, dir, day, copy));
  const [photo, setPhoto] = useState<File | null>(null);
  const [sharing, setSharing] = useState(false);
  const pick = useRef<HTMLInputElement>(null);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((x) => ({ ...x, [k]: v }));
  const ro = !!loan && !loan.canEdit;
  const due = f.preset === "none" ? "" : f.preset === "date" ? f.due : dueFrom(f.since || day, f.preset);
  const badDue = !!due && !!f.since && due < f.since;
  const valid = f.what.trim() !== "" && f.person.trim() !== "" && !!f.since && f.since <= day && !badDue && (f.preset !== "date" || !!f.due);
  const preview = useMemo(() => (photo ? URL.createObjectURL(photo) : ""), [photo]);
  useEffect(() => () => { if (preview) URL.revokeObjectURL(preview); }, [preview]);

  const body = () => ({ dir: f.dir, what: f.what, kind: f.kind, person: f.person, since: f.since, due, remindDays: f.remindDays, notes: f.notes });
  const save = useAction(async () => {
    const l = loan ? await api.put<Loan>(`/api/loans/${loan.id}`, { ...body(), rev: loan.rev }) : await api.post<Loan>("/api/loans", body());
    if (photo) {
      try {
        await uploadPhoto(l.id, photo);
      } catch (e) {
        toast(srv((e as Error).message), "error");
      }
    }
    return l;
  }, {
    success: loan ? tr("Loan saved") : f.dir === "lent" ? tr("Loan recorded") : tr("Borrowing recorded"),
    onDone: () => { void qc.invalidateQueries({ queryKey: ["loans"] }); onClose(); },
  });
  const del = useAction(() => api.del(`/api/loans/${loan!.id}`), { success: tr("Loan deleted"), onDone: () => { void qc.invalidateQueries({ queryKey: ["loans"] }); onClose(); } });
  const delPhoto = useAction(() => api.del<Loan>(`/api/loans/${loan!.id}/photo`), { success: tr("Photo deleted"), onDone: () => void qc.invalidateQueries({ queryKey: ["loans"] }) });
  const askDelete = async () => {
    const text = loan!.shared
      ? tr("\"{0}\" is shared: the people who see it will lose it too. To keep it in the history, mark it as returned instead.", loan!.what)
      : tr("\"{0}\" and its photo are deleted, it does not stay in the history. To keep it, mark it as returned instead.", loan!.what);
    if (await confirm({ title: tr("Delete this loan?"), text, confirm: tr("Delete"), danger: true })) del.mutate();
  };
  const lent = f.dir === "lent";
  const title = loan ? loan.what : lent ? tr("I lent something") : tr("I borrowed something");
  const notes = (
    <Field label={tr("Notes")}>
      <textarea className="input min-h-[64px] w-full" value={f.notes} disabled={ro} maxLength={2000} onChange={(e) => set("notes", e.target.value)} placeholder={tr("Its state when it left, a phone number…")} />
    </Field>
  );
  return (
    <>
      <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><HandHelping size={16} />{title}</span>} footer={<>
        {loan?.mine && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={() => void askDelete()}>{tr("Delete")}</Button>}
        {loan?.mine && <Button icon={<Share2 size={14} />} onClick={() => setSharing(true)}>{tr("Share")}</Button>}
        <Button onClick={onClose}>{ro ? tr("Close") : tr("Cancel")}</Button>
        {!ro && <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={() => save.mutate()}>{loan ? tr("Save") : tr("Add")}</Button>}
      </>}>
        <div className="space-y-4 text-[13.5px]">
          {ro && <Notice>{tr("{0} shares this loan with you: you can see it, not change it.", loan!.owner)}</Notice>}
          {loan && !loan.mine && !ro && <Notice>{tr("{0} shares this loan with you: you can change it and mark it as returned.", loan.owner)}</Notice>}
          {!loan && (
            <div className="grid grid-cols-2 gap-2" role="radiogroup" aria-label={tr("Lent or borrowed")}>
              {(["lent", "borrowed"] as Dir[]).map((d) => (
                <button key={d} type="button" role="radio" aria-checked={f.dir === d} onClick={() => set("dir", d)}
                  className={cx("flex items-center justify-center gap-2 rounded-xl border px-3 py-2.5 font-medium transition", f.dir === d ? "border-accent bg-accent/10 text-accent" : "border-line hover:border-accent/50")}>
                  {d === "lent" ? <ArrowUpRight size={16} /> : <ArrowDownLeft size={16} />}{d === "lent" ? tr("I lent it") : tr("I borrowed it")}
                </button>
              ))}
            </div>
          )}
          <div className="flex gap-3">
            <div className="shrink-0">
              <button type="button" disabled={ro} onClick={() => pick.current?.click()} title={tr("Add a photo")} aria-label={tr("Add a photo")}
                className="flex h-24 w-24 items-center justify-center overflow-hidden rounded-xl border border-dashed border-line bg-panel-2 text-muted transition hover:border-accent/50 disabled:cursor-default">
                {preview ? <img src={preview} alt="" className="h-full w-full object-cover" /> : loan?.photo ? <img src={photoURL(loan, true)} alt="" className="h-full w-full object-cover" /> : <span className="flex flex-col items-center gap-1 text-[11.5px]"><Camera size={20} />{tr("Photo")}</span>}
              </button>
              <input ref={pick} type="file" accept="image/*" className="hidden" onChange={(e) => setPhoto(e.target.files?.[0] ?? null)} />
              {loan?.photo && !photo && loan.canEdit && (
                <button type="button" className="mt-1 block w-24 text-center text-[12px] text-muted hover:text-danger" disabled={delPhoto.isPending} onClick={() => delPhoto.mutate()}>{tr("Remove the photo")}</button>
              )}
            </div>
            <div className="grid min-w-0 flex-1 gap-3 sm:grid-cols-2">
              <Field label={lent ? tr("What did you lend?") : tr("What did you borrow?")}>
                <Input autoFocus={!loan} value={f.what} disabled={ro} maxLength={120} placeholder={lent ? tr("The Little Prince") : tr("Ladder")} onChange={(e) => set("what", e.target.value)} />
              </Field>
              <Field label={lent ? tr("To whom?") : tr("From whom?")}>
                <Input value={f.person} disabled={ro} maxLength={80} list="loans-people" placeholder={tr("Paul, the neighbour")} onChange={(e) => set("person", e.target.value)} />
                <datalist id="loans-people">{people.map((p) => <option key={p} value={p} />)}</datalist>
              </Field>
              <Field label={tr("Kind")} className="sm:col-span-2">
                <Select value={f.kind} disabled={ro} onChange={(e) => set("kind", e.target.value)}>
                  {KINDS.map((k) => <option key={k.id} value={k.id}>{k.label}</option>)}
                </Select>
              </Field>
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-3">
            <Field label={lent ? tr("Lent on") : tr("Borrowed on")} hint={f.since > day ? <span className="text-danger">{tr("Not after today")}</span> : undefined}>
              <Input type="date" value={f.since} max={day} disabled={ro} onChange={(e) => set("since", e.target.value)} />
            </Field>
            <Field label={tr("Back by")} hint={badDue ? <span className="text-danger">{tr("Before the loan date")}</span> : due && f.preset !== "date" ? fmtDay(due) : undefined}>
              <Select value={f.preset} disabled={ro} onChange={(e) => setF((x) => ({ ...x, preset: e.target.value, due: e.target.value === "date" ? (x.due || due) : x.due }))}>
                <option value="none">{tr("No date")}</option>
                {DUE_PRESETS.map((p) => <option key={p.id} value={p.id}>{p.id === "1w" ? tr("In a week") : p.id === "2w" ? tr("In two weeks") : p.id === "1m" ? tr("In a month") : tr("In three months")}</option>)}
                <option value="date">{tr("On a date…")}</option>
              </Select>
              {f.preset === "date" && <Input className="mt-2" type="date" value={f.due} min={f.since} disabled={ro} aria-label={tr("Back by")} onChange={(e) => set("due", e.target.value)} />}
            </Field>
            <Field label={tr("Remind me")}>
              <Select value={String(f.remindDays)} disabled={ro || !due} onChange={(e) => set("remindDays", Number(e.target.value))}>
                <option value="0">{tr("On the day")}</option>
                <option value="1">{tr("The day before")}</option>
                <option value="3">{tr("Three days before")}</option>
                <option value="7">{tr("A week before")}</option>
                <option value="-1">{tr("No reminder")}</option>
              </Select>
            </Field>
          </div>
          {due && f.remindDays >= 0 && !ro && (
            <p className="text-muted text-[12.5px]">{lent
              ? tr("StrataOS reminds you (on your phone or by email) when it should come back, and again a week later if it is still out.")
              : tr("StrataOS reminds you (on your phone or by email) when you should give it back, and again a week later if you still have it.")}</p>
          )}
          {simple && !f.notes ? <Details label={tr("Notes")}>{notes}</Details> : notes}
          {loan?.returned && <Notice>{tr("Returned on {0}.", fmtDay(loan.returned))}{loan.returnNote ? " " + loan.returnNote : ""}</Notice>}
          <ErrorBox error={save.error ?? del.error ?? delPhoto.error} />
        </div>
      </Modal>
      {sharing && loan && <ShareModal loan={loan} onClose={() => setSharing(false)} />}
    </>
  );
}

function ReturnModal({ loan, day, onClose }: { loan: Loan; day: string; onClose: () => void }) {
  const qc = useQueryClient();
  const [date, setDate] = useState(day);
  const [note, setNote] = useState("");
  const save = useAction(() => api.post(`/api/loans/${loan.id}/return`, { date, note }), {
    success: tr("Moved to the history"),
    onDone: () => { void qc.invalidateQueries({ queryKey: ["loans"] }); onClose(); },
  });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Undo2 size={16} />{loan.dir === "lent" ? tr("\"{0}\" is back", loan.what) : tr("\"{0}\" given back", loan.what)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!date || date > day || date < loan.since} loading={save.isPending} onClick={() => save.mutate()}>{tr("Mark as returned")}</Button>
    </>}>
      <div className="space-y-4 text-[13.5px]">
        <p className="text-muted">{tr("It leaves the current loans and stays in the history.")}</p>
        <Field label={tr("Returned on")}><Input type="date" value={date} min={loan.since} max={day} onChange={(e) => setDate(e.target.value)} /></Field>
        <Field label={tr("In what state? (optional)")}><Input value={note} maxLength={300} placeholder={tr("As new, a torn page…")} onChange={(e) => setNote(e.target.value)} /></Field>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function ShareModal({ loan, onClose }: { loan: Loan; onClose: () => void }) {
  const qc = useQueryClient();
  const people = useQuery({ queryKey: ["loans-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/loans/people") });
  const [users, setUsers] = useState<string[]>(loan.share.users);
  const [groups, setGroups] = useState<string[]>(loan.share.groups);
  const [edit, setEdit] = useState(!!loan.share.edit);
  const save = useAction(() => api.put(`/api/loans/${loan.id}/share`, { users, groups, edit }), {
    success: tr("Sharing saved"),
    onDone: () => { void qc.invalidateQueries({ queryKey: ["loans"] }); onClose(); },
  });
  const toggle = (l: string[], set: (v: string[]) => void, x: string) => set(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", loan.what)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Choose who in the family can see this loan; they get its reminders too. Only you can delete it or change who sees it.")}</p>
          <Field label={tr("People")}>
            {people.data?.users.length ? (
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data.users.map((u) => <Checkbox key={u} checked={users.includes(u)} onChange={() => toggle(users, setUsers, u)} label={u} />)}</div>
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
              <option value="edit">{tr("See it, change it and mark it as returned")}</option>
            </Select>
          </Field>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const s = useQuery({ queryKey: ["loans-settings"], queryFn: () => api.get<LoansSettings>("/api/loans/settings") });
  const [f, setF] = useState<LoansSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/loans/settings", { off: f!.off, quotaMb: f!.quotaMb, fileMb: f!.fileMb }), {
    success: tr("Settings saved"),
    onDone: () => { void qc.invalidateQueries({ queryKey: ["ui"] }); onClose(); },
  });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Loans settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("App turned on")} hint={tr("Turned off, it leaves the menus of the users and sends no reminders; nothing is deleted.")} />
          <p className="text-muted">{trn(f.count, "{0} loan on this NAS.", "{0} loans on this NAS.", f.count)}</p>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Space per account (MB)")} hint={tr("Photos of the loans of each account (they are made smaller when sent).")}>
              <Input type="number" min={1} value={f.quotaMb} onChange={(e) => setF({ ...f, quotaMb: Number(e.target.value) })} />
            </Field>
            <Field label={tr("Largest photo sent (MB)")}>
              <Input type="number" min={1} max={200} value={f.fileMb} onChange={(e) => setF({ ...f, fileMb: Number(e.target.value) })} />
            </Field>
          </div>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Page ---------- */

function LoanCard({ l, day, onOpen, onReturn, onReopen, onAgain }: { l: Loan; day: string; onOpen: () => void; onReturn: () => void; onReopen: () => void; onAgain: () => void }) {
  const k = kindOf(l.kind);
  const out = !l.returned;
  const days = daysBetween(l.since, out ? day : l.returned);
  return (
    <div className="card flex gap-3 p-3">
      <button type="button" onClick={onOpen} className="flex h-20 w-20 shrink-0 items-center justify-center overflow-hidden rounded-lg bg-panel-2" aria-label={l.what}>
        {l.photo ? <img src={photoURL(l, true)} alt="" loading="lazy" className="h-full w-full object-cover" /> : <ImageIcon size={22} className="text-muted" />}
      </button>
      <div className="min-w-0 flex-1 space-y-1">
        <button type="button" onClick={onOpen} className="flex w-full items-start gap-2 text-left">
          <span className="mt-0.5 shrink-0 text-muted" title={k.label}>{k.icon}</span>
          <span className="min-w-0 flex-1 truncate font-medium hover:underline">{l.what}</span>
        </button>
        <div className="text-muted truncate text-[12.5px]">
          {l.dir === "lent" ? tr("Lent to {0}", l.person) : tr("Borrowed from {0}", l.person)}
          {" · "}
          {out ? tr("since {0} ({1})", fmtShort(l.since), howLong(days)) : tr("for {0}", howLong(days))}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <DueBadge l={l} day={day} />
          {l.shared && l.mine && <span title={tr("Shared")}><Users size={13} className="text-muted" /></span>}
          {!l.mine && <Badge tone="accent">{l.owner}</Badge>}
          <span className="flex-1" />
          {l.canEdit && out && <Button size="sm" icon={<Undo2 size={13} />} onClick={onReturn}>{l.dir === "lent" ? tr("It is back") : tr("Given back")}</Button>}
          {l.canEdit && !out && <IconButton title={tr("Not returned after all")} onClick={onReopen}><RotateCcw size={14} /></IconButton>}
          {!out && <IconButton title={l.dir === "lent" ? tr("Lend it again") : tr("Borrow it again")} onClick={onAgain}><Plus size={14} /></IconButton>}
        </div>
        {!out && l.returnNote && <div className="text-muted truncate text-[12px]">{l.returnNote}</div>}
      </div>
    </div>
  );
}

type View = "lent" | "borrowed" | "history";

export default function LoansPage({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const simple = simpleMode(ui);
  const qc = useQueryClient();
  const { toast } = useUI();
  const list = useQuery({ queryKey: ["loans"], queryFn: () => api.get<LoanList>("/api/loans") });
  const [search, setSearch] = useState("");
  const [view, setView] = useState<View>("lent");
  const [open, setOpen] = useState<{ id: string | null; dir: Dir; copy?: Loan } | null>(null);
  const [returning, setReturning] = useState<Loan | null>(null);
  const [settings, setSettings] = useState(false);
  const admin = me.role === "admin";

  const loans = useMemo(() => list.data?.loans ?? [], [list.data]);
  const day = list.data?.today ?? localToday();
  const lent = loans.filter((l) => !l.returned && l.dir === "lent");
  const borrowed = loans.filter((l) => !l.returned && l.dir === "borrowed");
  const history = loans.filter((l) => !!l.returned);
  const late = loans.filter((l) => loanState(l, day) === "late");
  const shown = (view === "lent" ? lent : view === "borrowed" ? borrowed : history).filter((l) => matches(search, l.what, l.person, l.notes, l.returnNote));
  const current = open?.id ? loans.find((x) => x.id === open.id) ?? null : null;
  // Opened from the global search.
  useItemIntent("loans", (id) => setOpen({ id, dir: loans.find((l) => l.id === id)?.dir ?? "lent" }));
  const reopen = async (l: Loan) => {
    try {
      await api.post(`/api/loans/${l.id}/reopen`, {});
      toast(tr("Back in the current loans"));
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
    void qc.invalidateQueries({ queryKey: ["loans"] });
  };
  const add = (dir: Dir) => setOpen({ id: null, dir });

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("Lent and borrowed")}
        subtitle={tr("Who has what: the books, tools and games you lent or borrowed, since when, and when they should come back.")}
        icon={<HandHelping size={20} />}
        actions={<>
          {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={16} /></IconButton>}
          <Button icon={<ArrowDownLeft size={15} />} onClick={() => add("borrowed")}>{tr("I borrowed something")}</Button>
          <Button variant="primary" icon={<ArrowUpRight size={15} />} onClick={() => add("lent")}>{tr("I lent something")}</Button>
        </>}
      />
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !loans.length ? (
        <Empty icon={<HandHelping />} title={tr("Nothing lent or borrowed yet")}
          text={tr("Note here the book lent to a friend or the drill borrowed from the neighbour, with a photo and the date it should come back: StrataOS reminds you, and nobody has to remember who has what. Money is not tracked here.")}
          action={<Button variant="primary" icon={<ArrowUpRight size={15} />} onClick={() => add("lent")}>{tr("I lent something")}</Button>} />
      ) : (
        <>
          <div className="grid gap-3 sm:grid-cols-3">
            <Stat label={tr("Lent out")} value={lent.length} icon={<ArrowUpRight size={16} />} />
            <Stat label={tr("Borrowed")} value={borrowed.length} icon={<ArrowDownLeft size={16} />} />
            <Stat label={tr("Late")} value={late.length} icon={<AlarmClock size={16} />} tone={late.length ? "danger" : "ok"} />
          </div>
          {late.length > 0 && (
            <Notice tone="warn">
              <div className="font-medium">{trn(late.length, "A loan is late: time to ask for it, or to give it back.", "{0} loans are late: time to ask for them, or to give them back.", late.length)}</div>
              <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1">
                {late.map((l) => <button key={l.id} type="button" className="text-accent hover:underline" onClick={() => setOpen({ id: l.id, dir: l.dir })}>{l.what} ({l.person})</button>)}
              </div>
            </Notice>
          )}
          <div className="relative">
            <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
            <Input className="pl-9" value={search} placeholder={tr("Search a thing or a person…")} aria-label={tr("Search")} onChange={(e) => setSearch(e.target.value)} />
          </div>
          <Tabs<View> value={view} onChange={setView} tabs={[
            { id: "lent", label: <span className="inline-flex items-center gap-1.5"><ArrowUpRight size={14} />{tr("Lent")} <span className="text-muted">{lent.length}</span></span> },
            { id: "borrowed", label: <span className="inline-flex items-center gap-1.5"><ArrowDownLeft size={14} />{tr("Borrowed")} <span className="text-muted">{borrowed.length}</span></span> },
            { id: "history", label: <span className="inline-flex items-center gap-1.5"><History size={14} />{tr("History")} <span className="text-muted">{history.length}</span></span> },
          ]} />
          {!shown.length ? (
            search ? <Empty icon={<Search />} title={tr("No loan matches")} /> : view === "history"
              ? <Empty icon={<History />} title={tr("Nothing returned yet")} text={tr("When something comes back, press \"It is back\": it moves here, with the dates.")} />
              : view === "lent"
                ? <Empty icon={<ArrowUpRight />} title={tr("Nothing lent at the moment")} action={<Button icon={<Plus size={15} />} onClick={() => add("lent")}>{tr("I lent something")}</Button>} />
                : <Empty icon={<ArrowDownLeft />} title={tr("Nothing borrowed at the moment")} action={<Button icon={<Plus size={15} />} onClick={() => add("borrowed")}>{tr("I borrowed something")}</Button>} />
          ) : (
            <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
              {shown.map((l) => (
                <LoanCard key={l.id} l={l} day={day} onOpen={() => setOpen({ id: l.id, dir: l.dir })} onReturn={() => setReturning(l)}
                  onReopen={() => void reopen(l)} onAgain={() => setOpen({ id: null, dir: l.dir, copy: l })} />
              ))}
            </div>
          )}
          {list.data && list.data.space.used > 0 && (
            <p className={cx("text-[12px]", list.data.space.used > list.data.space.limit * 0.9 ? "text-warn" : "text-muted")}>
              {tr("Photos: {0} of {1}", bytes(list.data.space.used), bytes(list.data.space.limit))}
            </p>
          )}
        </>
      )}
      {open && (open.id === null || current) && (
        <LoanModal key={open.id ?? "new-" + open.dir + (open.copy?.id ?? "")} loan={open.id ? current : null} dir={open.dir} copy={open.copy} day={day}
          people={list.data?.people ?? []} simple={simple} onClose={() => setOpen(null)} />
      )}
      {returning && <ReturnModal loan={returning} day={day} onClose={() => setReturning(null)} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}
