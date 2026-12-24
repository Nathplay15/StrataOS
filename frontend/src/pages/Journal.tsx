// The Journal app ("Journal et souvenirs", api/h_journal.go): memories
// mixing a few words, a day, a place and photos of Photos, private or shared
// read only with people or groups. Three views — the timeline, "on this
// day" and the places (offline world map, then a list) — and a book to print
// or save as PDF. Texts are shown as text, never as HTML.
import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  BookHeart, CalendarHeart, ChevronLeft, ChevronRight, ImagePlus, List, LocateFixed, Lock, Map as MapIcon, MapPin, Pencil, Play, Plus, Printer, Search, Settings, Trash2, Users, X,
} from "lucide-react";
import { api, ApiError, q } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { cx } from "../lib/format";
import { locale, tr, trn } from "../lib/i18n";
import { LAND } from "../lib/worldMap";
import {
  dayDate, emptyInput, formatDay, formatMonth, groupByMonth, groupByPlace, inputOf, isoDay, mapFrame, myPhotoURL, photoPosition, photosDay, photoURL,
  type JournalEntry, type JournalInput, type JournalPhoto, type OnThisDay, type PlaceGroup, type Town,
} from "../lib/journal";
import { Badge, Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Spinner, Switch, Tabs, useUI } from "../components/ui";
import { useItemIntent } from "../lib/intent";

type View = "timeline" | "today" | "places";
type Who = "" | "mine" | "shared";

const countryName = (cc: string) => {
  try {
    return new Intl.DisplayNames([locale], { type: "region" }).of(cc) ?? cc;
  } catch {
    return cc;
  }
};
const townLabel = (t: Town) => [t.city, t.region, countryName(t.country)].filter(Boolean).join(", ");
const yearsAgo = (n: number) => (n === 1 ? tr("1 year ago") : tr("{0} years ago", n));

/** The editor's state: a new memory, or the change of one of mine. */
interface Editing { id?: string; input: JournalInput; known: JournalPhoto[]; missing?: number }

