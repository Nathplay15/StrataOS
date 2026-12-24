// The Home library app (api/h_library.go): the family's books, comics,
// board games, films, music and video games, where each is kept and who
// has it at the moment. A book is added by scanning its barcode with the
// phone (the browser reads it, or the NAS reads a photo of it) and its
// details found on Open Library; lending one makes a loan of the Loans app.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlarmClock, ArrowUpRight, BookImage, BookOpen, Camera, Dices, Disc3, Download, Film, Gamepad2, Keyboard, Library as LibraryIcon, MapPin, Package, Plus, ScanBarcode, Search, Settings, Share2, Trash2, Undo2, Users,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { bytes, cx } from "../lib/format";
import { lang, locale, srv, tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { daysBetween, dueFrom, today as localToday, DUE_PRESETS } from "../lib/loans";
import { filterItems, findByCode, isISBN, normalizeCode, showCode, toCSV } from "../lib/library";
import { Badge, Button, Checkbox, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, useUI } from "../components/ui";
import { useItemIntent } from "../lib/intent";

interface ItemLoan { id: string; visible: boolean; person?: string; since?: string; due?: string; daysLeft?: number; canReturn: boolean; owner?: string }

interface Item {
  id: string;
  kind: string;
  title: string;
  creators: string;
  publisher: string;
  year: number;
  series: string;
  volume: string;
  code: string;
  shelf: string;
  notes: string;
  owner: string;
  mine: boolean;
  shared: boolean;
  canEdit: boolean;
  share: Share;
  cover: string;
  loan: ItemLoan | null;
  rev: number;
  created: string;
  updated: string;
  updatedBy: string;
  coverError?: string;
}

interface Share { users: string[]; groups: string[]; edit?: boolean }
interface ItemList { items: Item[]; shelves: string[]; today: string; lookup: boolean; loans: boolean; space: { used: number; limit: number } }
interface Found { found: boolean; code: string; kind?: string; title?: string; creators?: string; publisher?: string; year?: number; series?: string; coverId?: number }
interface LibrarySettings { off: boolean; lookup: boolean; quotaMb: number; fileMb: number; count: number }

const KINDS: { id: string; label: string; plural: string; icon: ReactNode }[] = [
  { id: "book", label: tr("Book"), plural: tr("Books"), icon: <BookOpen size={14} /> },
  { id: "comic", label: tr("Comic or manga"), plural: tr("Comics"), icon: <BookImage size={14} /> },
  { id: "boardgame", label: tr("Board game"), plural: tr("Board games"), icon: <Dices size={14} /> },
  { id: "film", label: tr("Film or series"), plural: tr("Films"), icon: <Film size={14} /> },
  { id: "music", label: tr("Music"), plural: tr("Music"), icon: <Disc3 size={14} /> },
  { id: "videogame", label: tr("Video game"), plural: tr("Video games"), icon: <Gamepad2 size={14} /> },
  { id: "other", label: tr("Other"), plural: tr("Other"), icon: <Package size={14} /> },
];
const kindOf = (id: string) => KINDS.find((k) => k.id === id) ?? KINDS[KINDS.length - 1];

const coverURL = (it: Item, thumb = false) => `/api/library/${it.id}/cover?v=${it.cover}${thumb ? "&thumb=1" : ""}`;
const fmtShort = (d: string) => (d ? new Date(d + "T12:00:00").toLocaleDateString(locale, { day: "numeric", month: "short" }) : "");

/** Sends a picture as the raw body (like the file uploads). */
async function sendPicture<T>(path: string, f: Blob): Promise<T> {
  const res = await fetch(path, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as T;
}

/* ---------- Barcode scanner ---------- */

// The browser's barcode reader (Chrome on Android…); not in TypeScript's DOM yet.
interface Detected { rawValue: string }
interface BarcodeDetectorLike { detect(src: HTMLVideoElement): Promise<Detected[]> }
type DetectorCtor = new (o: { formats: string[] }) => BarcodeDetectorLike;
const Detector = (globalThis as { BarcodeDetector?: DetectorCtor }).BarcodeDetector;
const liveScan = !!Detector && !!navigator.mediaDevices?.getUserMedia;

/** Reads a barcode: live with the camera when the browser can, else from a
 *  photo the NAS reads, or typed by hand. */
function Scanner({ onCode, onClose }: { onCode: (code: string) => void; onClose: () => void }) {
  const video = useRef<HTMLVideoElement>(null);
  const photo = useRef<HTMLInputElement>(null);
  const [mode, setMode] = useState<"live" | "photo">(liveScan ? "live" : "photo");
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const done = useRef(false);
  const report = useRef(onCode);
  report.current = onCode;

  useEffect(() => {
    if (mode !== "live" || !Detector) return;
    let stream: MediaStream | null = null;
    let timer = 0;
    let stop = false;
    const det = new Detector({ formats: ["ean_13", "ean_8", "upc_a"] });
    const tick = async () => {
      if (stop || !video.current) return;
      try {
        const found = await det.detect(video.current);
        for (const f of found) {
          const c = normalizeCode(f.rawValue);
          if (c && !done.current) {
            done.current = true;
            navigator.vibrate?.(60);
            report.current(c);
            return;
          }
        }
      } catch { /* the next frame */ }
      timer = window.setTimeout(() => void tick(), 200);
    };
    navigator.mediaDevices.getUserMedia({ video: { facingMode: "environment", width: { ideal: 1280 } }, audio: false }).then((s) => {
      if (stop) {
        s.getTracks().forEach((t) => t.stop());
        return;
      }
      stream = s;
      if (video.current) {
        video.current.srcObject = s;
        void video.current.play().then(() => void tick()).catch(() => void tick());
      }
    }).catch(() => {
      setErr(tr("The camera cannot be used here (refused, or the page is not opened in https). Take a photo instead, or type the number."));
      setMode("photo");
    });
    return () => {
      stop = true;
      window.clearTimeout(timer);
      stream?.getTracks().forEach((t) => t.stop());
    };
  }, [mode]);

  const readPhoto = async (f: File | undefined) => {
    if (!f) return;
    setBusy(true);
    setErr("");
    try {
      const r = await sendPicture<{ code: string }>("/api/library/scan", f);
      onCode(r.code);
    } catch (e) {
      setErr(srv((e as Error).message));
    } finally {
      setBusy(false);
      if (photo.current) photo.current.value = "";
    }
  };
  const code = normalizeCode(typed);
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><ScanBarcode size={16} />{tr("Scan a barcode")}</span>} footer={<Button onClick={onClose}>{tr("Cancel")}</Button>}>
      <div className="space-y-4 text-[13.5px]">
        {mode === "live" ? (
          <>
            <div className="relative overflow-hidden rounded-xl bg-black">
              <video ref={video} playsInline muted className="aspect-[4/3] w-full object-cover" />
              <div className="pointer-events-none absolute inset-x-8 top-1/2 h-0.5 -translate-y-1/2 bg-red-500/80 shadow-[0_0_8px_rgba(239,68,68,0.9)]" />
            </div>
            <p className="text-muted">{tr("Point the camera at the barcode on the back of the book or the box: it is read by itself.")}</p>
          </>
        ) : (
          <>
            <p className="text-muted">{tr("Take a clear photo of the barcode, close and straight on: the NAS reads it.")}</p>
            <Button variant="primary" className="w-full justify-center" icon={<Camera size={15} />} loading={busy} onClick={() => photo.current?.click()}>{tr("Take a photo of the barcode")}</Button>
            <input ref={photo} type="file" accept="image/*" capture="environment" className="hidden" onChange={(e) => void readPhoto(e.target.files?.[0])} />
          </>
        )}
        {err && <Notice tone="warn">{err}</Notice>}
        <Field label={tr("Or type the number under the barcode (ISBN)")}>
          <div className="flex gap-2">
            <Input inputMode="numeric" value={typed} placeholder="978…" onChange={(e) => setTyped(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter" && code) onCode(code); }} />
            <Button icon={<Keyboard size={14} />} disabled={!code} onClick={() => onCode(code)}>{tr("OK")}</Button>
          </div>
        </Field>
        {typed && !code && typed.replace(/\D/g, "").length >= 10 && <p className="text-danger text-[12.5px]">{tr("This number is not valid: check the digits.")}</p>}
      </div>
    </Modal>
  );
}

/* ---------- Item form ---------- */

interface Form { kind: string; title: string; creators: string; publisher: string; year: string; series: string; volume: string; code: string; shelf: string; notes: string }

const emptyForm = (kind = "book", shelf = ""): Form => ({ kind, title: "", creators: "", publisher: "", year: "", series: "", volume: "", code: "", shelf, notes: "" });

function formOf(it: Item): Form {
  return { kind: it.kind, title: it.title, creators: it.creators, publisher: it.publisher, year: it.year ? String(it.year) : "", series: it.series, volume: it.volume, code: it.code, shelf: it.shelf, notes: it.notes };
}

/** The details found by a lookup, put into the form (the fields typed stay). */
function withFound(f: Form, x: Found): Form {
  return {
    ...f, code: x.code,
    kind: x.kind && (f.kind === "book" || f.kind === "comic") ? x.kind : f.kind,
    title: x.title || f.title, creators: x.creators || f.creators, publisher: x.publisher || f.publisher,
    year: x.year ? String(x.year) : f.year, series: x.series || f.series,
  };
}

const creatorsLabel = (kind: string) => {
  switch (kind) {
    case "film": return tr("Director");
    case "music": return tr("Artist");
    case "boardgame": return tr("Designer or publisher");
    case "videogame": return tr("Studio");
    default: return tr("Authors");
  }
};

interface NewItem { form: Form; found?: Found; scanned?: boolean; note?: string }

function ItemModal({ item, start, list, simple, onClose, onAdded, onOpen }: {
  item: Item | null; start?: NewItem; list: ItemList; simple: boolean; onClose: () => void; onAdded: (f: Form, scanNext: boolean) => void; onOpen: (id: string) => void;
}) {
  const qc = useQueryClient();
  const { confirm, toast } = useUI();
  const [f, setF] = useState<Form>(() => (item ? formOf(item) : start?.form ?? emptyForm()));
  const [found, setFound] = useState<Found | undefined>(start?.found);
  const [note, setNote] = useState(start?.note ?? "");
  const [cover, setCover] = useState<File | null>(null);
  const [sharing, setSharing] = useState(false);
  const [lending, setLending] = useState(false);
  const pick = useRef<HTMLInputElement>(null);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((x) => ({ ...x, [k]: v }));
  const ro = !!item && !item.canEdit;
  const code = f.code.trim() ? normalizeCode(f.code) : "";
  const badCode = !!f.code.trim() && !code;
  const year = f.year.trim() ? Number(f.year) : 0;
  const badYear = !!f.year.trim() && (!Number.isInteger(year) || year < 1000 || year > new Date().getFullYear() + 1);
  const valid = f.title.trim() !== "" && !badCode && !badYear;
  const twin = !item && code ? findByCode(list.items, code) : undefined;
  const preview = useMemo(() => (cover ? URL.createObjectURL(cover) : ""), [cover]);
  useEffect(() => () => { if (preview) URL.revokeObjectURL(preview); }, [preview]);
  // A new item is shared like the latest one of this account.
  const share = useMemo(() => {
    const mine = list.items.filter((x) => x.mine).sort((a, b) => b.created.localeCompare(a.created));
    return mine[0]?.share;
  }, [list.items]);
  const shareText = share && share.users.length + share.groups.length > 0 ? [...share.groups, ...share.users].join(", ") : "";

  const look = useAction(async () => {
    const x = await api.get<Found>(`/api/library/lookup?code=${encodeURIComponent(code)}`);
    setF((cur) => withFound(cur, x));
    setFound(x);
    setNote(x.found ? "" : !list.lookup ? tr("Looking up online is turned off by the administrator: type the details.") : isISBN(x.code) ? tr("This book was not found on Open Library: type its title.") : tr("This barcode is not a book's: type the title."));
    return x;
  });
  const body = (coverId?: number) => ({
    kind: f.kind, title: f.title, creators: f.creators, publisher: f.publisher, year, series: f.series, volume: f.volume, code: f.code, shelf: f.shelf, notes: f.notes,
    coverId: coverId || undefined,
  });
  const save = useAction(async (next: boolean) => {
    const useFound = !cover && found?.coverId && (!item || !item.cover) ? found.coverId : undefined;
    const it = item
      ? await api.put<Item>(`/api/library/${item.id}`, { ...body(useFound), rev: item.rev })
      : await api.post<Item>("/api/library", { ...body(useFound), share: share && share.users.length + share.groups.length ? share : undefined });
    if (it.coverError) toast(srv(it.coverError), "error");
    if (cover) {
      try {
        await sendPicture<Item>(`/api/library/${it.id}/cover`, cover);
      } catch (e) {
        toast(srv((e as Error).message), "error");
      }
    }
    return { it, next };
  }, {
    success: item ? tr("Saved") : tr("Added to the library"),
    onDone: ({ next }) => {
      void qc.invalidateQueries({ queryKey: ["library"] });
      onClose();
      if (!item) onAdded(f, next);
    },
  });
  const del = useAction(() => api.del(`/api/library/${item!.id}`), { success: tr("Deleted from the library"), onDone: () => { void qc.invalidateQueries({ queryKey: ["library"] }); onClose(); } });
  const delCover = useAction(() => api.del<Item>(`/api/library/${item!.id}/cover`), { success: tr("Cover deleted"), onDone: () => void qc.invalidateQueries({ queryKey: ["library"] }) });
  const back = useAction(() => api.post(`/api/library/${item!.id}/back`, {}), { success: tr("Back home"), onDone: () => { void qc.invalidateQueries({ queryKey: ["library"] }); void qc.invalidateQueries({ queryKey: ["loans"] }); } });
  const askDelete = async () => {
    const text = item!.shared ? tr("\"{0}\" is shared: the people who see it will lose it too.", item!.title) : tr("\"{0}\" and its cover are deleted.", item!.title);
    if (await confirm({ title: tr("Delete from the library?"), text, confirm: tr("Delete"), danger: true })) del.mutate();
  };
  const comic = f.kind === "comic" || f.kind === "book";
  const foundCover = !cover && !item?.cover && found?.coverId && list.lookup ? `/api/library/lookup/cover/${found.coverId}` : "";
  const more = (
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label={tr("Publisher")}><Input value={f.publisher} disabled={ro} maxLength={120} onChange={(e) => set("publisher", e.target.value)} /></Field>
      <Field label={tr("Year")} hint={badYear ? <span className="text-danger">{tr("Not a valid year")}</span> : undefined}>
        <Input inputMode="numeric" value={f.year} disabled={ro} maxLength={4} onChange={(e) => set("year", e.target.value.replace(/\D/g, ""))} />
      </Field>
      {comic && <>
        <Field label={tr("Series")}><Input value={f.series} disabled={ro} maxLength={120} placeholder={tr("Astérix, Harry Potter…")} onChange={(e) => set("series", e.target.value)} /></Field>
        <Field label={tr("Volume")}><Input value={f.volume} disabled={ro} maxLength={20} placeholder="12" onChange={(e) => set("volume", e.target.value)} /></Field>
      </>}
      <Field label={tr("Notes")} className="sm:col-span-2">
        <textarea className="input min-h-[60px] w-full" value={f.notes} disabled={ro} maxLength={2000} onChange={(e) => set("notes", e.target.value)} placeholder={tr("Signed copy, missing pieces, who it was a present from…")} />
      </Field>
    </div>
  );
  const title = item ? item.title : tr("Add to the library");
  return (
    <>
      <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><LibraryIcon size={16} /><span className="truncate">{title}</span></span>} footer={<>
        {item?.mine && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={() => void askDelete()}>{tr("Delete")}</Button>}
        {item?.mine && <Button icon={<Share2 size={14} />} onClick={() => setSharing(true)}>{tr("Share")}</Button>}
        <Button onClick={onClose}>{ro ? tr("Close") : tr("Cancel")}</Button>
        {!item && start?.scanned && <Button disabled={!valid} loading={save.isPending && save.variables === true} onClick={() => save.mutate(true)}>{tr("Add and scan the next")}</Button>}
        {!ro && <Button variant="primary" disabled={!valid} loading={save.isPending && save.variables !== true} onClick={() => save.mutate(false)}>{item ? tr("Save") : tr("Add")}</Button>}
      </>}>
        <div className="space-y-4 text-[13.5px]">
          {ro && <Notice>{tr("{0} shares this with you: you can see it, not change it.", item!.owner)}</Notice>}
          {twin && (
            <Notice tone="warn">
              {tr("Already in the library: \"{0}\"{1}.", twin.title, twin.shelf ? " (" + twin.shelf + ")" : "")}{" "}
              <button type="button" className="text-accent hover:underline" onClick={() => onOpen(twin.id)}>{tr("Open it")}</button>
            </Notice>
          )}
          {note && <Notice>{note}</Notice>}
          {item?.loan && <LoanLine it={item} day={list.today} onBack={() => back.mutate()} busy={back.isPending} />}
          <div className="flex gap-3">
            <div className="shrink-0">
              <button type="button" disabled={ro} onClick={() => pick.current?.click()} title={tr("Add a cover photo")} aria-label={tr("Add a cover photo")}
                className="flex h-36 w-24 items-center justify-center overflow-hidden rounded-lg border border-dashed border-line bg-panel-2 text-muted transition hover:border-accent/50 disabled:cursor-default">
                {preview ? <img src={preview} alt="" className="h-full w-full object-cover" />
                  : item?.cover ? <img src={coverURL(item, true)} alt="" className="h-full w-full object-cover" />
                    : foundCover ? <img src={foundCover} alt="" className="h-full w-full object-cover" />
                      : <span className="flex flex-col items-center gap-1 px-1 text-center text-[11.5px]"><Camera size={20} />{tr("Cover")}</span>}
              </button>
              <input ref={pick} type="file" accept="image/*" className="hidden" onChange={(e) => setCover(e.target.files?.[0] ?? null)} />
              {item?.cover && !cover && item.canEdit && (
                <button type="button" className="mt-1 block w-24 text-center text-[12px] text-muted hover:text-danger" disabled={delCover.isPending} onClick={() => delCover.mutate()}>{tr("Remove the cover")}</button>
              )}
            </div>
            <div className="grid min-w-0 flex-1 gap-3">
              <Field label={tr("Title")}>
                <Input autoFocus={!item && !start?.form.title} value={f.title} disabled={ro} maxLength={200} onChange={(e) => set("title", e.target.value)} />
              </Field>
              <Field label={creatorsLabel(f.kind)}>
                <Input value={f.creators} disabled={ro} maxLength={200} onChange={(e) => set("creators", e.target.value)} />
              </Field>
              <Field label={tr("Kind")}>
                <Select value={f.kind} disabled={ro} onChange={(e) => set("kind", e.target.value)}>
                  {KINDS.map((k) => <option key={k.id} value={k.id}>{k.label}</option>)}
                </Select>
              </Field>
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Where is it?")} hint={tr("A room, a shelf, a box…")}>
              <Input value={f.shelf} disabled={ro} maxLength={80} list="library-shelves" placeholder={tr("Living room, top shelf")} onChange={(e) => set("shelf", e.target.value)} />
              <datalist id="library-shelves">{list.shelves.map((s) => <option key={s} value={s} />)}</datalist>
            </Field>
            <Field label={tr("Barcode or ISBN")} hint={badCode ? <span className="text-danger">{tr("This number is not valid: check the digits.")}</span> : undefined}>
              <div className="flex gap-2">
                <Input inputMode="numeric" value={f.code} disabled={ro} maxLength={20} onChange={(e) => set("code", e.target.value)} />
                {!ro && list.lookup && <Button icon={<Search size={14} />} disabled={!code} loading={look.isPending} onClick={() => look.mutate()} title={tr("Find the details on Open Library")}>{tr("Find")}</Button>}
              </div>
            </Field>
          </div>
          {found?.found && <p className="text-muted text-[12px]">{tr("Details found on Open Library: check them before saving.")}</p>}
          {simple && !item?.notes && !item?.series && !item?.publisher ? <Details label={tr("More details")}>{more}</Details> : more}
          {!item && shareText && <p className="text-muted text-[12px]"><Users size={12} className="mr-1 inline" />{tr("Shared like your other items, with: {0}.", shareText)}</p>}
          {item?.code && <p className="text-muted text-[12px]">{tr("Barcode: {0}", showCode(item.code))}</p>}
          <ErrorBox error={save.error ?? del.error ?? delCover.error ?? look.error ?? back.error} />
          {item && list.loans && item.canEdit && !item.loan && (
            <Button icon={<ArrowUpRight size={14} />} onClick={() => setLending(true)}>{tr("Lend it")}</Button>
          )}
        </div>
      </Modal>
      {sharing && item && <ShareModal item={item} onClose={() => setSharing(false)} />}
      {lending && item && <LendModal item={item} day={list.today} onClose={() => setLending(false)} />}
    </>
  );
}

/** Who has it, and since when. */
function LoanLine({ it, day, onBack, busy }: { it: Item; day: string; onBack: () => void; busy: boolean }) {
  const l = it.loan!;
  const late = l.due && daysBetween(day, l.due) < 0;
  return (
    <Notice tone={late ? "warn" : "info"}>
      <div className="flex flex-wrap items-center gap-2">
        <span className="flex-1">
          {l.visible ? tr("Lent to {0} since {1}.", l.person ?? "", fmtShort(l.since ?? "")) : tr("Lent at the moment.")}
          {l.visible && l.due ? " " + (late ? tr("It should have come back on {0}.", fmtShort(l.due)) : tr("Back by {0}", fmtShort(l.due))) : ""}
        </span>
        {l.canReturn && <Button size="sm" icon={<Undo2 size={13} />} loading={busy} onClick={onBack}>{tr("It is back")}</Button>}
      </div>
    </Notice>
  );
}

function LendModal({ item, day, onClose }: { item: Item; day: string; onClose: () => void }) {
  const qc = useQueryClient();
  const people = useQuery({ queryKey: ["loans"], queryFn: () => api.get<{ people: string[] }>("/api/loans"), retry: false });
  const [person, setPerson] = useState("");
  const [preset, setPreset] = useState("1m");
  const [remind, setRemind] = useState(0);
  const [withSharing, setWithSharing] = useState(item.shared);
  const due = preset === "none" ? "" : dueFrom(day, preset);
  const lend = useAction(() => api.post(`/api/library/${item.id}/lend`, { person, due, remindDays: due ? remind : -1, withSharing }), {
    success: tr("Loan recorded"),
    onDone: () => { void qc.invalidateQueries({ queryKey: ["library"] }); void qc.invalidateQueries({ queryKey: ["loans"] }); onClose(); },
  });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><ArrowUpRight size={16} />{tr("Lend \"{0}\"", item.title)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!person.trim()} loading={lend.isPending} onClick={() => lend.mutate()}>{tr("Lend it")}</Button>
    </>}>
      <div className="space-y-4 text-[13.5px]">
        <Field label={tr("To whom?")}>
          <Input autoFocus value={person} maxLength={80} list="library-people" placeholder={tr("Paul, the neighbour")} onChange={(e) => setPerson(e.target.value)} />
          <datalist id="library-people">{(people.data?.people ?? []).map((p) => <option key={p} value={p} />)}</datalist>
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("Back by")}>
            <Select value={preset} onChange={(e) => setPreset(e.target.value)}>
              <option value="none">{tr("No date")}</option>
              {DUE_PRESETS.map((p) => <option key={p.id} value={p.id}>{p.id === "1w" ? tr("In a week") : p.id === "2w" ? tr("In two weeks") : p.id === "1m" ? tr("In a month") : tr("In three months")}</option>)}
            </Select>
          </Field>
          <Field label={tr("Remind me")}>
            <Select value={String(remind)} disabled={!due} onChange={(e) => setRemind(Number(e.target.value))}>
              <option value="0">{tr("On the day")}</option>
              <option value="1">{tr("The day before")}</option>
              <option value="3">{tr("Three days before")}</option>
              <option value="7">{tr("A week before")}</option>
              <option value="-1">{tr("No reminder")}</option>
            </Select>
          </Field>
        </div>
        {item.shared && <Checkbox checked={withSharing} onChange={setWithSharing} label={tr("The people who see it in the library see who has it (and get the reminder)")} />}
        <p className="text-muted text-[12.5px]">{tr("The loan is also in the Loans app, with the cover as its photo.")}</p>
        <ErrorBox error={lend.error} />
      </div>
    </Modal>
  );
}

