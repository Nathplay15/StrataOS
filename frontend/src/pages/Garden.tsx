// The Plants and garden app (api/h_garden.go): the family's house and
// garden plants with their photo, when to water, feed and repot them (with a
// reminder the day it is due), a vegetable garden calendar month by month
// (built-in data, lib/garden.ts) and a journal of the garden.
import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  BookOpen, CalendarDays, Camera, Check, ChevronLeft, ChevronRight, Droplets, FlaskConical, Image as ImageIcon, Leaf, Plus, Search, Settings, Share2, Shovel, Sprout, Star, Trash2, Undo2, Users,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { bytes, cx } from "../lib/format";
import { lang, locale, srv, tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import {
  CARES, dueState, dueText, everyText, FEED_EVERY, inMonth, PRESETS, REPOT_EVERY, TASKS, taskLabel, todayISO, VEGGIES, WATER_EVERY, type Care, type Task, type Veggie,
} from "../lib/garden";
import { Badge, Button, Checkbox, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";

interface GPhoto { id: string; type: string; size: number; added: string; by: string }
interface GShare { users: string[]; groups: string[]; edit?: boolean }
interface GCare { every: number; last: string; lastBy: string; next: string; history: string[] }

interface Plant {
  id: string; name: string; kind: string; place: string; notes: string;
  water: GCare; feed: GCare; repot: GCare; noRemind: boolean;
  photos: GPhoto[]; cover: string; owner: string; mine: boolean; shared: boolean; canEdit: boolean; share: GShare;
  due: Care[]; rev: number; updated: string; updatedBy: string;
}

interface Entry {
  id: string; date: string; text: string; plant: string; plantName: string; photos: GPhoto[];
  owner: string; mine: boolean; canDelete: boolean; share: GShare; updated: string;
}

interface GardenData {
  plants: Plant[]; places: string[]; today: string;
  prefs: { veggies: string[]; noRemind: boolean };
  space: { used: number; limit: number };
}

interface GardenSettings { off: boolean; quotaMb: number; photoMb: number; plants: number; entries: number }

type Of = "plants" | "journal";

const photoURL = (of: Of, id: string, pid: string, thumb = false) => `/api/garden/${of}/${id}/photos/${pid}${thumb ? "?thumb=1" : ""}`;

/** Sends a photo (raw body, like the file uploads). */
async function uploadPhoto(of: Of, id: string, f: File): Promise<GPhoto> {
  const res = await fetch(`/api/garden/${of}/${id}/photos`, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as GPhoto;
}

const fmtDay = (d: string) => (d ? new Date(d + "T12:00:00").toLocaleDateString(locale, { day: "numeric", month: "long", year: "numeric" }) : "");
const monthName = (m: number) => new Date(2026, m - 1, 15).toLocaleDateString(locale, { month: "long" });
const cap = (s: string) => s.charAt(0).toLocaleUpperCase(locale) + s.slice(1);

const CARE_ICON: Record<Care, typeof Droplets> = { water: Droplets, feed: FlaskConical, repot: Shovel };

function careName(c: Care): string {
  switch (c) {
    case "water": return tr("Watering");
    case "feed": return tr("Fertiliser");
    case "repot": return tr("Repotting");
  }
}

function doneLabel(c: Care): string {
  switch (c) {
    case "water": return tr("Watered");
    case "feed": return tr("Fed");
    case "repot": return tr("Repotted");
  }
}

const TASK_TONE: Record<Task, string> = {
  sowIndoors: "bg-sky-500/15 text-sky-700 dark:text-sky-300",
  sow: "bg-lime-500/15 text-lime-700 dark:text-lime-300",
  plant: "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300",
  harvest: "bg-orange-500/15 text-orange-700 dark:text-orange-300",
};
const TASK_BAR: Record<Task, string> = { sowIndoors: "bg-sky-500", sow: "bg-lime-500", plant: "bg-emerald-500", harvest: "bg-orange-500" };

/* ---------- Photos ---------- */

function Thumb({ of, id, photo, className }: { of: Of; id: string; photo: string; className?: string }) {
  return (
    <div className={cx("flex shrink-0 items-center justify-center overflow-hidden rounded-lg bg-panel-2", className)}>
      {photo ? <img src={photoURL(of, id, photo, true)} alt="" loading="lazy" className="h-full w-full object-cover" /> : <Leaf size={20} className="text-muted" />}
    </div>
  );
}

function Photos({ of, id, photos, canEdit, max, cover, onCover, noAdd }: { of: Of; id: string; photos: GPhoto[]; canEdit: boolean; max: number; cover?: boolean; onCover?: (pid: string) => void; noAdd?: boolean }) {
  const qc = useQueryClient();
  const { toast, confirm } = useUI();
  const input = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const send = async (list: FileList | null) => {
    if (!list?.length) return;
    setBusy(true);
    try {
      for (const f of Array.from(list).slice(0, Math.max(0, max - photos.length))) await uploadPhoto(of, id, f);
    } catch (e) {
      toast(srv((e as Error).message), "error");
    } finally {
      setBusy(false);
      if (input.current) input.current.value = "";
      void qc.invalidateQueries({ queryKey: ["garden"] });
      void qc.invalidateQueries({ queryKey: ["garden-journal"] });
    }
  };
  const remove = async (p: GPhoto) => {
    if (!(await confirm({ title: tr("Delete this photo?"), text: tr("It cannot be brought back."), confirm: tr("Delete"), danger: true }))) return;
    try {
      await api.del(`/api/garden/${of}/${id}/photos/${p.id}`);
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
    void qc.invalidateQueries({ queryKey: ["garden"] });
    void qc.invalidateQueries({ queryKey: ["garden-journal"] });
  };
  if (!photos.length && (!canEdit || noAdd)) return null;
  return (
    <div className="flex flex-wrap gap-2">
      {photos.map((p, i) => (
        <div key={p.id} className="group relative h-20 w-20">
          <a href={photoURL(of, id, p.id)} target="_blank" rel="noopener noreferrer">
            <img src={photoURL(of, id, p.id, true)} alt="" loading="lazy" className="h-20 w-20 rounded-lg object-cover" />
          </a>
          {canEdit && (
            <div className="absolute right-0.5 top-0.5 flex gap-0.5 opacity-100 sm:opacity-0 sm:group-hover:opacity-100">
              {cover && i > 0 && onCover && <IconButton title={tr("Show this photo first")} className="h-6 w-6 bg-panel/85" onClick={() => onCover(p.id)}><Star size={12} /></IconButton>}
              <IconButton title={tr("Delete")} className="h-6 w-6 bg-panel/85" onClick={() => void remove(p)}><Trash2 size={12} /></IconButton>
            </div>
          )}
        </div>
      ))}
      {canEdit && !noAdd && photos.length < max && (
        <>
          <input ref={input} type="file" multiple accept="image/jpeg,image/png,image/webp,image/gif" className="hidden" onChange={(e) => void send(e.target.files)} />
          <button type="button" disabled={busy} onClick={() => input.current?.click()}
            className="flex h-20 w-20 flex-col items-center justify-center gap-1 rounded-lg border border-dashed border-line text-[11.5px] text-muted transition hover:border-accent/50 hover:text-fg disabled:opacity-50">
            {busy ? <Spinner /> : <Camera size={18} />}
            {tr("Add a photo")}
          </button>
        </>
      )}
    </div>
  );
}

/* ---------- Sharing ---------- */

function ShareModal({ title, share, url, edit, onClose }: { title: string; share: GShare; url: string; edit: boolean; onClose: () => void }) {
  const people = useQuery({ queryKey: ["garden-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/garden/people") });
  const [users, setUsers] = useState<string[]>(share.users);
  const [groups, setGroups] = useState<string[]>(share.groups);
  const [canEdit, setCanEdit] = useState(edit ? share.edit !== false : false);
  const save = useAction(() => api.put(url, { users, groups, edit: canEdit }), { success: tr("Sharing saved"), onDone: onClose });
  const toggle = (l: string[], set: (v: string[]) => void, x: string) => set(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", title)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{edit
            ? tr("Choose who in the family sees this plant. If they look after it too, they can say when they water it, add photos and change it. Only you can delete it.")
            : tr("Choose who in the family can read this journal entry.")}</p>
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
          {edit && (
            <Field label={tr("They can")}>
              <Select value={canEdit ? "edit" : "read"} disabled={none} onChange={(e) => setCanEdit(e.target.value === "edit")}>
                <option value="edit">{tr("See it and look after it too")}</option>
                <option value="read">{tr("See it only")}</option>
              </Select>
            </Field>
          )}
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Plant ---------- */

interface Form {
  name: string; kind: string; place: string; notes: string; noRemind: boolean;
  waterEvery: number; waterLast: string; feedEvery: number; feedLast: string; repotEvery: number; repotLast: string;
}

function formOf(p: Plant | null, today: string): Form {
  return {
    name: p?.name ?? "", kind: p?.kind ?? "", place: p?.place ?? "", notes: p?.notes ?? "", noRemind: p?.noRemind ?? false,
    waterEvery: p?.water.every ?? 7, waterLast: p?.water.last ?? today, feedEvery: p?.feed.every ?? 0, feedLast: p?.feed.last ?? "",
    repotEvery: p?.repot.every ?? 0, repotLast: p?.repot.last ?? "",
  };
}

function EverySelect({ care, value, options, disabled, onChange }: { care: Care; value: number; options: number[]; disabled: boolean; onChange: (n: number) => void }) {
  const all = [...new Set([0, ...options, value])].sort((a, b) => a - b);
  return (
    <Select value={String(value)} disabled={disabled} aria-label={careName(care)} onChange={(e) => onChange(Number(e.target.value))}>
      {all.map((n) => <option key={n} value={n}>{everyText(care, n)}</option>)}
    </Select>
  );
}

function PlantJournal({ plant }: { plant: Plant }) {
  const j = useQuery({ queryKey: ["garden-journal", plant.id], queryFn: () => api.get<{ entries: Entry[] }>(`/api/garden/journal?plant=${plant.id}`) });
  const [text, setText] = useState("");
  const add = useAction(() => api.post("/api/garden/journal", { text, plant: plant.id, date: todayISO() }), { success: tr("Added to the journal"), onDone: () => setText("") });
  return (
    <div className="space-y-2">
      <div className="flex gap-2">
        <Input value={text} maxLength={5000} placeholder={tr("New leaf, first flowers, pruned…")} aria-label={tr("Journal of this plant")} onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => { if (e.key === "Enter" && text.trim()) add.mutate(); }} />
        <Button icon={<Plus size={14} />} disabled={!text.trim()} loading={add.isPending} onClick={() => add.mutate()}>{tr("Add")}</Button>
      </div>
      {j.data?.entries.length ? (
        <ul className="space-y-1.5 text-[13px]">
          {j.data.entries.slice(0, 20).map((e) => (
            <li key={e.id} className="flex gap-2">
              <span className="shrink-0 text-muted tabular-nums">{new Date(e.date + "T12:00:00").toLocaleDateString(locale, { day: "numeric", month: "short" })}</span>
              <span className="min-w-0 flex-1 whitespace-pre-wrap break-words">{e.text}{!e.mine && <span className="text-muted"> — {e.owner}</span>}</span>
              {e.photos.length > 0 && <ImageIcon size={13} className="mt-0.5 shrink-0 text-muted" />}
            </li>
          ))}
        </ul>
      ) : <p className="text-muted text-[12.5px]">{tr("Nothing written about this plant yet.")}</p>}
    </div>
  );
}

function PlantModal({ plant, places, today, simple, onClose, onCreated }: { plant: Plant | null; places: string[]; today: string; simple: boolean; onClose: () => void; onCreated: (p: Plant) => void }) {
  const { confirm } = useUI();
  const [f, setF] = useState<Form>(() => formOf(plant, today));
  const [sharing, setSharing] = useState(false);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((x) => ({ ...x, [k]: v }));
  const ro = !!plant && !plant.canEdit;
  const body = () => ({
    name: f.name, kind: f.kind, place: f.place, notes: f.notes, noRemind: f.noRemind,
    waterEvery: f.waterEvery, waterLast: f.waterLast, feedEvery: f.feedEvery, feedLast: f.feedLast, repotEvery: f.repotEvery, repotLast: f.repotLast,
  });
  const save = useAction(() => (plant ? api.put<Plant>(`/api/garden/plants/${plant.id}`, { ...body(), rev: plant.rev }) : api.post<Plant>("/api/garden/plants", body())), {
    success: plant ? tr("Plant saved") : tr("Plant added: now add a photo"),
    onDone: (p) => (plant ? onClose() : onCreated(p)),
  });
  const del = useAction(() => api.del(`/api/garden/plants/${plant!.id}`), { success: tr("Plant deleted"), onDone: onClose });
  const cover = useAction((pid: string) => api.put(`/api/garden/plants/${plant!.id}/cover`, { photo: pid }));
  const askDelete = async () => {
    const text = plant!.shared
      ? tr("\"{0}\" is shared: the people who see it will lose it too. Its photos are deleted with it; the journal keeps what was written.", plant!.name)
      : tr("\"{0}\" and its photos are deleted. The journal keeps what was written. This cannot be undone.", plant!.name);
    if (await confirm({ title: tr("Delete this plant?"), text, confirm: tr("Delete"), danger: true })) del.mutate();
  };
  const preset = (i: number) => {
    const p = PRESETS[i];
    if (!p) return;
    setF((x) => ({ ...x, kind: x.kind || p.name, waterEvery: p.water, feedEvery: p.feed, feedLast: p.feed ? x.feedLast || today : "", repotEvery: p.repot, repotLast: p.repot ? x.repotLast || today : "" }));
  };
  const careRow = (c: Care, every: number, last: string, options: number[], setEvery: (n: number) => void, setLast: (s: string) => void) => {
    const Icon = CARE_ICON[c];
    const info = plant?.[c];
    return (
      <div className="grid items-end gap-2 sm:grid-cols-[1fr_1fr]">
        <Field label={careName(c)}>
          <div className="flex items-center gap-2"><Icon size={15} className="shrink-0 text-muted" /><EverySelect care={c} value={every} options={options} disabled={ro} onChange={setEvery} /></div>
        </Field>
        {every > 0 && (
          <Field label={tr("Last time")} hint={info?.lastBy && info.last === last ? tr("by {0}", info.lastBy) : undefined}>
            <Input type="date" value={last} max={today} disabled={ro} onChange={(e) => setLast(e.target.value)} />
          </Field>
        )}
      </div>
    );
  };
  const valid = f.name.trim() !== "";
  const advanced = (
    <div className="space-y-3">
      {careRow("feed", f.feedEvery, f.feedLast, FEED_EVERY, (n) => set("feedEvery", n), (s) => set("feedLast", s))}
      {careRow("repot", f.repotEvery, f.repotLast, REPOT_EVERY, (n) => set("repotEvery", n), (s) => set("repotLast", s))}
    </div>
  );
  return (
    <>
      <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><Sprout size={16} />{plant ? plant.name : tr("Add a plant")}</span>} footer={<>
        {plant?.mine && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={() => void askDelete()}>{tr("Delete")}</Button>}
        {plant?.mine && <Button icon={<Share2 size={14} />} onClick={() => setSharing(true)}>{tr("Share")}</Button>}
        <Button onClick={onClose}>{ro ? tr("Close") : tr("Cancel")}</Button>
        {!ro && <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={() => save.mutate()}>{plant ? tr("Save") : tr("Add")}</Button>}
      </>}>
        <div className="space-y-4 text-[13.5px]">
          {ro && <Notice>{tr("{0} shares this plant with you: you can see it, not look after it.", plant!.owner)}</Notice>}
          {plant && !plant.mine && !ro && <Notice>{tr("{0} shares this plant with you: you look after it too.", plant.owner)}</Notice>}
          {plant && <Photos of="plants" id={plant.id} photos={plant.photos} canEdit={plant.canEdit} max={8} cover onCover={(pid) => cover.mutate(pid)} />}
          {!plant && (
            <Field label={tr("Start from")} hint={tr("Fills in the usual care; you can change it.")}>
              <Select defaultValue="" onChange={(e) => preset(Number(e.target.value))}>
                <option value="" disabled>{tr("Choose a kind of plant…")}</option>
                {PRESETS.map((p, i) => <option key={p.name} value={i}>{p.name}</option>)}
              </Select>
            </Field>
          )}
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Name")}>
              <Input autoFocus={!plant} value={f.name} disabled={ro} maxLength={100} placeholder={tr("The big monstera")} onChange={(e) => set("name", e.target.value)} />
            </Field>
            <Field label={tr("Place")}>
              <Input value={f.place} disabled={ro} maxLength={100} list="garden-places" placeholder={tr("Living room, balcony, vegetable garden…")} onChange={(e) => set("place", e.target.value)} />
              <datalist id="garden-places">{places.map((p) => <option key={p} value={p} />)}</datalist>
            </Field>
            <Field label={tr("Kind of plant")} className="sm:col-span-2">
              <Input value={f.kind} disabled={ro} maxLength={100} placeholder={tr("Monstera, basil, rose bush…")} onChange={(e) => set("kind", e.target.value)} />
            </Field>
          </div>
          <div className="space-y-3 rounded-xl border border-line p-3">
            {careRow("water", f.waterEvery, f.waterLast, WATER_EVERY, (n) => set("waterEvery", n), (s) => set("waterLast", s))}
            {simple && !(f.feedEvery || f.repotEvery) ? <Details label={tr("Fertiliser and repotting")}>{advanced}</Details> : advanced}
            <Switch checked={!f.noRemind} disabled={ro} onChange={(v) => set("noRemind", !v)} label={tr("Remind me")}
              hint={tr("On the day, a notification on the phones and browsers where notifications are turned on.")} />
          </div>
          <Field label={tr("Notes")}>
            <textarea className="input min-h-[70px] w-full" value={f.notes} disabled={ro} maxLength={4000} onChange={(e) => set("notes", e.target.value)} placeholder={tr("Likes light but no direct sun; water with rain water…")} />
          </Field>
          {plant ? (
            <div className="rounded-xl border border-line p-3">
              <div className="mb-2 flex items-center gap-2 font-medium"><BookOpen size={15} className="text-muted" />{tr("Journal of this plant")}</div>
              <PlantJournal plant={plant} />
            </div>
          ) : <p className="text-muted text-[12.5px]">{tr("Once the plant is added, you can add its photos and write in its journal.")}</p>}
          <ErrorBox error={save.error ?? del.error} />
        </div>
      </Modal>
      {sharing && plant && <ShareModal title={plant.name} share={plant.share} url={`/api/garden/plants/${plant.id}/share`} edit onClose={() => setSharing(false)} />}
    </>
  );
}

/* ---------- Today ---------- */

function CareButton({ plant, care, today }: { plant: Plant; care: Care; today: string }) {
  const qc = useQueryClient();
  const { toast } = useUI();
  const [done, setDone] = useState(false);
  const [busy, setBusy] = useState(false);
  const Icon = CARE_ICON[care];
  const send = async (undo: boolean) => {
    setBusy(true);
    try {
      await api.post(`/api/garden/plants/${plant.id}/done`, { care, undo, date: undo ? "" : today });
      setDone(!undo);
      void qc.invalidateQueries({ queryKey: ["garden"] });
    } catch (e) {
      toast(srv((e as Error).message), "error");
    } finally {
      setBusy(false);
    }
  };
  if (done) {
    return (
      <span className="inline-flex items-center gap-1.5 text-[12.5px] text-ok">
        <Check size={14} />{doneLabel(care)}
        <button type="button" className="ml-1 inline-flex items-center gap-1 text-muted hover:text-fg" disabled={busy} onClick={() => void send(true)}><Undo2 size={12} />{tr("Undo")}</button>
      </span>
    );
  }
  return <Button size="sm" icon={<Icon size={14} />} loading={busy} onClick={() => void send(false)}>{doneLabel(care)}</Button>;
}

function TodayTab({ data, onOpen, onCalendar }: { data: GardenData; onOpen: (id: string) => void; onCalendar: () => void }) {
  const today = data.today || todayISO();
  const todo = data.plants.filter((p) => p.canEdit && p.due.length);
  const soon = data.plants.filter((p) => p.canEdit && !p.due.length && CARES.some((c) => dueState(p[c].next, today) === "soon"));
  // The rows stay while the page is open (a care just recorded shows "done").
  const [rows, setRows] = useState<{ id: string; cares: Care[] }[]>([]);
  useEffect(() => {
    setRows((old) => {
      const out = old.filter((r) => data.plants.some((p) => p.id === r.id));
      for (const p of todo) if (!out.some((r) => r.id === p.id)) out.push({ id: p.id, cares: p.due });
      return out;
    });
  }, [data]);
  const month = Number(today.slice(5, 7));
  const mine = VEGGIES.filter((v) => data.prefs.veggies.includes(v.id));
  const list = mine.length ? mine : VEGGIES;
  return (
    <div className="space-y-5">
      <section className="space-y-2">
        <h2 className="text-[14px] font-semibold">{tr("To do today")}</h2>
        {!rows.length ? (
          <div className="card flex items-center gap-3 p-4 text-[13.5px]"><Check size={18} className="text-ok" />{tr("Nothing to do today: every plant is fine.")}</div>
        ) : (
          <div className="grid gap-2 md:grid-cols-2">
            {rows.map((r) => {
              const p = data.plants.find((x) => x.id === r.id);
              if (!p) return null;
              return (
                <div key={r.id} className="card flex min-w-0 items-center gap-3 p-3">
                  <button type="button" className="shrink-0" onClick={() => onOpen(p.id)} aria-label={p.name}><Thumb of="plants" id={p.id} photo={p.cover} className="h-14 w-14" /></button>
                  <div className="min-w-0 flex-1 space-y-1.5">
                    <button type="button" className="block max-w-full truncate text-left font-medium hover:underline" onClick={() => onOpen(p.id)}>{p.name}</button>
                    <div className="text-muted truncate text-[12px]">{[p.place, ...r.cares.map((c) => tr("{0}: {1}", careName(c), dueText(p[c].next, today) || tr("Done")))].filter(Boolean).join(" · ")}</div>
                    <div className="flex flex-wrap gap-2">{r.cares.map((c) => <CareButton key={c} plant={p} care={c} today={today} />)}</div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
        {soon.length > 0 && (
          <p className="text-muted text-[12.5px]">
            {tr("Soon:")}{" "}
            {soon.map((p, i) => (
              <span key={p.id}>{i > 0 && ", "}<button type="button" className="text-accent hover:underline" onClick={() => onOpen(p.id)}>{p.name}</button></span>
            ))}
          </p>
        )}
      </section>
      <section className="space-y-2">
        <div className="flex items-center gap-2">
          <h2 className="flex-1 text-[14px] font-semibold">{tr("In the vegetable garden in {0}", monthName(month))}</h2>
          <Button size="sm" icon={<CalendarDays size={14} />} onClick={onCalendar}>{tr("Calendar")}</Button>
        </div>
        <div className="card space-y-2 p-3">
          {TASKS.map((t) => {
            const vs = inMonth(month, t, list);
            if (!vs.length) return null;
            return (
              <div key={t} className="flex flex-wrap items-baseline gap-1.5 text-[13px]">
                <span className="w-40 shrink-0 font-medium">{taskLabel(t)}</span>
                {vs.map((v) => <span key={v.id} className={cx("rounded-full px-2 py-0.5 text-[12px]", TASK_TONE[t])}>{v.name}</span>)}
              </div>
            );
          })}
          {TASKS.every((t) => !inMonth(month, t, list).length) && <p className="text-muted text-[13px]">{tr("A quiet month: plan next season and look after your tools.")}</p>}
          {!mine.length && <p className="text-muted text-[12px]">{tr("Choose the vegetables you grow in the calendar to see only them.")}</p>}
        </div>
      </section>
    </div>
  );
}

/* ---------- Plants ---------- */

function PlantCard({ p, today, onOpen }: { p: Plant; today: string; onOpen: () => void }) {
  const st = dueState(p.water.next, today);
  return (
    <button type="button" onClick={onOpen} className="card flex w-full min-w-0 gap-3 p-3 text-left transition hover:border-accent/50">
      <Thumb of="plants" id={p.id} photo={p.cover} className="h-20 w-20" />
      <div className="min-w-0 flex-1 space-y-1">
        <div className="truncate font-medium">{p.name}</div>
        <div className="text-muted truncate text-[12.5px]">{p.kind || " "}</div>
        <div className="flex flex-wrap items-center gap-1.5">
          {p.water.every > 0 && (
            <Badge tone={st === "late" ? "danger" : st === "today" ? "warn" : "neutral"}><Droplets size={11} className="mr-1 inline" />{dueText(p.water.next, today)}</Badge>
          )}
          {p.due.filter((c) => c !== "water").map((c) => <Badge key={c} tone="warn">{careName(c)}</Badge>)}
          {p.shared && p.mine && <span title={tr("Shared")}><Users size={13} className="text-muted" /></span>}
          {!p.mine && <Badge tone="accent">{p.owner}</Badge>}
        </div>
      </div>
    </button>
  );
}

function PlantsTab({ data, onOpen, onAdd }: { data: GardenData; onOpen: (id: string) => void; onAdd: () => void }) {
  const [search, setSearch] = useState("");
  const [place, setPlace] = useState("*");
  const fold = (s: string) => s.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "");
  const words = fold(search).split(/\s+/).filter(Boolean);
  const shown = data.plants.filter((p) => (place === "*" || fold(p.place) === fold(place)) && words.every((w) => fold([p.name, p.kind, p.place, p.notes].join(" ")).includes(w)));
  const groups = new Map<string, Plant[]>();
  for (const p of shown) groups.set(p.place, [...(groups.get(p.place) ?? []), p]);
  if (!data.plants.length) {
    return <Empty icon={<Sprout />} title={tr("No plant yet")} text={tr("Add your house plants, the balcony pots and the vegetable garden beds: StrataOS tells you when to water them.")}
      action={<Button variant="primary" icon={<Plus size={15} />} onClick={onAdd}>{tr("Add a plant")}</Button>} />;
  }
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-[200px] flex-1">
          <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
          <Input className="pl-9" value={search} placeholder={tr("Search a plant")} aria-label={tr("Search")} onChange={(e) => setSearch(e.target.value)} />
        </div>
        {data.places.length > 1 && (
          <Select className="w-auto" value={place} aria-label={tr("Place")} onChange={(e) => setPlace(e.target.value)}>
            <option value="*">{tr("Every place")}</option>
            {data.places.map((p) => <option key={p} value={p}>{p}</option>)}
          </Select>
        )}
      </div>
      {!shown.length ? <Empty icon={<Search />} title={tr("No plant matches")} /> : [...groups.entries()].map(([pl, list]) => (
        <section key={pl} className="space-y-2">
          <h2 className="flex items-baseline gap-2 text-[14px] font-semibold">{pl || tr("No place")}<span className="text-muted text-[12px] font-normal">{list.length}</span></h2>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">{list.map((p) => <PlantCard key={p.id} p={p} today={data.today} onOpen={() => onOpen(p.id)} />)}</div>
        </section>
      ))}
    </div>
  );
}

/* ---------- Calendar ---------- */

function YearRow({ v }: { v: Veggie }) {
  return (
    <tr className="border-t border-line">
      <td className="sticky left-0 bg-panel py-1.5 pr-3 font-medium whitespace-nowrap">{v.name}</td>
      {Array.from({ length: 12 }, (_, i) => i + 1).map((m) => (
        <td key={m} className="px-0.5 py-1.5">
          <div className="flex h-5 flex-col gap-px">
            {TASKS.filter((t) => v[t].includes(m)).map((t) => <div key={t} className={cx("min-h-[3px] flex-1 rounded-sm", TASK_BAR[t])} title={`${taskLabel(t)} – ${monthName(m)}`} />)}
          </div>
        </td>
      ))}
    </tr>
  );
}

function CalendarTab({ data }: { data: GardenData }) {
  const [month, setMonth] = useState(Number((data.today || todayISO()).slice(5, 7)));
  const [choosing, setChoosing] = useState(false);
  const mine = VEGGIES.filter((v) => data.prefs.veggies.includes(v.id));
  const [onlyMine, setOnlyMine] = useState(mine.length > 0);
  const list = onlyMine && mine.length ? mine : VEGGIES;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <IconButton title={tr("Previous month")} onClick={() => setMonth((m) => ((m + 10) % 12) + 1)}><ChevronLeft size={16} /></IconButton>
        <span className="w-32 text-center text-[15px] font-semibold">{cap(monthName(month))}</span>
        <IconButton title={tr("Next month")} onClick={() => setMonth((m) => (m % 12) + 1)}><ChevronRight size={16} /></IconButton>
        <div className="flex-1" />
        {mine.length > 0 && <Switch checked={onlyMine} onChange={setOnlyMine} label={tr("Only my vegetables")} />}
        <Button size="sm" icon={<Sprout size={14} />} onClick={() => setChoosing(true)}>{tr("My vegetables")}</Button>
      </div>
      <div className="grid gap-3 md:grid-cols-2">
        {TASKS.map((t) => {
          const vs = inMonth(month, t, list);
          return (
            <div key={t} className="card space-y-2 p-3">
              <div className="flex items-center gap-2 text-[13.5px] font-semibold"><span className={cx("h-2.5 w-2.5 rounded-full", TASK_BAR[t])} />{taskLabel(t)}</div>
              {vs.length ? (
                <ul className="space-y-1.5 text-[13px]">
                  {vs.map((v) => (
                    <li key={v.id}><span className="font-medium">{v.name}</span>{t !== "harvest" && <span className="text-muted"> — {v.tip}</span>}</li>
                  ))}
                </ul>
              ) : <p className="text-muted text-[12.5px]">{tr("Nothing this month.")}</p>}
            </div>
          );
        })}
      </div>
      <p className="text-muted text-[12px]">{tr("Usual months for the northern half of France. In the south, count two to three weeks earlier; in the mountains, later. Under cover means indoors by a window or in a greenhouse.")}</p>
      <section className="space-y-2">
        <h2 className="text-[14px] font-semibold">{onlyMine && mine.length ? tr("The year of my vegetables") : tr("The year in the vegetable garden")}</h2>
        <div className="flex flex-wrap gap-3 text-[12px]">{TASKS.map((t) => <span key={t} className="flex items-center gap-1.5"><span className={cx("h-2.5 w-2.5 rounded-sm", TASK_BAR[t])} />{taskLabel(t)}</span>)}</div>
        <div className="card overflow-x-auto p-3">
          <table className="w-full min-w-[620px] text-[12.5px]">
            <thead>
              <tr>
                <th className="sticky left-0 bg-panel" />
                {Array.from({ length: 12 }, (_, i) => i + 1).map((m) => (
                  <th key={m} className={cx("px-0.5 pb-1 text-center font-medium", m === month ? "text-accent" : "text-muted")}>{monthName(m).slice(0, 3)}</th>
                ))}
              </tr>
            </thead>
            <tbody>{list.map((v) => <YearRow key={v.id} v={v} />)}</tbody>
          </table>
        </div>
      </section>
      {choosing && <VeggiesModal chosen={data.prefs.veggies} onClose={() => setChoosing(false)} onSaved={(n) => setOnlyMine(n > 0)} />}
    </div>
  );
}

function VeggiesModal({ chosen, onClose, onSaved }: { chosen: string[]; onClose: () => void; onSaved: (n: number) => void }) {
  const [sel, setSel] = useState<string[]>(chosen);
  const save = useAction(() => api.put("/api/garden/prefs", { veggies: sel }), { success: tr("Saved"), onDone: () => { onSaved(sel.length); onClose(); } });
  const sorted = useMemo(() => [...VEGGIES].sort((a, b) => a.name.localeCompare(b.name, locale)), []);
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><Sprout size={16} />{tr("The vegetables of my garden")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-3 text-[13.5px]">
        <p className="text-muted">{tr("Tick what you grow or would like to grow: the calendar and the page of the day then show only them.")}</p>
        <div className="grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-3">
          {sorted.map((v) => <Checkbox key={v.id} checked={sel.includes(v.id)} onChange={(on) => setSel((s) => (on ? [...s, v.id] : s.filter((x) => x !== v.id)))} label={v.name} />)}
        </div>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

/* ---------- Journal ---------- */

function EntryForm({ plants }: { plants: Plant[] }) {
  const qc = useQueryClient();
  const { toast } = useUI();
  const [text, setText] = useState("");
  const [date, setDate] = useState(todayISO());
  const [plant, setPlant] = useState("");
  const [files, setFiles] = useState<File[]>([]);
  const input = useRef<HTMLInputElement>(null);
  const add = useAction(async () => {
    const e = await api.post<Entry>("/api/garden/journal", { text, date, plant });
    for (const f of files.slice(0, 4)) {
      try {
        await uploadPhoto("journal", e.id, f);
      } catch (err) {
        toast(srv((err as Error).message), "error");
      }
    }
    return e;
  }, {
    success: tr("Added to the journal"),
    onDone: () => { setText(""); setFiles([]); if (input.current) input.current.value = ""; void qc.invalidateQueries({ queryKey: ["garden-journal"] }); },
  });
  return (
    <div className="card space-y-3 p-3">
      <textarea className="input min-h-[70px] w-full" value={text} maxLength={5000} aria-label={tr("New journal entry")} onChange={(e) => setText(e.target.value)}
        placeholder={tr("Sowed the radishes, first strawberries, the frost came back…")} />
      <div className="flex flex-wrap items-center gap-2">
        <Input type="date" className="w-auto" value={date} max={todayISO()} aria-label={tr("Date")} onChange={(e) => setDate(e.target.value)} />
        <Select className="w-auto max-w-[220px]" value={plant} aria-label={tr("About")} onChange={(e) => setPlant(e.target.value)}>
          <option value="">{tr("The garden in general")}</option>
          {plants.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </Select>
        <input ref={input} type="file" multiple accept="image/jpeg,image/png,image/webp,image/gif" className="hidden" onChange={(e) => setFiles(Array.from(e.target.files ?? []).slice(0, 4))} />
        <Button size="sm" icon={<Camera size={14} />} onClick={() => input.current?.click()}>{files.length ? trn(files.length, "{0} photo", "{0} photos") : tr("Photos")}</Button>
        <div className="flex-1" />
        <Button variant="primary" icon={<Plus size={14} />} disabled={!text.trim() && !files.length} loading={add.isPending} onClick={() => add.mutate()}>{tr("Add to the journal")}</Button>
      </div>
    </div>
  );
}

function EntryCard({ e, onPlant }: { e: Entry; onPlant: (id: string) => void }) {
  const qc = useQueryClient();
  const { confirm, toast } = useUI();
  const input = useRef<HTMLInputElement>(null);
  const addPhotos = async (list: FileList | null) => {
    for (const f of Array.from(list ?? []).slice(0, Math.max(0, 4 - e.photos.length))) {
      try {
        await uploadPhoto("journal", e.id, f);
      } catch (err) {
        toast(srv((err as Error).message), "error");
      }
    }
    if (input.current) input.current.value = "";
    void qc.invalidateQueries({ queryKey: ["garden-journal"] });
  };
  const [sharing, setSharing] = useState(false);
  const del = useAction(() => api.del(`/api/garden/journal/${e.id}`), { success: tr("Entry deleted") });
  const askDelete = async () => {
    if (await confirm({ title: tr("Delete this journal entry?"), text: tr("Its photos are deleted with it."), confirm: tr("Delete"), danger: true })) del.mutate();
  };
  const sharedGarden = !e.plant && e.mine && e.share.users.length + e.share.groups.length > 0;
  return (
    <article className="card space-y-2 p-3">
      <div className="flex flex-wrap items-center gap-2 text-[12.5px]">
        <span className="font-semibold">{fmtDay(e.date)}</span>
        {e.plant ? <button type="button" className="text-accent hover:underline" onClick={() => onPlant(e.plant)}>{e.plantName}</button> : <span className="text-muted">{tr("The garden")}</span>}
        {!e.mine && <Badge tone="accent">{e.owner}</Badge>}
        {sharedGarden && <span title={tr("Shared")}><Users size={13} className="text-muted" /></span>}
        <div className="flex-1" />
        {e.mine && e.photos.length < 4 && (
          <>
            <input ref={input} type="file" multiple accept="image/jpeg,image/png,image/webp,image/gif" className="hidden" onChange={(ev) => void addPhotos(ev.target.files)} />
            <IconButton title={tr("Add a photo")} onClick={() => input.current?.click()}><Camera size={14} /></IconButton>
          </>
        )}
        {e.mine && !e.plant && <IconButton title={tr("Share")} onClick={() => setSharing(true)}><Share2 size={14} /></IconButton>}
        {e.canDelete && <IconButton title={tr("Delete")} onClick={() => void askDelete()}><Trash2 size={14} /></IconButton>}
      </div>
      {e.text && <p className="whitespace-pre-wrap break-words text-[13.5px]">{e.text}</p>}
      <Photos of="journal" id={e.id} photos={e.photos} canEdit={e.mine} max={4} noAdd />
      {sharing && <ShareModal title={fmtDay(e.date)} share={e.share} url={`/api/garden/journal/${e.id}/share`} edit={false} onClose={() => setSharing(false)} />}
    </article>
  );
}

function JournalTab({ data, onPlant }: { data: GardenData; onPlant: (id: string) => void }) {
  const j = useQuery({ queryKey: ["garden-journal"], queryFn: () => api.get<{ entries: Entry[] }>("/api/garden/journal") });
  const [plant, setPlant] = useState("");
  const entries = (j.data?.entries ?? []).filter((e) => !plant || e.plant === plant);
  return (
    <div className="space-y-4">
      <EntryForm plants={data.plants} />
      {data.plants.length > 0 && (j.data?.entries.length ?? 0) > 0 && (
        <Select className="w-auto" value={plant} aria-label={tr("Plant")} onChange={(e) => setPlant(e.target.value)}>
          <option value="">{tr("Everything")}</option>
          {data.plants.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </Select>
      )}
      {j.isLoading ? <Spinner /> : j.error ? <ErrorBox error={j.error} /> : !entries.length ? (
        <Empty icon={<BookOpen />} title={tr("The journal is empty")} text={tr("Write down what you sow, plant and harvest, with a photo: next year you will know what worked.")} />
      ) : (
        <div className="space-y-3">{entries.map((e) => <EntryCard key={e.id} e={e} onPlant={onPlant} />)}</div>
      )}
    </div>
  );
}

/* ---------- Settings ---------- */

function SettingsModal({ data, onClose }: { data?: GardenData; onClose: () => void }) {
  const s = useQuery({ queryKey: ["garden-settings"], queryFn: () => api.get<GardenSettings>("/api/garden/settings") });
  const [f, setF] = useState<GardenSettings | null>(null);
  const [noRemind, setNoRemind] = useState(!!data?.prefs.noRemind);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(async () => {
    await api.put("/api/garden/settings", { off: f!.off, quotaMb: f!.quotaMb, photoMb: f!.photoMb });
    if (data) await api.put("/api/garden/prefs", { noRemind });
  }, { success: tr("Settings saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Plants and garden settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("App turned on")} hint={tr("Turned off, it leaves the menus of the users; nothing is deleted.")} />
          <p className="text-muted">{tr("{0} on this NAS, {1}.", trn(f.plants, "{0} plant", "{0} plants"), trn(f.entries, "{0} journal entry", "{0} journal entries"))}</p>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Space per account (MB)")} hint={tr("The photos of the plants and of the journal of each account.")}>
              <Input type="number" min={1} value={f.quotaMb} onChange={(e) => setF({ ...f, quotaMb: Number(e.target.value) })} />
            </Field>
            <Field label={tr("Largest photo (MB)")}>
              <Input type="number" min={1} max={200} value={f.photoMb} onChange={(e) => setF({ ...f, photoMb: Number(e.target.value) })} />
            </Field>
          </div>
          {data && <Switch checked={!noRemind} onChange={(v) => setNoRemind(!v)} label={tr("My reminders")} hint={tr("One notification a day at most, in the morning, with the plants to look after.")} />}
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function RemindersModal({ data, onClose }: { data: GardenData; onClose: () => void }) {
  const [noRemind, setNoRemind] = useState(data.prefs.noRemind);
  const save = useAction(() => api.put("/api/garden/prefs", { noRemind }), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Reminders")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-3 text-[13.5px]">
        <Switch checked={!noRemind} onChange={(v) => setNoRemind(!v)} label={tr("My reminders")} hint={tr("One notification a day at most, in the morning, with the plants to look after.")} />
        <p className="text-muted text-[12.5px]">{tr("Notifications arrive on the phones and browsers where they are turned on (your account menu, Notifications).")}</p>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

/* ---------- Page ---------- */

type View = "today" | "plants" | "calendar" | "journal";

export default function GardenPage({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const simple = simpleMode(ui);
  const admin = me.role === "admin";
  const q = useQuery({ queryKey: ["garden"], queryFn: () => api.get<GardenData>("/api/garden") });
  const [view, setView] = useState<View>("today");
  const [open, setOpen] = useState<string | "new" | null>(null);
  const [settings, setSettings] = useState(false);
  const data = q.data;
  const current = open && open !== "new" ? data?.plants.find((p) => p.id === open) ?? null : null;
  const late = data?.plants.filter((p) => p.canEdit && p.due.length).length ?? 0;

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("Plants and garden")}
        subtitle={tr("Your plants with their photo and when to water them, the vegetable garden calendar and the journal of the garden.")}
        icon={<Sprout size={20} />}
        actions={<>
          <IconButton title={admin ? tr("Settings") : tr("Reminders")} onClick={() => setSettings(true)}><Settings size={16} /></IconButton>
          <Button variant="primary" icon={<Plus size={15} />} onClick={() => setOpen("new")}>{tr("Add a plant")}</Button>
        </>}
      />
      {q.isLoading ? <Spinner /> : q.error || !data ? <ErrorBox error={q.error} /> : (
        <>
          <Tabs<View> value={view} onChange={setView} tabs={[
            { id: "today", label: late ? <span>{tr("Today")} <span className="ml-1 rounded-full bg-warn/20 px-1.5 text-[11px]">{late}</span></span> : tr("Today") },
            { id: "plants", label: tr("My plants") },
            { id: "calendar", label: tr("Vegetable garden") },
            { id: "journal", label: tr("Journal") },
          ]} />
          {view === "today" && (!data.plants.length ? (
            <Empty icon={<Sprout />} title={tr("Welcome to your garden")}
              text={tr("Add your plants with a photo and how often to water them: StrataOS reminds you on the day. The vegetable garden tab says what to sow, plant and harvest each month.")}
              action={<div className="flex flex-wrap justify-center gap-2">
                <Button variant="primary" icon={<Plus size={15} />} onClick={() => setOpen("new")}>{tr("Add a plant")}</Button>
                <Button icon={<CalendarDays size={15} />} onClick={() => setView("calendar")}>{tr("See the calendar")}</Button>
              </div>} />
          ) : <TodayTab data={data} onOpen={setOpen} onCalendar={() => setView("calendar")} />)}
          {view === "plants" && <PlantsTab data={data} onOpen={setOpen} onAdd={() => setOpen("new")} />}
          {view === "calendar" && <CalendarTab data={data} />}
          {view === "journal" && <JournalTab data={data} onPlant={setOpen} />}
          {data.space.used > 0 && (
            <p className={cx("text-[12px]", data.space.used > data.space.limit * 0.9 ? "text-warn" : "text-muted")}>
              {tr("Photos: {0} of {1}", bytes(data.space.used), bytes(data.space.limit))}
            </p>
          )}
        </>
      )}
      {open && data && (open === "new" || current) && (
        <PlantModal key={open} plant={open === "new" ? null : current} places={data.places} today={data.today || todayISO()} simple={simple}
          onClose={() => setOpen(null)} onCreated={(p) => setOpen(p.id)} />
      )}
      {settings && (admin ? <SettingsModal data={data} onClose={() => setSettings(false)} /> : data && <RemindersModal data={data} onClose={() => setSettings(false)} />)}
    </div>
  );
}