export default function JournalPage({ me }: { me: Me }) {
  const admin = me.role === "admin";
  const [view, setView] = useState<View>("timeline");
  const [search, setSearch] = useState("");
  const [who, setWho] = useState<Who>("");
  const [open, setOpen] = useState<string | null>(null);
  // Opened from the global search.
  useItemIntent("journal", setOpen);
  const [editing, setEditing] = useState<Editing | null>(null);
  const [book, setBook] = useState(false);
  const [settings, setSettings] = useState(false);

  const list = useQuery({
    queryKey: ["journal", search, who],
    queryFn: () => api.get<{ entries: JournalEntry[] }>(`/api/journal/entries${q({ q: search.trim(), who })}`),
    retry: (n, e) => !(e instanceof ApiError && e.status === 403) && n < 2,
  });
  const off = list.error instanceof ApiError && list.error.status === 403;

  const newEntry = (day = isoDay(new Date()), photos: string[] = []) => setEditing({ input: emptyInput(day, photos), known: [] });
  const edit = async (id: string) => {
    const e = await api.get<JournalEntry>(`/api/journal/entries/${id}`);
    setOpen(null);
    setEditing({ id, input: inputOf(e), known: e.photos, missing: e.missing });
  };

  const header = (
    <PageHeader title={tr("Journal")} subtitle={tr("Your memories: a few words, a place and photos, for you or the family")} icon={<BookHeart size={20} />}
      actions={!off && <>
        <Button icon={<Printer size={15} />} onClick={() => setBook(true)}>{tr("Book (PDF)")}</Button>
        {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={17} /></IconButton>}
        <Button variant="primary" icon={<Plus size={15} />} onClick={() => newEntry()}>{tr("New memory")}</Button>
      </>} />
  );

  if (off) {
    return (
      <div>
        {header}
        <Empty icon={<BookHeart size={28} />} title={tr("The Journal is turned off")} text={admin ? tr("Turn it on to let the accounts of the NAS write their memories.") : tr("An administrator turned the Journal off on this NAS.")}
          action={admin ? <Button variant="primary" onClick={() => setSettings(true)}>{tr("Settings")}</Button> : undefined} />
        {settings && <SettingsModal onClose={() => setSettings(false)} />}
      </div>
    );
  }

  return (
    <div>
      {header}
      <Tabs<View> value={view} onChange={setView} tabs={[
        { id: "timeline", label: <span className="inline-flex items-center gap-1.5"><List size={14} />{tr("Timeline")}</span> },
        { id: "today", label: <span className="inline-flex items-center gap-1.5"><CalendarHeart size={14} />{tr("On this day")}</span> },
        { id: "places", label: <span className="inline-flex items-center gap-1.5"><MapIcon size={14} />{tr("Places")}</span> },
      ]} />
      {view === "timeline" && <>
        <div className="mb-4 flex flex-wrap items-center gap-2">
          <div className="relative min-w-[200px] flex-1">
            <Search size={15} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
            <Input className="pl-9" placeholder={tr("Search the memories")} aria-label={tr("Search the memories")} value={search} onChange={(e) => setSearch(e.target.value)} />
          </div>
          <Tabs<Who> value={who} onChange={setWho} tabs={[{ id: "", label: tr("All") }, { id: "mine", label: tr("Mine") }, { id: "shared", label: tr("Shared with me") }]} />
        </div>
        {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : (
          <Timeline entries={list.data?.entries ?? []} onOpen={setOpen} empty={search || who ? undefined : <Button variant="primary" icon={<Plus size={15} />} onClick={() => newEntry()}>{tr("Write a first memory")}</Button>} />
        )}
      </>}
      {view === "today" && <OnThisDayView onOpen={setOpen} onWrite={(day, photos) => newEntry(day, photos)} />}
      {view === "places" && (list.isLoading ? <Spinner /> : <PlacesView entries={list.data?.entries ?? []} onOpen={setOpen} />)}

      {open && <EntryModal id={open} onClose={() => setOpen(null)} onEdit={edit} />}
      {editing && <Editor editing={editing} onClose={() => setEditing(null)} />}
      {book && <BookModal onClose={() => setBook(false)} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}

/* ---------- Timeline ---------- */

function Timeline({ entries, onOpen, empty }: { entries: JournalEntry[]; onOpen: (id: string) => void; empty?: React.ReactNode }) {
  const months = useMemo(() => groupByMonth(entries), [entries]);
  if (!entries.length) {
    return empty
      ? <Empty icon={<BookHeart size={28} />} title={tr("No memories yet")} text={tr("Write about a day you want to remember: a trip, a birthday, a first step. Add photos from Photos and the place.")} action={empty} />
      : <Empty icon={<Search size={28} />} title={tr("No memory found")} />;
  }
  return (
    <div className="space-y-6">
      {months.map((m) => (
        <section key={m.key}>
          <h2 className="sticky top-0 z-[1] mb-2 bg-bg/90 py-1 text-[13px] font-semibold text-muted backdrop-blur">{formatMonth(m.key, locale)}</h2>
          <div className="space-y-3 border-l-2 border-line pl-4">
            {m.entries.map((e) => <EntryCard key={e.id} e={e} onOpen={() => onOpen(e.id)} />)}
          </div>
        </section>
      ))}
    </div>
  );
}

function EntryCard({ e, onOpen, extra }: { e: JournalEntry; onOpen: () => void; extra?: React.ReactNode }) {
  return (
    <button onClick={onOpen} className="card block w-full p-4 text-left transition hover:border-accent/50">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] text-muted">
        <span className="font-medium text-fg">{formatDay(e.day, locale)}</span>
        {extra}
        {e.place.name && <span className="inline-flex items-center gap-1"><MapPin size={12} />{e.place.name}</span>}
        {!e.mine && <Badge tone="accent">{tr("By {0}", e.owner)}</Badge>}
        {e.mine && e.shared && <span className="inline-flex items-center gap-1"><Users size={12} />{tr("Shared")}</span>}
      </div>
      {e.title && <div className="mt-1 text-[15px] font-semibold">{e.title}</div>}
      {e.text && <p className="mt-1 line-clamp-3 whitespace-pre-line text-[13.5px] text-muted">{e.text}</p>}
      {e.photos.length > 0 && (
        <div className="mt-3 flex gap-2 overflow-hidden">
          {e.photos.slice(0, 4).map((p, i) => (
            <div key={p.path} className="relative h-20 w-20 shrink-0 overflow-hidden rounded-lg bg-panel-2 sm:h-24 sm:w-24">
              <img src={photoURL(e.id, p.path)} alt="" loading="lazy" className="h-full w-full object-cover" />
              {p.video && <Play size={16} className="absolute top-1 left-1 text-white drop-shadow" />}
              {i === 3 && e.photoCount > 4 && <span className="absolute inset-0 flex items-center justify-center bg-black/50 font-semibold text-white">+{e.photoCount - 4}</span>}
            </div>
          ))}
        </div>
      )}
    </button>
  );
}

/* ---------- One memory ---------- */

function EntryModal({ id, onClose, onEdit }: { id: string; onClose: () => void; onEdit: (id: string) => void }) {
  const { confirm } = useUI();
  const [photo, setPhoto] = useState<number | null>(null);
  const e = useQuery({ queryKey: ["journal-entry", id], queryFn: () => api.get<JournalEntry>(`/api/journal/entries/${id}`) });
  const del = useAction(() => api.del(`/api/journal/entries/${id}`), { success: tr("Memory deleted"), onDone: onClose });
  const d = e.data;
  const remove = async () => {
    if (await confirm({ title: tr("Delete this memory?"), text: tr("Its text is deleted. The photos stay in Photos."), confirm: tr("Delete"), danger: true })) del.mutate();
  };
  return (
    <Modal open onClose={onClose} wide title={d ? (d.title || formatDay(d.day, locale)) : tr("Memory")}
      footer={d?.mine ? <>
        <Button variant="danger" icon={<Trash2 size={15} />} loading={del.isPending} onClick={remove}>{tr("Delete")}</Button>
        <Button variant="primary" icon={<Pencil size={15} />} onClick={() => onEdit(id)}>{tr("Edit")}</Button>
      </> : undefined}>
      {e.isLoading ? <Spinner /> : e.error ? <ErrorBox error={e.error} /> : d && <>
        <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12.5px] text-muted">
          <span className="font-medium text-fg">{formatDay(d.day, locale)}</span>
          {d.place.name && <span className="inline-flex items-center gap-1"><MapPin size={13} />{d.place.name}</span>}
          {!d.mine && <span>{tr("By {0}", d.owner)}</span>}
          {d.mine && (d.shared
            ? <span className="inline-flex items-center gap-1"><Users size={13} />{tr("Shared with {0}", [...(d.share?.users ?? []), ...(d.share?.groups ?? []).map((g) => tr("group {0}", g))].join(", "))}</span>
            : <span className="inline-flex items-center gap-1"><Lock size={13} />{tr("Private")}</span>)}
        </div>
        {d.text && <div className="whitespace-pre-wrap break-words text-[14px] leading-relaxed">{d.text}</div>}
        {d.photos.length > 0 && (
          <div className="mt-4 grid grid-cols-[repeat(auto-fill,minmax(130px,1fr))] gap-2">
            {d.photos.map((p, i) => (
              <button key={p.path} onClick={() => setPhoto(i)} className="relative aspect-square overflow-hidden rounded-lg bg-panel-2" aria-label={tr("Open the photo")}>
                <img src={photoURL(d.id, p.path)} alt="" loading="lazy" className="h-full w-full object-cover" />
                {p.video && <Play size={18} className="absolute top-1.5 left-1.5 text-white drop-shadow" />}
              </button>
            ))}
          </div>
        )}
        {!!d.missing && <p className="mt-3 text-[12px] text-muted">{trn(d.missing, "1 photo can no longer be opened (moved, deleted or its folder closed).", "{0} photos can no longer be opened (moved, deleted or their folder closed).", d.missing)}</p>}
        {photo !== null && d.photos[photo] && <Lightbox entry={d} index={photo} onIndex={setPhoto} />}
      </>}
    </Modal>
  );
}