function ShareModal({ item, onClose }: { item: Item | null; onClose: () => void }) {
  const qc = useQueryClient();
  const { toast } = useUI();
  const people = useQuery({ queryKey: ["library-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/library/people") });
  const [users, setUsers] = useState<string[]>(item?.share.users ?? []);
  const [groups, setGroups] = useState<string[]>(item?.share.groups ?? []);
  const [edit, setEdit] = useState(!!item?.share.edit);
  const save = useAction(async () => {
    if (item) return api.put(`/api/library/${item.id}/share`, { users, groups, edit });
    const r = await api.put<{ changed: number }>("/api/library/share-all", { users, groups, edit });
    toast(trn(r.changed, "{0} item shared this way.", "{0} items shared this way.", r.changed));
    return r;
  }, {
    success: item ? tr("Sharing saved") : undefined,
    onDone: () => { void qc.invalidateQueries({ queryKey: ["library"] }); onClose(); },
  });
  const toggle = (l: string[], set: (v: string[]) => void, x: string) => set(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{item ? tr("Share \"{0}\"", item.title) : tr("Share my whole library")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{item
            ? tr("Choose who in the family can see it in their library. Only you can delete it or change who sees it.")
            : tr("Every item you added is shared this way, and the next ones too. Only you can delete them or change who sees them.")}</p>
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
              <option value="edit">{tr("See, change and lend")}</option>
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
  const s = useQuery({ queryKey: ["library-settings"], queryFn: () => api.get<LibrarySettings>("/api/library/settings") });
  const [f, setF] = useState<LibrarySettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/library/settings", { off: f!.off, lookup: f!.lookup, quotaMb: f!.quotaMb, fileMb: f!.fileMb }), {
    success: tr("Settings saved"),
    onDone: () => { void qc.invalidateQueries({ queryKey: ["ui"] }); void qc.invalidateQueries({ queryKey: ["library"] }); onClose(); },
  });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Library settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("App turned on")} hint={tr("Turned off, it leaves the menus of the users; nothing is deleted.")} />
          <Switch checked={f.lookup} onChange={(v) => setF({ ...f, lookup: v })} label={tr("Find the details of books on Open Library")}
            hint={tr("The ISBN of a scanned book is sent to Open Library (Internet Archive) to fill in its title, authors and cover. Turned off, nothing leaves the NAS: the details are typed by hand.")} />
          <p className="text-muted">{trn(f.count, "{0} item on this NAS.", "{0} items on this NAS.", f.count)}</p>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Space per account (MB)")} hint={tr("Covers of the items of each account (they are made smaller when sent).")}>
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

