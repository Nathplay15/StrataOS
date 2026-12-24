// The Warranties and invoices app (api/h_warranty.go): the household's
// things with their photo, room, purchase and price, serial number, end of
// warranty (with a reminder) and files — the invoice, manuals. Cards by
// room, a form to add or change an item, sharing with the family, and an
// export for the insurance (PDF with photos and values, or a spreadsheet).
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlarmClock, BookOpen, Camera, Download, FileSpreadsheet, FileText, Image as ImageIcon, Paperclip, Plus, ReceiptText, Search, Settings, Share2, ShieldAlert, ShieldCheck, ShieldOff, Trash2, Users,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { bytes, cx } from "../lib/format";
import { lang, locale, srv, tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { addMonths, CURRENCIES, formatPrice, monthsBetween, parsePrice, priceInput, totals, warrantyState, type WarrantyState } from "../lib/warranty";
import { Badge, Button, Checkbox, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Stat, Switch, Tabs, useUI } from "../components/ui";
import { useItemIntent } from "../lib/intent";

type Kind = "photo" | "invoice" | "manual" | "other";

interface WFile { id: string; kind: Kind; name: string; type: string; size: number; added: string; by: string }

interface Item {
  id: string;
  name: string;
  brand: string;
  model: string;
  serial: string;
  room: string;
  purchased: string;
  price: number;
  currency: string;
  shop: string;
  warrantyEnd: string;
  remindDays: number;
  notes: string;
  owner: string;
  mine: boolean;
  shared: boolean;
  canEdit: boolean;
  share: { users: string[]; groups: string[]; edit?: boolean };
  files: WFile[];
  cover: string;
  daysLeft: number | null;
  rev: number;
  updated: string;
  updatedBy: string;
}

interface ItemList { items: Item[]; rooms: string[]; space: { used: number; limit: number } }
interface WarrantySettings { off: boolean; quotaMb: number; fileMb: number; count: number }

const fileURL = (id: string, fid: string, extra = "") => `/api/warranty/${id}/files/${fid}${extra}`;

/** Sends a file to an item (raw body, like the file uploads). */
async function uploadFile(id: string, kind: Kind, f: File): Promise<WFile> {
  const res = await fetch(`/api/warranty/${id}/files?kind=${kind}&name=${encodeURIComponent(f.name)}`, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as WFile;
}

/** A download link that looks like a button. */
const linkBtn = "btn inline-flex items-center justify-center gap-2 rounded-[9px] px-3.5 py-2 text-[13.5px] font-medium transition whitespace-nowrap";

const fmtDay = (d: string) => (d ? new Date(d + "T12:00:00").toLocaleDateString(locale, { day: "numeric", month: "long", year: "numeric" }) : "");

/** The badge of a warranty on a card. */
function StateBadge({ it }: { it: Item }) {
  const st = warrantyState(it.daysLeft);
  switch (st) {
    case "none": return null;
    case "over": return <Badge tone="neutral"><ShieldOff size={11} className="mr-1 inline" />{tr("Warranty ended")}</Badge>;
    case "soon": return <Badge tone="warn"><ShieldAlert size={11} className="mr-1 inline" />{it.daysLeft === 0 ? tr("Warranty ends today") : trn(it.daysLeft!, "Warranty ends in {0} day", "Warranty ends in {0} days", it.daysLeft!)}</Badge>;
    default: return <Badge tone="ok"><ShieldCheck size={11} className="mr-1 inline" />{tr("Under warranty until {0}", fmtDay(it.warrantyEnd))}</Badge>;
  }
}

/* ---------- Item form ---------- */

interface Form {
  name: string; room: string; purchased: string; price: string; currency: string; warranty: string; warrantyEnd: string; remindDays: number;
  brand: string; model: string; serial: string; shop: string; notes: string;
}

const DURATIONS = [12, 24, 36, 60];

function formOf(it: Item | null, currency: string): Form {
  const months = it ? monthsBetween(it.purchased, it.warrantyEnd) : 24;
  return {
    name: it?.name ?? "", room: it?.room ?? "", purchased: it?.purchased ?? "", price: it ? priceInput(it.price, locale) : "", currency: it?.currency || currency,
    warranty: it ? (!it.warrantyEnd ? "none" : months && DURATIONS.includes(months) ? String(months) : "date") : "24",
    warrantyEnd: it?.warrantyEnd ?? "", remindDays: it?.remindDays ?? 0,
    brand: it?.brand ?? "", model: it?.model ?? "", serial: it?.serial ?? "", shop: it?.shop ?? "", notes: it?.notes ?? "",
  };
}

/** The end of the warranty the form gives ("" none). */
function endOf(f: Form): string {
  if (f.warranty === "none") return "";
  if (f.warranty === "date") return f.warrantyEnd;
  const from = f.purchased || new Date().toISOString().slice(0, 10);
  return addMonths(from, Number(f.warranty));
}

function FilesSection({ it, kinds, title, icon, accept, hint }: { it: Item; kinds: Kind; title: string; icon: ReactNode; accept?: string; hint?: string }) {
  const qc = useQueryClient();
  const { toast, confirm } = useUI();
  const input = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const files = it.files.filter((f) => f.kind === kinds);
  const send = async (list: FileList | null) => {
    if (!list?.length) return;
    setBusy(true);
    try {
      for (const f of Array.from(list)) await uploadFile(it.id, kinds, f);
      toast(trn(list.length, "{0} file added", "{0} files added", list.length));
    } catch (e) {
      toast(srv((e as Error).message), "error");
    } finally {
      setBusy(false);
      if (input.current) input.current.value = "";
      void qc.invalidateQueries({ queryKey: ["warranty"] });
    }
  };
  const remove = async (f: WFile) => {
    if (!(await confirm({ title: tr("Delete this file?"), text: f.name, confirm: tr("Delete"), danger: true }))) return;
    try {
      await api.del(fileURL(it.id, f.id));
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
    void qc.invalidateQueries({ queryKey: ["warranty"] });
  };
  return (
    <div className="rounded-xl border border-line p-3">
      <div className="mb-2 flex items-center gap-2">
        <span className="text-muted">{icon}</span>
        <span className="flex-1 font-medium">{title}</span>
        {it.canEdit && (
          <>
            <input ref={input} type="file" multiple accept={accept} className="hidden" onChange={(e) => void send(e.target.files)} />
            <Button size="sm" icon={<Plus size={14} />} loading={busy} onClick={() => input.current?.click()}>{tr("Add")}</Button>
          </>
        )}
      </div>
      {!files.length ? <p className="text-muted text-[12.5px]">{hint ?? tr("None yet.")}</p> : kinds === "photo" ? (
        <div className="grid grid-cols-3 gap-2 sm:grid-cols-4">
          {files.map((f) => (
            <div key={f.id} className="group relative">
              <a href={fileURL(it.id, f.id)} target="_blank" rel="noopener noreferrer">
                <img src={fileURL(it.id, f.id, "?thumb=1")} alt={f.name} loading="lazy" className="aspect-square w-full rounded-lg object-cover" />
              </a>
              {it.canEdit && (
                <IconButton title={tr("Delete")} className="absolute right-1 top-1 bg-panel/80 opacity-100 sm:opacity-0 sm:group-hover:opacity-100" onClick={() => void remove(f)}><Trash2 size={13} /></IconButton>
              )}
            </div>
          ))}
        </div>
      ) : (
        <ul className="space-y-1">
          {files.map((f) => (
            <li key={f.id} className="flex items-center gap-2 text-[13px]">
              <FileText size={14} className="shrink-0 text-muted" />
              <a className="min-w-0 flex-1 truncate text-accent hover:underline" href={fileURL(it.id, f.id)} target="_blank" rel="noopener noreferrer">{f.name}</a>
              <span className="text-muted text-[12px]">{bytes(f.size)}</span>
              <a className="text-muted hover:text-fg" title={tr("Download")} aria-label={tr("Download")} href={fileURL(it.id, f.id, "?download=1")} download><Download size={14} /></a>
              {it.canEdit && <IconButton title={tr("Delete")} onClick={() => void remove(f)}><Trash2 size={13} /></IconButton>}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function ItemModal({ item, rooms, currency, simple, onClose, onCreated }: { item: Item | null; rooms: string[]; currency: string; simple: boolean; onClose: () => void; onCreated: (it: Item) => void }) {
  const { confirm } = useUI();
  const [f, setF] = useState<Form>(() => formOf(item, currency));
  const [sharing, setSharing] = useState(false);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((x) => ({ ...x, [k]: v }));
  const ro = !!item && !item.canEdit;
  const price = parsePrice(f.price);
  const end = endOf(f);
  const valid = f.name.trim() !== "" && price !== null && (f.warranty !== "date" || !!f.warrantyEnd);
  const body = () => ({
    name: f.name, room: f.room, purchased: f.purchased, price: price ?? 0, currency: f.currency, warrantyEnd: end, remindDays: f.remindDays,
    brand: f.brand, model: f.model, serial: f.serial, shop: f.shop, notes: f.notes,
  });
  const save = useAction(() => (item ? api.put<Item>(`/api/warranty/${item.id}`, { ...body(), rev: item.rev }) : api.post<Item>("/api/warranty", body())), {
    success: item ? tr("Item saved") : tr("Item added: now add a photo and the invoice"),
    onDone: (it) => (item ? onClose() : onCreated(it)),
  });
  const del = useAction(() => api.del(`/api/warranty/${item!.id}`), { success: tr("Item deleted"), onDone: onClose });
  const askDelete = async () => {
    const text = item!.shared
      ? tr("\"{0}\" is shared: the people who see it will lose it too. Its photos and files are deleted with it.", item!.name)
      : tr("\"{0}\", its photos and files are deleted. This cannot be undone.", item!.name);
    if (await confirm({ title: tr("Delete this item?"), text, confirm: tr("Delete"), danger: true })) del.mutate();
  };
  const hasDetails = !!(item && (item.brand || item.model || item.serial || item.shop || item.notes));
  const details = (
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label={tr("Brand")}><Input value={f.brand} disabled={ro} maxLength={120} onChange={(e) => set("brand", e.target.value)} /></Field>
      <Field label={tr("Model")}><Input value={f.model} disabled={ro} maxLength={120} onChange={(e) => set("model", e.target.value)} /></Field>
      <Field label={tr("Serial number")} hint={tr("Often on a sticker at the back or under the device.")}><Input value={f.serial} disabled={ro} maxLength={120} onChange={(e) => set("serial", e.target.value)} /></Field>
      <Field label={tr("Shop")}><Input value={f.shop} disabled={ro} maxLength={120} onChange={(e) => set("shop", e.target.value)} /></Field>
      <Field label={tr("Notes")} className="sm:col-span-2">
        <textarea className="input min-h-[70px] w-full" value={f.notes} disabled={ro} maxLength={4000} onChange={(e) => set("notes", e.target.value)} placeholder={tr("Extended warranty, after-sales phone number…")} />
      </Field>
    </div>
  );
  return (
    <>
      <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><ReceiptText size={16} />{item ? item.name : tr("Add an item")}</span>} footer={<>
        {item?.mine && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={() => void askDelete()}>{tr("Delete")}</Button>}
        {item?.mine && <Button icon={<Share2 size={14} />} onClick={() => setSharing(true)}>{tr("Share")}</Button>}
        <Button onClick={onClose}>{ro ? tr("Close") : tr("Cancel")}</Button>
        {!ro && <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={() => save.mutate()}>{item ? tr("Save") : tr("Add")}</Button>}
      </>}>
        <div className="space-y-4 text-[13.5px]">
          {ro && <Notice>{tr("{0} shares this item with you: you can see it, not change it.", item!.owner)}</Notice>}
          {item && !item.mine && !ro && <Notice>{tr("{0} shares this item with you: you can change it.", item.owner)}</Notice>}
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("What is it?")}>
              <Input autoFocus={!item} value={f.name} disabled={ro} maxLength={120} placeholder={tr("Washing machine")} onChange={(e) => set("name", e.target.value)} />
            </Field>
            <Field label={tr("Room")}>
              <Input value={f.room} disabled={ro} maxLength={120} list="warranty-rooms" placeholder={tr("Kitchen")} onChange={(e) => set("room", e.target.value)} />
              <datalist id="warranty-rooms">{rooms.map((r) => <option key={r} value={r} />)}</datalist>
            </Field>
            <Field label={tr("Bought on")}>
              <Input type="date" value={f.purchased} disabled={ro} onChange={(e) => set("purchased", e.target.value)} />
            </Field>
            <Field label={tr("Price")} hint={price === null ? <span className="text-danger">{tr("Type an amount, for example 499,90")}</span> : undefined}>
              <div className="flex gap-2">
                <Input inputMode="decimal" value={f.price} disabled={ro} placeholder="0" onChange={(e) => set("price", e.target.value)} />
                <Select className="w-24" value={f.currency} disabled={ro} aria-label={tr("Currency")} onChange={(e) => set("currency", e.target.value)}>
                  {[...new Set([f.currency, ...CURRENCIES])].map((c) => <option key={c} value={c}>{c}</option>)}
                </Select>
              </div>
            </Field>
            <Field label={tr("Warranty")} hint={end ? tr("Ends on {0}", fmtDay(end)) : undefined}>
              <Select value={f.warranty} disabled={ro} onChange={(e) => set("warranty", e.target.value)}>
                <option value="none">{tr("None or unknown")}</option>
                {DURATIONS.map((m) => <option key={m} value={String(m)}>{trn(m / 12, "{0} year", "{0} years", m / 12)}</option>)}
                <option value="date">{tr("Until a date…")}</option>
              </Select>
              {f.warranty === "date" && <Input className="mt-2" type="date" value={f.warrantyEnd} disabled={ro} aria-label={tr("End of the warranty")} onChange={(e) => set("warrantyEnd", e.target.value)} />}
            </Field>
            <Field label={tr("Remind me")}>
              <Select value={String(f.remindDays)} disabled={ro || !end} onChange={(e) => set("remindDays", Number(e.target.value))}>
                <option value="0">{tr("One month before the end")}</option>
                <option value="14">{tr("Two weeks before the end")}</option>
                <option value="90">{tr("Three months before the end")}</option>
                <option value="-1">{tr("No reminder")}</option>
              </Select>
            </Field>
          </div>
          {simple && !hasDetails ? <Details label={tr("More details (brand, serial number, shop…)")}>{details}</Details> : details}
          {item ? (
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="sm:col-span-2"><FilesSection it={item} kinds="photo" title={tr("Photos")} icon={<Camera size={15} />} accept="image/jpeg,image/png,image/gif,image/webp" hint={tr("A photo of the item helps the insurance.")} /></div>
              <FilesSection it={item} kinds="invoice" title={tr("Invoice")} icon={<ReceiptText size={15} />} accept="application/pdf,image/*" hint={tr("A PDF or a photo of the invoice or the receipt.")} />
              <FilesSection it={item} kinds="manual" title={tr("Manuals")} icon={<BookOpen size={15} />} />
              <div className="sm:col-span-2"><FilesSection it={item} kinds="other" title={tr("Other files")} icon={<Paperclip size={15} />} /></div>
            </div>
          ) : <p className="text-muted text-[12.5px]">{tr("Once the item is added, you can add its photos, the invoice and the manuals.")}</p>}
          <ErrorBox error={save.error ?? del.error} />
        </div>
      </Modal>
      {sharing && item && <ShareModal item={item} onClose={() => setSharing(false)} />}
    </>
  );
}

function ShareModal({ item, onClose }: { item: Item; onClose: () => void }) {
  const people = useQuery({ queryKey: ["warranty-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/warranty/people") });
  const [users, setUsers] = useState<string[]>(item.share.users);
  const [groups, setGroups] = useState<string[]>(item.share.groups);
  const [edit, setEdit] = useState(!!item.share.edit);
  const save = useAction(() => api.put(`/api/warranty/${item.id}/share`, { users, groups, edit }), { success: tr("Sharing saved"), onDone: onClose });
  const toggle = (l: string[], set: (v: string[]) => void, x: string) => set(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", item.name)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Choose who in the family can see this item, its photos and its invoice. Only you can delete it or change who sees it.")}</p>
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
              <option value="edit">{tr("See and change it, add files")}</option>
            </Select>
          </Field>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function ExportModal({ rooms, room, onClose }: { rooms: string[]; room: string; onClose: () => void }) {
  const [which, setWhich] = useState(room);
  const url = (fmt: "pdf" | "csv") => {
    const p = new URLSearchParams({ lang });
    if (which !== "*") p.set("room", which);
    return `/api/warranty/export.${fmt}?${p}`;
  };
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Download size={16} />{tr("Export for the insurance")}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <div className="space-y-4 text-[13.5px]">
        <p className="text-muted">{tr("The PDF lists each item with its photo, brand, serial number, purchase date and price, and the total value: ready to send to your insurer, or to keep in case of a burglary, fire or water damage.")}</p>
        {rooms.length > 0 && (
          <Field label={tr("Items")}>
            <Select value={which} onChange={(e) => setWhich(e.target.value)}>
              <option value="*">{tr("Every room")}</option>
              {rooms.map((r) => <option key={r} value={r}>{r}</option>)}
            </Select>
          </Field>
        )}
        <div className="flex flex-wrap gap-2">
          <a className={cx(linkBtn, "btn-primary bg-accent text-white shadow-sm hover:brightness-110")} href={url("pdf")} download><FileText size={15} />{tr("Download the PDF")}</a>
          <a className={cx(linkBtn, "btn-secondary border border-line bg-panel-2 text-fg hover:border-accent/50")} href={url("csv")} download><FileSpreadsheet size={15} />{tr("Spreadsheet (CSV)")}</a>
        </div>
        <p className="text-muted text-[12.5px]">{tr("Keep a copy outside the house too (by email or on a USB stick): the insurance needs it most when the house is damaged.")}</p>
      </div>
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["warranty-settings"], queryFn: () => api.get<WarrantySettings>("/api/warranty/settings") });
  const [f, setF] = useState<WarrantySettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/warranty/settings", { off: f!.off, quotaMb: f!.quotaMb, fileMb: f!.fileMb }), { success: tr("Settings saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Warranties and invoices settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("App turned on")} hint={tr("Turned off, it leaves the menus of the users; nothing is deleted.")} />
          <p className="text-muted">{trn(f.count, "{0} item on this NAS.", "{0} items on this NAS.", f.count)}</p>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Space per account (MB)")} hint={tr("Photos and files of the items of each account.")}>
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

function ItemCard({ it, onOpen }: { it: Item; onOpen: () => void }) {
  return (
    <button type="button" onClick={onOpen} className="card flex w-full gap-3 p-3 text-left transition hover:border-accent/50">
      <div className="flex h-20 w-20 shrink-0 items-center justify-center overflow-hidden rounded-lg bg-panel-2">
        {it.cover ? <img src={fileURL(it.id, it.cover, "?thumb=1")} alt="" loading="lazy" className="h-full w-full object-cover" /> : <ImageIcon size={22} className="text-muted" />}
      </div>
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex items-start gap-2">
          <span className="min-w-0 flex-1 truncate font-medium">{it.name}</span>
          {it.price > 0 && <span className="shrink-0 font-semibold tabular-nums">{formatPrice(it.price, it.currency, locale)}</span>}
        </div>
        <div className="text-muted truncate text-[12.5px]">{[it.room, [it.brand, it.model].filter(Boolean).join(" ")].filter(Boolean).join(" · ") || " "}</div>
        <div className="flex flex-wrap items-center gap-1.5">
          <StateBadge it={it} />
          {it.files.some((f) => f.kind === "invoice") && <Badge tone="neutral"><ReceiptText size={11} className="mr-1 inline" />{tr("Invoice")}</Badge>}
          {it.shared && it.mine && <span title={tr("Shared")}><Users size={13} className="text-muted" /></span>}
          {!it.mine && <Badge tone="accent">{it.owner}</Badge>}
        </div>
      </div>
    </button>
  );
}

type View = "all" | "valid" | "soon" | "over";

export default function WarrantyPage({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const simple = simpleMode(ui);
  const list = useQuery({ queryKey: ["warranty"], queryFn: () => api.get<ItemList>("/api/warranty") });
  const [search, setSearch] = useState("");
  const [room, setRoom] = useState("*");
  const [view, setView] = useState<View>("all");
  const [open, setOpen] = useState<string | "new" | null>(null);
  // Opened from the global search.
  useItemIntent("warranty", setOpen);
  const [exporting, setExporting] = useState(false);
  const [settings, setSettings] = useState(false);
  const admin = me.role === "admin";

  const items = useMemo(() => list.data?.items ?? [], [list.data]);
  const rooms = list.data?.rooms ?? [];
  const words = search.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "").split(/\s+/).filter(Boolean);
  const fold = (s: string) => s.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "");
  const shown = items.filter((it) => {
    if (room !== "*" && fold(it.room) !== fold(room)) return false;
    const st: WarrantyState = warrantyState(it.daysLeft);
    if (view === "valid" && st !== "ok" && st !== "soon") return false;
    if (view === "soon" && st !== "soon") return false;
    if (view === "over" && st !== "over") return false;
    const hay = fold([it.name, it.brand, it.model, it.serial, it.room, it.shop, it.notes].join(" "));
    return words.every((w) => hay.includes(w));
  });
  const soon = items.filter((it) => warrantyState(it.daysLeft) === "soon");
  const tot = totals(items);
  const currency = Object.keys(tot).sort((a, b) => tot[b] - tot[a])[0] ?? "EUR";
  const current = open && open !== "new" ? items.find((x) => x.id === open) ?? null : null;
  const groups = new Map<string, Item[]>();
  for (const it of shown) groups.set(it.room, [...(groups.get(it.room) ?? []), it]);

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("Warranties and invoices")}
        subtitle={tr("The things of the house with their invoice, warranty and serial number, and a list ready for the insurance.")}
        icon={<ReceiptText size={20} />}
        actions={<>
          {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={16} /></IconButton>}
          {items.length > 0 && <Button icon={<Download size={15} />} onClick={() => setExporting(true)}>{tr("Export for the insurance")}</Button>}
          <Button variant="primary" icon={<Plus size={15} />} onClick={() => setOpen("new")}>{tr("Add an item")}</Button>
        </>}
      />
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !items.length ? (
        <Empty icon={<ReceiptText />} title={tr("Nothing in the inventory yet")}
          text={tr("Start with what costs the most: appliances, computers, the TV, bikes. Add a photo, the invoice and the end of the warranty: StrataOS reminds you before it ends, and the list helps the insurance after a burglary or damage.")}
          action={<Button variant="primary" icon={<Plus size={15} />} onClick={() => setOpen("new")}>{tr("Add an item")}</Button>} />
      ) : (
        <>
          <div className="grid gap-3 sm:grid-cols-3">
            <Stat label={tr("Items")} value={items.length} icon={<ReceiptText size={16} />} />
            <Stat label={tr("Total value")} value={Object.entries(tot).map(([c, v]) => formatPrice(v, c, locale)).join(" + ") || "—"} icon={<ShieldCheck size={16} />} tone="ok" />
            <Stat label={tr("Warranties ending soon")} value={soon.length} sub={tr("in the next two months")} icon={<AlarmClock size={16} />} tone={soon.length ? "warn" : "accent"} />
          </div>
          {soon.length > 0 && (
            <Notice tone="warn">
              <div className="font-medium">{trn(soon.length, "A warranty ends soon: check that the item works well while it is covered.", "{0} warranties end soon: check that these items work well while they are covered.", soon.length)}</div>
              <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1">
                {soon.map((it) => <button key={it.id} type="button" className="text-accent hover:underline" onClick={() => setOpen(it.id)}>{it.name} ({fmtDay(it.warrantyEnd)})</button>)}
              </div>
            </Notice>
          )}
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-[200px] flex-1">
              <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
              <Input className="pl-9" value={search} placeholder={tr("Search a name, a brand, a serial number…")} aria-label={tr("Search")} onChange={(e) => setSearch(e.target.value)} />
            </div>
            {rooms.length > 0 && (
              <Select className="w-auto" value={room} aria-label={tr("Room")} onChange={(e) => setRoom(e.target.value)}>
                <option value="*">{tr("Every room")}</option>
                {rooms.map((r) => <option key={r} value={r}>{r}</option>)}
              </Select>
            )}
          </div>
          <Tabs<View> value={view} onChange={setView} tabs={[
            { id: "all", label: tr("All") }, { id: "valid", label: tr("Under warranty") }, { id: "soon", label: tr("Ending soon") }, { id: "over", label: tr("Warranty ended") },
          ]} />
          {!shown.length ? <Empty icon={<Search />} title={tr("No item matches")} /> : [...groups.entries()].map(([r, list]) => (
            <section key={r} className="space-y-2">
              <h2 className="flex items-baseline gap-2 text-[14px] font-semibold">{r || tr("No room")}<span className="text-muted text-[12px] font-normal">{list.length}</span></h2>
              <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
                {list.map((it) => <ItemCard key={it.id} it={it} onOpen={() => setOpen(it.id)} />)}
              </div>
            </section>
          ))}
          {list.data && list.data.space.used > 0 && (
            <p className={cx("text-[12px]", list.data.space.used > list.data.space.limit * 0.9 ? "text-warn" : "text-muted")}>
              {tr("Photos and files: {0} of {1}", bytes(list.data.space.used), bytes(list.data.space.limit))}
            </p>
          )}
        </>
      )}
      {open && (open === "new" || current) && (
        <ItemModal key={open} item={open === "new" ? null : current} rooms={rooms} currency={currency} simple={simple}
          onClose={() => setOpen(null)} onCreated={(it) => setOpen(it.id)} />
      )}
      {exporting && <ExportModal rooms={rooms} room={room} onClose={() => setExporting(false)} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}