function Lightbox({ entry, index, onIndex }: { entry: JournalEntry; index: number; onIndex: (i: number | null) => void }) {
  const n = entry.photos.length;
  useEffect(() => {
    const h = (ev: KeyboardEvent) => {
      if (ev.key === "ArrowRight") onIndex((index + 1) % n);
      else if (ev.key === "ArrowLeft") onIndex((index - 1 + n) % n);
      else if (ev.key === "Escape") { ev.stopImmediatePropagation(); onIndex(null); }
    };
    window.addEventListener("keydown", h, true);
    return () => window.removeEventListener("keydown", h, true);
  }, [index, n, onIndex]);
  return (
    <div className="fixed inset-0 z-[9600] flex items-center justify-center bg-black/90" onClick={() => onIndex(null)}>
      <img src={photoURL(entry.id, entry.photos[index].path, "l")} alt="" className="max-h-[92vh] max-w-[94vw] object-contain" onClick={(ev) => ev.stopPropagation()} />
      <button className="absolute top-3 right-3 rounded-full bg-black/50 p-2 text-white" aria-label={tr("Close")} onClick={() => onIndex(null)}><X size={20} /></button>
      {n > 1 && <>
        <button className="absolute left-2 rounded-full bg-black/50 p-2 text-white" aria-label={tr("Previous")} onClick={(ev) => { ev.stopPropagation(); onIndex((index - 1 + n) % n); }}><ChevronLeft size={24} /></button>
        <button className="absolute right-2 rounded-full bg-black/50 p-2 text-white" aria-label={tr("Next")} onClick={(ev) => { ev.stopPropagation(); onIndex((index + 1) % n); }}><ChevronRight size={24} /></button>
      </>}
    </div>
  );
}

/* ---------- Editor ---------- */