function ItemCard({ it, day, onOpen }: { it: Item; day: string; onOpen: () => void }) {
  const k = kindOf(it.kind);
  const late = !!it.loan?.due && daysBetween(day, it.loan.due) < 0;
  return (
    <button type="button" onClick={onOpen} className="group flex flex-col gap-1.5 text-left">
      <div className="relative aspect-[2/3] w-full overflow-hidden rounded-lg border border-line bg-panel-2 shadow-sm transition group-hover:border-accent/60">
        {it.cover ? <img src={coverURL(it, true)} alt="" loading="lazy" className="h-full w-full object-cover" /> : (
          <div className="flex h-full w-full flex-col justify-between bg-gradient-to-b from-accent/15 to-accent/5 p-2.5">
            <span className="text-muted">{k.icon}</span>
            <span className="line-clamp-4 text-[13px] font-semibold leading-snug">{it.title}</span>
            <span className="text-muted line-clamp-2 text-[11px]">{it.creators}</span>
          </div>
        )}
        {it.loan && (
          <span className={cx("absolute inset-x-0 bottom-0 truncate px-2 py-1 text-[11.5px] font-medium text-white", late ? "bg-red-600/90" : "bg-amber-600/90")}>
            {late && <AlarmClock size={11} className="mr-1 inline" />}
            {it.loan.visible ? tr("Lent to {0}", it.loan.person ?? "") : tr("On loan")}
          </span>
        )}
        {it.series && it.volume && <span className="absolute right-1.5 top-1.5 rounded bg-black/60 px-1.5 text-[11px] font-semibold text-white">{it.volume}</span>}
      </div>
      <div className="min-w-0">
        <div className="truncate text-[13px] font-medium group-hover:underline">{it.title}</div>
        <div className="text-muted truncate text-[12px]">{it.creators || (it.year ? String(it.year) : " ")}</div>
        {it.shelf && <div className="text-muted truncate text-[11.5px]"><MapPin size={10} className="mr-0.5 inline" />{it.shelf}</div>}
        {!it.mine && <Badge tone="accent">{it.owner}</Badge>}
      </div>
    </button>
  );
}