function Editor({ editing, onClose }: { editing: Editing; onClose: () => void }) {
  const [f, setF] = useState<JournalInput>(editing.input);
  const [known, setKnown] = useState<Record<string, JournalPhoto>>(() => Object.fromEntries(editing.known.map((p) => [p.path, p])));
  const [picking, setPicking] = useState(false);
  const save = useAction(
    () => (editing.id ? api.put(`/api/journal/entries/${editing.id}`, f) : api.post("/api/journal/entries", f)),
    { success: editing.id ? tr("Memory saved") : tr("Memory added"), onDone: onClose },
  );
  const chosen = f.photos.map((p) => known[p] ?? { path: p });
  const pos = photoPosition(chosen);
  const fromPhotos = async () => {
    if (!pos) return;
    const towns = await api.get<Town[]>(`/api/journal/places${q({ lat: pos.lat, lon: pos.lon })}`).catch(() => [] as Town[]);
    setF((x) => ({ ...x, place: { name: towns[0]?.city ?? x.place.name ?? "", geo: true, lat: pos.lat, lon: pos.lon } }));
  };

  if (picking) {
    return (
      <PhotoPicker selected={f.photos} onCancel={() => setPicking(false)} onDone={(paths, items) => {
        setKnown((k) => ({ ...k, ...Object.fromEntries(items.map((p) => [p.path, p])) }));
        setF((x) => {
          const n = { ...x, photos: paths };
          // A new memory without a day of its own takes the day of its photos.
          if (!editing.id && x.day === isoDay(new Date())) {
            const d = photosDay(paths.map((p) => items.find((i) => i.path === p) ?? known[p] ?? { path: p }));
            if (d) n.day = d;
          }
          return n;
        });
        setPicking(false);
      }} />
    );
  }

  return (
    <Modal open onClose={onClose} wide title={editing.id ? tr("Edit the memory") : tr("New memory")}
      footer={<>
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
      </>}>
      <div className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-[1fr_180px]">
          <Field label={tr("Title")}><Input value={f.title} maxLength={200} placeholder={tr("e.g. First day at the beach")} onChange={(e) => setF({ ...f, title: e.target.value })} /></Field>
          <Field label={tr("Day")}><Input type="date" required value={f.day} onChange={(e) => setF({ ...f, day: e.target.value })} /></Field>
        </div>
        <Field label={tr("What happened?")}>
          <textarea className="input min-h-[160px] w-full" value={f.text} maxLength={100000} onChange={(e) => setF({ ...f, text: e.target.value })} placeholder={tr("A few words to remember this day…")} />
        </Field>
        <PlaceField value={f.place} onChange={(place) => setF({ ...f, place })} fromPhotos={pos ? fromPhotos : undefined} />
        <div>
          <div className="mb-1.5 flex items-center justify-between">
            <span className="text-[12.5px] font-medium text-muted">{trn(f.photos.length, "1 photo", "{0} photos", f.photos.length)}</span>
            <Button size="sm" icon={<ImagePlus size={14} />} onClick={() => setPicking(true)}>{tr("Choose in Photos")}</Button>
          </div>
          {f.photos.length > 0 && (
            <div className="flex flex-wrap gap-2">
              {f.photos.map((p) => (
                <div key={p} className="group relative h-20 w-20 overflow-hidden rounded-lg bg-panel-2">
                  <img src={myPhotoURL(p)} alt="" loading="lazy" className="h-full w-full object-cover" />
                  <button className="absolute top-1 right-1 rounded-full bg-black/60 p-0.5 text-white" aria-label={tr("Remove")} onClick={() => setF({ ...f, photos: f.photos.filter((x) => x !== p) })}><X size={13} /></button>
                </div>
              ))}
            </div>
          )}
          {!!editing.missing && <p className="mt-2 text-[12px] text-muted">{trn(editing.missing, "1 photo of this memory can no longer be opened: it will be taken out when you save.", "{0} photos of this memory can no longer be opened: they will be taken out when you save.", editing.missing)}</p>}
        </div>
        <ShareField value={f.share ?? { users: [], groups: [] }} onChange={(share) => setF({ ...f, share })} />
      </div>
    </Modal>
  );
}

function PlaceField({ value, onChange, fromPhotos }: { value: JournalInput["place"]; onChange: (p: JournalInput["place"]) => void; fromPhotos?: () => void }) {
  const [focus, setFocus] = useState(false);
  const name = value.name ?? "";
  const towns = useQuery({
    queryKey: ["journal-towns", name.trim()],
    queryFn: () => api.get<Town[]>(`/api/journal/places${q({ q: name.trim() })}`),
    enabled: focus && name.trim().length >= 2 && !value.geo,
    staleTime: 60_000,
  });
  return (
    <Field label={tr("Place")} hint={value.geo ? tr("Shown on the map of the places.") : tr("Type a town to place this memory on the map, or any name (\"Grandma's house\").")}>
      <div className="relative flex gap-2">
        <div className="relative flex-1">
          <MapPin size={15} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
          <Input className="pl-9" value={name} maxLength={120} placeholder={tr("e.g. Biarritz")} onFocus={() => setFocus(true)} onBlur={() => setTimeout(() => setFocus(false), 200)}
            onChange={(e) => onChange({ name: e.target.value })} />
          {focus && !value.geo && (towns.data?.length ?? 0) > 0 && (
            <div className="card card-raised absolute top-full right-0 left-0 z-10 mt-1 max-h-60 overflow-y-auto p-1" role="listbox">
              {towns.data!.map((t) => (
                <button key={t.id} role="option" aria-selected={false} className="block w-full rounded-md px-3 py-1.5 text-left text-[13px] hover:bg-panel-2" onMouseDown={(e) => e.preventDefault()}
                  onClick={() => { onChange({ name: t.city, geo: true, lat: t.lat, lon: t.lon }); setFocus(false); }}>
                  {townLabel(t)}
                </button>
              ))}
            </div>
          )}
        </div>
        {fromPhotos && <Button icon={<LocateFixed size={15} />} onClick={fromPhotos} title={tr("Use the place where the photos were taken")}>{tr("From the photos")}</Button>}
      </div>
    </Field>
  );
}

function ShareField({ value, onChange }: { value: { users: string[]; groups: string[] }; onChange: (v: { users: string[]; groups: string[] }) => void }) {
  const people = useQuery({ queryKey: ["journal-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/journal/people") });
  const shared = value.users.length + value.groups.length > 0;
  const [open, setOpen] = useState(shared);
  const toggle = (k: "users" | "groups", n: string, on: boolean) => onChange({ ...value, [k]: on ? [...value[k], n] : value[k].filter((x) => x !== n) });
  const nobody = people.data && !people.data.users.length && !people.data.groups.length;
  return (
    <div className="rounded-lg border border-line p-3">
      <Switch checked={open} onChange={(v) => { setOpen(v); if (!v) onChange({ users: [], groups: [] }); }}
        label={tr("Share with the family")} hint={open ? tr("They can read this memory and see its photos; only you can change it.") : tr("Private: only you can read it.")} />
      {open && (people.isLoading ? <Spinner /> : nobody ? <p className="mt-2 text-[12.5px] text-muted">{tr("There is no other account on this NAS yet.")}</p> : (
        <div className="mt-3 grid gap-3 sm:grid-cols-2">
          {!!people.data?.groups.length && <div>
            <div className="mb-1 text-[12px] font-medium text-muted">{tr("Groups")}</div>
            {people.data.groups.map((g) => <Checkbox key={g} checked={value.groups.includes(g)} onChange={(v) => toggle("groups", g, v)} label={g === "users" ? tr("Everyone (all accounts)") : g} />)}
          </div>}
          {!!people.data?.users.length && <div>
            <div className="mb-1 text-[12px] font-medium text-muted">{tr("People")}</div>
            {people.data.users.map((u) => <Checkbox key={u} checked={value.users.includes(u)} onChange={(v) => toggle("users", u, v)} label={u} />)}
          </div>}
        </div>
      ))}
    </div>
  );
}