export default function LibraryPage({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const simple = simpleMode(ui);
  const qc = useQueryClient();
  const { toast } = useUI();
  const list = useQuery({ queryKey: ["library"], queryFn: () => api.get<ItemList>("/api/library") });
  const [q, setQ] = useState("");
  const [kind, setKind] = useState("");
  const [shelf, setShelf] = useState("");
  const [out, setOut] = useState(false);
  const [open, setOpen] = useState<{ id: string | null; start?: NewItem; n: number } | null>(null);
  const [scanning, setScanning] = useState(false);
  const [sharingAll, setSharingAll] = useState(false);
  const [settings, setSettings] = useState(false);
  // The kind and shelf of the last one added: a whole shelf is scanned in a row.
  const last = useRef<Form | null>(null);
  const admin = me.role === "admin";

  const items = useMemo(() => list.data?.items ?? [], [list.data]);
  const day = list.data?.today ?? localToday();
  const shown = useMemo(() => filterItems(items, { q, kind, shelf, out }), [items, q, kind, shelf, out]);
  const current = open?.id ? items.find((x) => x.id === open.id) ?? null : null;
  const lentCount = items.filter((x) => x.loan).length;
  const kindsUsed = KINDS.filter((k) => items.some((x) => x.kind === k.id));
  const counter = useRef(0);
  // Opened from the global search.
  useItemIntent("library", (id) => setOpen({ id, n: ++counter.current }));

  const startNew = (start: NewItem) => setOpen({ id: null, start, n: ++counter.current });
  const onCode = async (code: string) => {
    setScanning(false);
    const base = { ...emptyForm(last.current?.kind ?? "book", last.current?.shelf ?? ""), code };
    const twin = findByCode(items, code);
    if (!list.data?.lookup || twin) {
      startNew({ form: base, scanned: true, note: !list.data?.lookup && !twin ? tr("Looking up online is turned off by the administrator: type the details.") : "" });
      return;
    }
    try {
      const x = await api.get<Found>(`/api/library/lookup?code=${encodeURIComponent(code)}`);
      startNew({
        form: withFound(base, x), found: x, scanned: true,
        note: x.found ? "" : isISBN(code) ? tr("This book was not found on Open Library: type its title.") : tr("This barcode is not a book's: type the title."),
      });
    } catch (e) {
      startNew({ form: base, scanned: true, note: srv((e as Error).message) });
    }
  };
  const added = (f: Form, next: boolean) => {
    last.current = f;
    if (next) setScanning(true);
  };
  const exportCSV = () => {
    const csv = toCSV(
      [tr("Title"), tr("Authors"), tr("Kind"), tr("Series"), tr("Volume"), tr("Publisher"), tr("Year"), tr("Barcode or ISBN"), tr("Where is it?"), tr("Lent to"), tr("Notes")],
      shown.map((it) => [it.title, it.creators, kindOf(it.kind).label, it.series, it.volume, it.publisher, it.year || "", it.code, it.shelf, it.loan?.visible ? it.loan.person ?? "" : it.loan ? "?" : "", it.notes]),
    );
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob(["﻿" + csv], { type: "text/csv;charset=utf-8" }));
    a.download = "library.csv";
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
    toast(trn(shown.length, "{0} item exported", "{0} items exported", shown.length));
  };
  useEffect(() => {
    if (shelf && list.data && !list.data.shelves.some((s) => s.toLowerCase() === shelf.toLowerCase())) setShelf("");
  }, [list.data, shelf]);

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("Home library")}
        subtitle={tr("The family's books, comics, games and films: where they are, and who has them.")}
        icon={<LibraryIcon size={20} />}
        actions={<>
          {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={16} /></IconButton>}
          {items.some((x) => x.mine) && <IconButton title={tr("Share my whole library")} onClick={() => setSharingAll(true)}><Share2 size={16} /></IconButton>}
          {!simple && items.length > 0 && <IconButton title={tr("Export the list (CSV)")} onClick={exportCSV}><Download size={16} /></IconButton>}
          <Button icon={<Plus size={15} />} onClick={() => startNew({ form: emptyForm(last.current?.kind, last.current?.shelf) })}>{tr("Add by hand")}</Button>
          <Button variant="primary" icon={<ScanBarcode size={15} />} onClick={() => setScanning(true)}>{tr("Scan a barcode")}</Button>
        </>}
      />
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !items.length ? (
        <Empty icon={<LibraryIcon />} title={tr("The library is empty")}
          text={tr("Scan the barcode on the back of a book with your phone: its title, authors and cover are filled in. Note where it is kept, lend it in one tap, and find any book of the house again.")}
          action={<Button variant="primary" icon={<ScanBarcode size={15} />} onClick={() => setScanning(true)}>{tr("Scan a barcode")}</Button>} />
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-[200px] flex-1">
              <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
              <Input className="pl-9" value={q} placeholder={tr("Search a title, an author, a shelf…")} aria-label={tr("Search")} onChange={(e) => setQ(e.target.value)} />
            </div>
            {kindsUsed.length > 1 && (
              <Select value={kind} aria-label={tr("Kind")} className="w-auto" onChange={(e) => setKind(e.target.value)}>
                <option value="">{tr("Everything")}</option>
                {kindsUsed.map((k) => <option key={k.id} value={k.id}>{k.plural}</option>)}
              </Select>
            )}
            {(list.data?.shelves.length ?? 0) > 1 && (
              <Select value={shelf} aria-label={tr("Where is it?")} className="w-auto" onChange={(e) => setShelf(e.target.value)}>
                <option value="">{tr("All the shelves")}</option>
                {list.data!.shelves.map((s) => <option key={s} value={s}>{s}</option>)}
              </Select>
            )}
            {lentCount > 0 && <Checkbox checked={out} onChange={setOut} label={tr("Lent ({0})", lentCount)} />}
          </div>
          <p className="text-muted text-[12.5px]">
            {shown.length === items.length ? trn(items.length, "{0} item", "{0} items", items.length) : tr("{0} of {1}", shown.length, items.length)}
          </p>
          {!shown.length ? <Empty icon={<Search />} title={tr("Nothing matches")} /> : (
            <div className="grid grid-cols-2 gap-x-3 gap-y-4 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6">
              {shown.map((it) => <ItemCard key={it.id} it={it} day={day} onOpen={() => setOpen({ id: it.id, n: ++counter.current })} />)}
            </div>
          )}
          {list.data && list.data.space.used > 0 && (
            <p className={cx("text-[12px]", list.data.space.used > list.data.space.limit * 0.9 ? "text-warn" : "text-muted")}>
              {tr("Covers: {0} of {1}", bytes(list.data.space.used), bytes(list.data.space.limit))}
            </p>
          )}
        </>
      )}
      {scanning && <Scanner onCode={(c) => void onCode(c)} onClose={() => setScanning(false)} />}
      {open && list.data && (open.id === null || current) && (
        <ItemModal key={open.n} item={open.id ? current : null} start={open.start} list={list.data} simple={simple}
          onClose={() => setOpen(null)} onAdded={added} onOpen={(id) => setOpen({ id, n: ++counter.current })} />
      )}
      {sharingAll && <ShareModal item={null} onClose={() => setSharingAll(false)} />}
      {settings && <SettingsModal onClose={() => { setSettings(false); void qc.invalidateQueries({ queryKey: ["library"] }); }} />}
    </div>
  );
}