/** Photos of the caller's Photos, to add to a memory. */
function PhotoPicker({ selected, onDone, onCancel }: { selected: string[]; onDone: (paths: string[], items: JournalPhoto[]) => void; onCancel: () => void }) {
  const [sel, setSel] = useState<string[]>(selected);
  const [search, setSearch] = useState("");
  const [limit, setLimit] = useState(120);
  const [seen, setSeen] = useState<Record<string, JournalPhoto>>({});
  const list = useQuery({
    queryKey: ["journal-pick", search, limit],
    queryFn: () => api.get<{ total: number; items: JournalPhoto[] }>(`/api/photos${q({ q: search.trim(), limit })}`),
    placeholderData: (prev) => prev,
  });
  useEffect(() => {
    if (list.data) setSeen((s) => ({ ...s, ...Object.fromEntries(list.data.items.map((i) => [i.path, i])) }));
  }, [list.data]);
  const toggle = (p: string) => setSel((s) => (s.includes(p) ? s.filter((x) => x !== p) : s.length >= 100 ? s : [...s, p]));
  return (
    <Modal open onClose={onCancel} wide="xl" title={tr("Choose photos")}
      footer={<>
        <Button onClick={onCancel}>{tr("Back")}</Button>
        <Button variant="primary" onClick={() => onDone(sel, sel.map((p) => seen[p] ?? { path: p }))}>{trn(sel.length, "Add 1 photo", "Add {0} photos", sel.length)}</Button>
      </>}>
      <div className="relative mb-3">
        <Search size={15} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
        <Input className="pl-9" placeholder={tr("Search by folder or file name (e.g. 2025, Holidays)")} aria-label={tr("Search the photos")} value={search} onChange={(e) => { setSearch(e.target.value); setLimit(120); }} />
      </div>
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !list.data?.items.length ? (
        <Empty icon={<ImagePlus size={26} />} title={tr("No photos")} text={tr("Only the photos of the folders you can open are shown.")} />
      ) : <>
        <div className="grid grid-cols-[repeat(auto-fill,minmax(110px,1fr))] gap-1.5">
          {list.data.items.map((p) => {
            const on = sel.includes(p.path);
            return (
              <button key={p.path} onClick={() => toggle(p.path)} aria-pressed={on} className={cx("relative aspect-square overflow-hidden rounded-lg bg-panel-2 outline-offset-2", on && "outline-3 outline-accent")}>
                <img src={myPhotoURL(p.path)} alt="" loading="lazy" className={cx("h-full w-full object-cover", on && "opacity-80")} />
                {p.video && <Play size={15} className="absolute top-1 left-1 text-white drop-shadow" />}
                {on && <span className="absolute top-1 right-1 flex h-5 w-5 items-center justify-center rounded-full bg-accent text-[11px] font-bold text-white">{sel.indexOf(p.path) + 1}</span>}
                {!!p.date && <span className="absolute right-0 bottom-0 left-0 bg-gradient-to-t from-black/60 px-1.5 py-0.5 text-[10.5px] text-white">{new Date(p.date * 1000).toLocaleDateString(locale)}</span>}
              </button>
            );
          })}
        </div>
        {list.data.total > list.data.items.length && <div className="mt-3 text-center"><Button loading={list.isFetching} onClick={() => setLimit((l) => Math.min(l + 240, 1000))} disabled={limit >= 1000}>{tr("Show more")}</Button></div>}
      </>}
    </Modal>
  );
}

/* ---------- On this day ---------- */

function OnThisDayView({ onOpen, onWrite }: { onOpen: (id: string) => void; onWrite: (day: string, photos: string[]) => void }) {
  const d = useQuery({ queryKey: ["journal-otd"], queryFn: () => api.get<OnThisDay>("/api/journal/onthisday") });
  if (d.isLoading) return <Spinner />;
  if (d.error) return <ErrorBox error={d.error} />;
  const data = d.data!;
  const years = [...new Set([...data.entries.map((e) => e.yearsAgo ?? 0), ...data.photos.map((p) => p.yearsAgo)])].sort((a, b) => a - b);
  if (!years.length) {
    return <Empty icon={<CalendarHeart size={28} />} title={tr("Nothing on this day yet")} text={tr("The memories and the photos of {0} in the past years will show here.", new Intl.DateTimeFormat(locale, { day: "numeric", month: "long" }).format(dayDate(data.today)))} />;
  }
  return (
    <div className="space-y-6">
      {years.map((y) => {
        const entries = data.entries.filter((e) => e.yearsAgo === y);
        const ph = data.photos.find((p) => p.yearsAgo === y);
        const day = entries[0]?.day ?? ph?.day ?? "";
        return (
          <section key={y}>
            <h2 className="mb-2 flex items-baseline gap-2"><span className="text-[16px] font-semibold">{yearsAgo(y)}</span><span className="text-[12.5px] text-muted">{day && formatDay(day, locale)}</span></h2>
            <div className="space-y-3">
              {entries.map((e) => <EntryCard key={e.id} e={e} onOpen={() => onOpen(e.id)} />)}
              {ph && (
                <div className="card p-4">
                  <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                    <span className="text-[13px] text-muted">{trn(ph.count, "1 photo taken that day", "{0} photos taken that day", ph.count)}</span>
                    <Button size="sm" icon={<Pencil size={14} />} onClick={() => onWrite(ph.day, ph.items.slice(0, 12))}>{tr("Write a memory of this day")}</Button>
                  </div>
                  <div className="flex gap-2 overflow-x-auto">
                    {ph.items.slice(0, 12).map((p) => <img key={p} src={myPhotoURL(p)} alt="" loading="lazy" className="h-24 w-24 shrink-0 rounded-lg object-cover" />)}
                  </div>
                </div>
              )}
            </div>
          </section>
        );
      })}
    </div>
  );
}

/* ---------- Places ---------- */

function PlacesView({ entries, onOpen }: { entries: JournalEntry[]; onOpen: (id: string) => void }) {
  const groups = useMemo(() => groupByPlace(entries), [entries]);
  const [sel, setSel] = useState<PlaceGroup | null>(null);
  const onMap = groups.filter((g) => g.geo);
  const frame = mapFrame(onMap);
  const max = Math.max(1, ...onMap.map((g) => g.entries.length));
  if (!groups.length) {
    return <Empty icon={<MapPin size={28} />} title={tr("No places yet")} text={tr("Give your memories a place: they gather here, on a map that works without the Internet.")} />;
  }
  const r = frame[2] / 120;
  return (
    <div>
      {onMap.length > 0 && (
        <div className="mb-4 overflow-hidden rounded-xl border border-line bg-[#cfe3f3] dark:bg-[#0f2233]">
          <svg viewBox={frame.join(" ")} className="block h-auto max-h-[60vh] w-full" role="img" aria-label={tr("Map of the memories")}>
            <path d={LAND} className="fill-[#f4f1e8] stroke-[#b9b3a2] dark:fill-[#2a3340] dark:stroke-[#3d4a5c]" strokeWidth={frame[2] / 1200} />
            {onMap.map((g) => (
              <circle key={g.key} cx={g.lon + 180} cy={90 - g.lat} r={r * (1 + Math.sqrt(g.entries.length / max))} strokeWidth={r / 4}
                className={cx("cursor-pointer stroke-white", sel?.key === g.key ? "fill-accent" : "fill-accent/70")} onClick={() => setSel(g)}>
                <title>{g.name || tr("Place without a name")} ({g.entries.length})</title>
              </circle>
            ))}
          </svg>
        </div>
      )}
      {sel ? (
        <div>
          <div className="mb-3 flex items-center gap-2">
            <Button size="sm" icon={<ChevronLeft size={14} />} onClick={() => setSel(null)}>{tr("All places")}</Button>
            <span className="font-semibold">{sel.name || tr("Place without a name")}</span>
          </div>
          <div className="space-y-3">{sel.entries.map((e) => <EntryCard key={e.id} e={e} onOpen={() => onOpen(e.id)} />)}</div>
        </div>
      ) : (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(200px,1fr))] gap-3">
          {groups.map((g) => {
            const cover = g.entries.find((e) => e.photos.length);
            return (
              <button key={g.key} onClick={() => setSel(g)} className="card overflow-hidden text-left transition hover:border-accent/50">
                <div className="aspect-[4/3] bg-panel-2">{cover && <img src={photoURL(cover.id, cover.photos[0].path)} alt="" loading="lazy" className="h-full w-full object-cover" />}</div>
                <div className="p-3">
                  <div className="flex items-center gap-1 truncate font-medium text-[13.5px]"><MapPin size={13} className="shrink-0 text-accent" />{g.name || tr("Place without a name")}</div>
                  <div className="text-[12px] text-muted">{trn(g.entries.length, "1 memory", "{0} memories", g.entries.length)}</div>
                </div>
              </button>
            );
          })}
        </div>
      )}
      <p className="mt-4 text-[11.5px] text-muted">{tr("Towns: GeoNames (CC BY 4.0). Map: Natural Earth.")}</p>
    </div>
  );
}

/* ---------- Book ---------- */

/** Prints the memories as a book (the browser saves it as PDF) from a
 *  hidden frame. Every text goes in as text (textContent), never as HTML. */
function printBook(title: string, sub: string, entries: JournalEntry[], withPhotos: boolean) {
  const f = document.createElement("iframe");
  f.style.cssText = "position:fixed;width:0;height:0;border:0;right:0;bottom:0";
  document.body.appendChild(f);
  const d = f.contentDocument!;
  d.open();
  d.write("<!doctype html><html><head><meta charset=\"utf-8\"></head><body></body></html>");
  d.close();
  d.title = title;
  const style = d.createElement("style");
  style.textContent = `@page{margin:1.6cm}body{font:12pt/1.55 Georgia,"Noto Serif",serif;color:#1a1a1a;margin:0}
.cover{height:85vh;display:flex;flex-direction:column;justify-content:center;align-items:center;text-align:center;break-after:page}
.cover h1{font-size:30pt;margin:0 0 8pt}.cover p{color:#666;margin:0}
article{break-inside:avoid-page;margin:0 0 22pt}.date{font:600 10pt system-ui,sans-serif;color:#8a6d3b;text-transform:uppercase;letter-spacing:.05em}
h2{font-size:17pt;margin:2pt 0 4pt}.meta{font:10pt system-ui,sans-serif;color:#777;margin-bottom:6pt}.text{white-space:pre-wrap}
.photos{display:grid;grid-template-columns:1fr 1fr;gap:6pt;margin-top:8pt}.photos img{width:100%;max-height:9cm;object-fit:cover;border-radius:3pt;break-inside:avoid}
.photos.one{grid-template-columns:1fr}.photos.one img{max-height:13cm;object-fit:contain}`;
  d.head.appendChild(style);
  const el = (tag: string, cls?: string, text?: string) => {
    const e = d.createElement(tag);
    if (cls) e.className = cls;
    if (text) e.textContent = text;
    return e;
  };
  const cover = el("section", "cover");
  cover.append(el("h1", undefined, title), el("p", undefined, sub));
  d.body.appendChild(cover);
  // Oldest first, like a book.
  for (const e of [...entries].reverse()) {
    const a = el("article");
    a.append(el("div", "date", formatDay(e.day, locale)));
    if (e.title) a.append(el("h2", undefined, e.title));
    const meta = [e.place.name, e.mine ? "" : tr("By {0}", e.owner)].filter(Boolean).join(" · ");
    if (meta) a.append(el("div", "meta", meta));
    if (e.text) a.append(el("div", "text", e.text));
    if (withPhotos && e.photos.length) {
      const g = el("div", e.photos.length === 1 ? "photos one" : "photos");
      for (const p of e.photos.filter((x) => !x.video).slice(0, 12)) {
        const img = d.createElement("img");
        img.src = photoURL(e.id, p.path, "l");
        img.alt = "";
        g.append(img);
      }
      a.append(g);
    }
    d.body.appendChild(a);
  }
  const w = f.contentWindow!;
  const imgs = Array.from(d.images);
  Promise.all(imgs.map((i) => (i.complete ? null : new Promise((r) => { i.onload = i.onerror = r; })))).then(() => {
    w.focus();
    w.print();
    setTimeout(() => f.remove(), 60_000);
  });
}

function BookModal({ onClose }: { onClose: () => void }) {
  const year = new Date().getFullYear();
  const [from, setFrom] = useState(`${year}-01-01`);
  const [to, setTo] = useState(isoDay(new Date()));
  const [mine, setMine] = useState(true);
  const [withPhotos, setWithPhotos] = useState(true);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<unknown>(null);
  const make = async () => {
    setBusy(true);
    setErr(null);
    try {
      const r = await api.get<{ entries: JournalEntry[] }>(`/api/journal/entries${q({ from, to, who: mine ? "mine" : "", full: 1 })}`);
      if (!r.entries.length) {
        setErr(new Error(tr("No memory in this period.")));
        return;
      }
      const sub = `${formatDay(from, locale, false)} – ${formatDay(to, locale, false)}`;
      printBook(tr("Our memories"), sub, r.entries, withPhotos);
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal open onClose={onClose} title={tr("Make a book")}
      footer={<>
        <Button onClick={onClose}>{tr("Close")}</Button>
        <Button variant="primary" icon={<Printer size={15} />} loading={busy} onClick={make} disabled={!from || !to || from > to}>{tr("Make the book")}</Button>
      </>}>
      <p className="mb-4 text-[13px] text-muted">{tr("Your memories of a period, one after the other with their photos. In the print window, choose \"Save as PDF\" to keep it as a file, or print it.")}</p>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("From")}><Input type="date" value={from} onChange={(e) => setFrom(e.target.value)} /></Field>
        <Field label={tr("To")}><Input type="date" value={to} onChange={(e) => setTo(e.target.value)} /></Field>
      </div>
      <div className="mt-3 space-y-2">
        <Checkbox checked={!mine} onChange={(v) => setMine(!v)} label={tr("Also the memories shared with me")} />
        <Checkbox checked={withPhotos} onChange={setWithPhotos} label={tr("With the photos")} />
      </div>
      {!!err && <div className="mt-3"><ErrorBox error={err} /></div>}
    </Modal>
  );
}

/* ---------- Settings (administrators) ---------- */

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["journal-settings"], queryFn: () => api.get<{ off: boolean; count: number }>("/api/journal/settings") });
  const put = useAction((off: boolean) => api.put("/api/journal/settings", { off }), { success: tr("Saved") });
  return (
    <Modal open onClose={onClose} title={tr("Journal settings")}>
      {s.isLoading ? <Spinner /> : s.error ? <ErrorBox error={s.error} /> : (
        <div className="space-y-3">
          <Switch checked={!s.data!.off} disabled={put.isPending} onChange={(v) => put.mutate(!v)} label={tr("Journal turned on")}
            hint={tr("Off: the Journal leaves the menus of every account and its memories cannot be opened (they are kept).")} />
          <p className="text-[12.5px] text-muted">{trn(s.data!.count, "1 memory on this NAS.", "{0} memories on this NAS.", s.data!.count)} {tr("The memories are part of the configuration backup when it is encrypted.")}</p>
        </div>
      )}
    </Modal>
  );
}
