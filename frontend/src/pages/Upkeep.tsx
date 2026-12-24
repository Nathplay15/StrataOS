// The Upkeep app: the maintenance logbook of the house and the cars
// (api/h_upkeep.go, lib/upkeep.ts). The first screen lists what is coming
// up (late tasks first) and the assets; an asset shows its tasks, its
// history with costs and invoices, and the mileage of a vehicle. On a phone
// everything stacks; an invoice can be photographed with the camera.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft, Bike, Bell, Camera, Car, Check, Download, FileText, Flame, Flower, Gauge, Heater, House, Paperclip, Pencil, Plus, Receipt, Settings,
  Share2, Thermometer, Trash2, Users, WashingMachine, Waves, Wrench,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { bytes, cx } from "../lib/format";
import { lang, srv, tr, trn } from "../lib/i18n";
import {
  KINDS, costInput, day, dueText, every, isVehicle, kindLabel, km, money, parseCost, presets, statusTone, today,
  type Asset, type AssetSummary, type Due, type Kind, type UpkeepEvent, type UpkeepFile, type UpkeepList, type UpkeepSettings, type UpkeepTask,
} from "../lib/upkeep";
import { Badge, Button, Checkbox, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";
import { useItemIntent } from "../lib/intent";

const KIND_ICON: Record<Kind, typeof Car> = {
  car: Car, motorbike: Bike, home: House, boiler: Thermometer, heating: Heater, chimney: Flame, appliance: WashingMachine, garden: Flower, pool: Waves, other: Wrench,
};

function KindIcon({ kind, size = 18 }: { kind: Kind; size?: number }) {
  const I = KIND_ICON[kind] ?? Wrench;
  return (
    <span className="flex shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent" style={{ width: size + 18, height: size + 18 }} aria-hidden>
      <I size={size} />
    </span>
  );
}

function DueBadge({ d }: { d: Due }) {
  return <Badge tone={statusTone(d.status)} dot>{dueText(d)}</Badge>;
}

const base = (id: string) => `/api/upkeep/assets/${id}`;

/** Sends a file to an asset (raw body, like the file uploads). */
async function uploadFile(id: string, f: File, event?: string): Promise<UpkeepFile> {
  const q = new URLSearchParams({ name: f.name });
  if (event) q.set("event", event);
  const res = await fetch(`${base(id)}/files?${q}`, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as UpkeepFile;
}

/* ---------- Dialogs ---------- */

function AssetModal({ asset, onClose, onSaved }: { asset?: Asset; onClose: () => void; onSaved: (a: Asset) => void }) {
  const [f, setF] = useState({
    kind: asset?.kind ?? ("car" as Kind), name: asset?.name ?? "", model: asset?.model ?? "", year: asset?.year ? String(asset.year) : "",
    plate: asset?.plate ?? "", since: asset?.since ?? "", notes: asset?.notes ?? "",
  });
  const [withTasks, setWithTasks] = useState(true);
  const save = useAction(async () => {
    const body = { ...f, year: Number(f.year) || 0 };
    let a = asset ? await api.put<Asset>(base(asset.id), body) : await api.post<Asset>("/api/upkeep/assets", body);
    // A new asset gets the usual tasks of its kind, to fill in.
    if (!asset && withTasks) {
      for (const p of presets(f.kind)) a = await api.post<Asset>(`${base(a.id)}/tasks`, { title: p.title, months: p.months ?? 0, km: p.km ?? 0 });
    }
    return a;
  }, { success: asset ? tr("Saved") : tr("Added to the logbook"), onDone: onSaved });
  const vehicle = isVehicle(f.kind);
  const sugg = presets(f.kind);
  return (
    <Modal open onClose={onClose} title={asset ? tr("Edit \"{0}\"", asset.name) : tr("Add to the logbook")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f.name.trim()} loading={save.isPending} onClick={() => save.mutate()}>{asset ? tr("Save") : tr("Add")}</Button>
    </>}>
      <div className="space-y-4">
        {!asset && (
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-5" role="radiogroup" aria-label={tr("What is it?")}>
            {KINDS.map((k) => (
              <button key={k} type="button" role="radio" aria-checked={f.kind === k} onClick={() => setF({ ...f, kind: k })}
                className={cx("flex flex-col items-center gap-1 rounded-xl border px-2 py-2.5 text-center text-[12px]", f.kind === k ? "border-accent bg-accent-soft text-accent" : "border-line hover:bg-panel-2")}>
                {(() => { const I = KIND_ICON[k]; return <I size={20} />; })()}
                <span className="leading-tight">{kindLabel(k)}</span>
              </button>
            ))}
          </div>
        )}
        <Field label={tr("Name")} hint={vehicle ? tr("For example: Family car, Clio") : tr("For example: Gas boiler, Washing machine")}>
          <Input value={f.name} maxLength={120} autoFocus onChange={(e) => setF({ ...f, name: e.target.value })} />
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("Brand and model")}><Input value={f.model} maxLength={120} onChange={(e) => setF({ ...f, model: e.target.value })} /></Field>
          <Field label={tr("Year")}><Input type="number" inputMode="numeric" min={1900} max={2100} value={f.year} onChange={(e) => setF({ ...f, year: e.target.value })} /></Field>
          {vehicle && <Field label={tr("Number plate")}><Input value={f.plate} maxLength={20} onChange={(e) => setF({ ...f, plate: e.target.value })} /></Field>}
          <Field label={vehicle ? tr("Bought on") : tr("Installed or bought on")}><Input type="date" value={f.since} onChange={(e) => setF({ ...f, since: e.target.value })} /></Field>
        </div>
        <Field label={tr("Notes")} hint={tr("Serial number, contract, phone number of the repairer…")}>
          <textarea className="input min-h-[70px] w-full" maxLength={4000} value={f.notes} onChange={(e) => setF({ ...f, notes: e.target.value })} />
        </Field>
        {!asset && sugg.length > 0 && (
          <Checkbox checked={withTasks} onChange={setWithTasks} label={tr("Add the usual reminders: {0}", sugg.map((p) => p.title).join(", "))} />
        )}
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function EventModal({ asset, event, task, currency, onClose }: { asset: Asset; event?: UpkeepEvent; task?: UpkeepTask; currency: string; onClose: () => void }) {
  const [f, setF] = useState({
    date: event?.date ?? today(), title: event?.title ?? "", task: event?.task ?? task?.id ?? "", cost: costInput(event?.cost),
    km: event?.km ? String(event.km) : "", provider: event?.provider ?? "", notes: event?.notes ?? "",
  });
  const [files, setFiles] = useState<File[]>([]);
  const fileInput = useRef<HTMLInputElement>(null);
  const camInput = useRef<HTMLInputElement>(null);
  const cost = parseCost(f.cost);
  const vehicle = isVehicle(asset.kind);
  const save = useAction(async () => {
    const body = { ...f, cost: cost ?? 0, km: Number(f.km) || 0 };
    const a = event ? await api.put<Asset>(`${base(asset.id)}/events/${event.id}`, body) : await api.post<Asset>(`${base(asset.id)}/events`, body);
    const eid = event?.id ?? a.events.find((e) => !asset.events.some((x) => x.id === e.id))?.id;
    for (const file of files) await uploadFile(asset.id, file, eid);
    return a;
  }, { success: tr("Saved"), onDone: onClose });
  const add = (l: FileList | null) => l && setFiles((x) => [...x, ...Array.from(l)]);
  return (
    <Modal open onClose={onClose} title={event ? tr("Edit the entry") : tr("Add to the history")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={(!f.title.trim() && !f.task) || cost === null || !f.date} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        {asset.tasks.length > 0 && (
          <Field label={tr("Reminder it settles")} hint={tr("The next date of this reminder counts from this entry.")}>
            <Select value={f.task} onChange={(e) => setF({ ...f, task: e.target.value })}>
              <option value="">{tr("None (repair, other work)")}</option>
              {asset.tasks.map((t) => <option key={t.id} value={t.id}>{t.title}</option>)}
            </Select>
          </Field>
        )}
        <Field label={tr("Work done")}>
          <Input value={f.title} maxLength={120} placeholder={asset.tasks.find((t) => t.id === f.task)?.title ?? tr("For example: Brake pads replaced")} onChange={(e) => setF({ ...f, title: e.target.value })} />
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("Date")}><Input type="date" value={f.date} max="2100-12-31" onChange={(e) => setF({ ...f, date: e.target.value })} /></Field>
          <Field label={tr("Cost ({0})", currency)} hint={cost === null ? <span className="text-danger">{tr("Write an amount, for example 89.90")}</span> : undefined}>
            <Input inputMode="decimal" value={f.cost} placeholder="0" onChange={(e) => setF({ ...f, cost: e.target.value })} />
          </Field>
          {vehicle && <Field label={tr("Mileage (km)")}><Input type="number" inputMode="numeric" min={0} value={f.km} placeholder={asset.mileage ? String(asset.mileage.km) : ""} onChange={(e) => setF({ ...f, km: e.target.value })} /></Field>}
          <Field label={tr("Done by")}><Input value={f.provider} maxLength={120} placeholder={tr("Garage, plumber, myself…")} onChange={(e) => setF({ ...f, provider: e.target.value })} /></Field>
        </div>
        <Field label={tr("Notes")}><textarea className="input min-h-[60px] w-full" maxLength={4000} value={f.notes} onChange={(e) => setF({ ...f, notes: e.target.value })} /></Field>
        <div>
          <div className="mb-1.5 text-[13px] font-medium">{tr("Invoice or photos")}</div>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" icon={<Paperclip size={14} />} onClick={() => fileInput.current?.click()}>{tr("Attach a file")}</Button>
            <Button size="sm" icon={<Camera size={14} />} onClick={() => camInput.current?.click()}>{tr("Take a photo")}</Button>
          </div>
          <input ref={fileInput} type="file" multiple hidden accept="image/*,application/pdf" onChange={(e) => { add(e.target.files); e.target.value = ""; }} />
          <input ref={camInput} type="file" hidden accept="image/*" capture="environment" onChange={(e) => { add(e.target.files); e.target.value = ""; }} />
          {files.length > 0 && (
            <ul className="mt-2 space-y-1 text-[12.5px]">
              {files.map((x, i) => (
                <li key={i} className="flex items-center gap-2"><FileText size={13} className="text-muted" /><span className="min-w-0 flex-1 truncate">{x.name}</span><span className="text-muted">{bytes(x.size)}</span>
                  <IconButton title={tr("Remove")} onClick={() => setFiles(files.filter((_, k) => k !== i))}><Trash2 size={13} /></IconButton></li>
              ))}
            </ul>
          )}
        </div>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function TaskModal({ asset, task, onClose }: { asset: Asset; task?: UpkeepTask; onClose: () => void }) {
  const [f, setF] = useState({
    title: task?.title ?? "", months: task?.months ? String(task.months) : "12", km: task?.km ? String(task.km) : "",
    lastDate: task?.lastDate ?? "", lastKm: task?.lastKm ? String(task.lastKm) : "", dueDate: task?.dueDate ?? "", remindDays: task?.remindDays ? String(task.remindDays) : "",
  });
  const vehicle = isVehicle(asset.kind);
  const save = useAction(() => {
    const body = { ...f, months: Number(f.months) || 0, km: Number(f.km) || 0, lastKm: Number(f.lastKm) || 0, remindDays: Number(f.remindDays) || 0 };
    return task ? api.put(`${base(asset.id)}/tasks/${task.id}`, body) : api.post(`${base(asset.id)}/tasks`, body);
  }, { success: tr("Saved"), onDone: onClose });
  const sugg = presets(asset.kind).filter((p) => !asset.tasks.some((t) => t.title === p.title));
  const ok = f.title.trim() && (Number(f.months) > 0 || Number(f.km) > 0 || f.dueDate);
  return (
    <Modal open onClose={onClose} title={task ? tr("Edit the reminder") : tr("New reminder")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!ok} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        {!task && sugg.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {sugg.map((p) => (
              <button key={p.title} type="button" onClick={() => setF({ ...f, title: p.title, months: p.months ? String(p.months) : "", km: p.km ? String(p.km) : "" })}
                className={cx("rounded-full border px-3 py-1 text-[12.5px]", f.title === p.title ? "border-accent bg-accent-soft text-accent" : "border-line hover:bg-panel-2")}>{p.title}</button>
            ))}
          </div>
        )}
        <Field label={tr("What to do")}><Input value={f.title} maxLength={120} onChange={(e) => setF({ ...f, title: e.target.value })} /></Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("Every (months)")}><Input type="number" inputMode="numeric" min={0} max={240} value={f.months} onChange={(e) => setF({ ...f, months: e.target.value })} /></Field>
          {vehicle && <Field label={tr("Or every (km)")} hint={tr("Whichever comes first.")}><Input type="number" inputMode="numeric" min={0} value={f.km} onChange={(e) => setF({ ...f, km: e.target.value })} /></Field>}
          <Field label={tr("Last done on")} hint={tr("Leave empty if you do not know: the next entry of the history will count.")}>
            <Input type="date" value={f.lastDate} onChange={(e) => setF({ ...f, lastDate: e.target.value })} />
          </Field>
          {vehicle && Number(f.km) > 0 && <Field label={tr("At (km)")}><Input type="number" inputMode="numeric" min={0} value={f.lastKm} onChange={(e) => setF({ ...f, lastKm: e.target.value })} /></Field>}
        </div>
        <Details label={tr("More options")}>
          <div className="grid gap-3 pt-2 sm:grid-cols-2">
            <Field label={tr("Next due on (fixed date)")} hint={tr("For a first time, like the first MOT of a new car.")}>
              <Input type="date" value={f.dueDate} onChange={(e) => setF({ ...f, dueDate: e.target.value })} />
            </Field>
            <Field label={tr("Remind me (days before)")}><Input type="number" inputMode="numeric" min={1} max={365} placeholder="30" value={f.remindDays} onChange={(e) => setF({ ...f, remindDays: e.target.value })} /></Field>
          </div>
        </Details>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function ReadingModal({ asset, onClose }: { asset: Asset; onClose: () => void }) {
  const [date, setDate] = useState(today());
  const [value, setValue] = useState("");
  const save = useAction(() => api.post(`${base(asset.id)}/readings`, { date, km: Number(value) }), { success: tr("Mileage saved"), onDone: onClose });
  const low = asset.mileage && Number(value) > 0 && Number(value) < asset.mileage.km && date >= asset.mileage.date;
  return (
    <Modal open onClose={onClose} title={tr("Update the mileage")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!(Number(value) > 0) || !date} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <Field label={tr("Mileage on the dashboard (km)")} hint={low ? <span className="text-warn">{tr("Lower than the last one ({0}): check the number.", km(asset.mileage!.km))}</span> : undefined}>
          <Input type="number" inputMode="numeric" min={0} autoFocus value={value} onChange={(e) => setValue(e.target.value)} />
        </Field>
        <Field label={tr("Date")}><Input type="date" value={date} onChange={(e) => setDate(e.target.value)} /></Field>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function ShareModal({ asset, onClose }: { asset: Asset; onClose: () => void }) {
  const people = useQuery({ queryKey: ["upkeep-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/upkeep/people") });
  const [users, setUsers] = useState<string[]>(asset.share.users);
  const [groups, setGroups] = useState<string[]>(asset.share.groups);
  const [edit, setEdit] = useState(!!asset.share.edit);
  const save = useAction(() => api.put(`${base(asset.id)}/share`, { users, groups, edit }), { success: tr("Sharing saved"), onDone: onClose });
  const toggle = (l: string[], set: (v: string[]) => void, x: string) => set(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", asset.name)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Choose who sees this logbook and gets its reminders. Only you can delete it or change who has it.")}</p>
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
              <option value="read">{tr("Read only")}</option>
              <option value="edit">{tr("Read and add work, reminders and mileage")}</option>
            </Select>
          </Field>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["upkeep-settings"], queryFn: () => api.get<UpkeepSettings>("/api/upkeep/settings") });
  const [f, setF] = useState<UpkeepSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/upkeep/settings", f), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Upkeep settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("Upkeep app turned on")} hint={tr("Turned off, it leaves everyone's menus and sends no reminders; the logbooks are kept.")} />
          <Field label={tr("Currency of the costs")} hint={tr("A three-letter code: EUR, CHF, GBP, USD…")}>
            <Input value={f.currency} maxLength={3} onChange={(e) => setF({ ...f, currency: e.target.value.toUpperCase() })} />
          </Field>
          <Field label={tr("Space for the logbook of each account (MB)")} hint={tr("Invoices and photos included.")}>
            <Input type="number" min={1} value={f.quotaMb} onChange={(e) => setF({ ...f, quotaMb: Number(e.target.value) })} />
          </Field>
          <Field label={tr("Largest invoice or photo (MB)")}>
            <Input type="number" min={1} max={1024} value={f.fileMb} onChange={(e) => setF({ ...f, fileMb: Number(e.target.value) })} />
          </Field>
          <p className="text-[12px] text-muted">{trn(f.count, "{0} item in the logbooks of this NAS.", "{0} items in the logbooks of this NAS.", f.count)} {tr("They are saved with the configuration backup when it includes the secrets (encrypted), without the invoice files.")}</p>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- One asset ---------- */

type Tab = "tasks" | "history" | "files" | "mileage";
type Dialog = { k: "edit" } | { k: "share" } | { k: "reading" } | { k: "task"; task?: UpkeepTask } | { k: "event"; event?: UpkeepEvent; task?: UpkeepTask } | null;

function AssetView({ id, currency, onBack }: { id: string; currency: string; onBack: () => void }) {
  const qc = useQueryClient();
  const { confirm, toast } = useUI();
  const q = useQuery({ queryKey: ["upkeep-asset", id], queryFn: () => api.get<Asset>(base(id)), staleTime: 0 });
  const [tab, setTab] = useState<Tab>("tasks");
  const [dialog, setDialog] = useState<Dialog>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const [uploading, setUploading] = useState(false);
  const a = q.data;
  const refresh = () => qc.invalidateQueries({ queryKey: ["upkeep"] }).then(() => qc.invalidateQueries({ queryKey: ["upkeep-asset", id] }));
  const remove = async (what: string, path: string, text: string) => {
    if (!(await confirm({ title: what, text, confirm: tr("Delete"), danger: true }))) return false;
    try {
      await api.del(path);
      void refresh();
      return true;
    } catch (e) {
      toast(srv((e as Error).message), "error");
      return false;
    }
  };
  const upload = async (l: FileList | null) => {
    if (!l || !a) return;
    setUploading(true);
    try {
      for (const f of Array.from(l)) await uploadFile(a.id, f);
      toast(tr("Saved"));
    } catch (e) {
      toast(srv((e as Error).message), "error");
    } finally {
      setUploading(false);
      void refresh();
    }
  };
  const byYear = useMemo(() => Object.entries(a?.costs.byYear ?? {}).sort((x, y) => y[0].localeCompare(x[0])), [a]);

  if (q.isLoading) return <Spinner />;
  if (!a) return <div className="space-y-3"><Button icon={<ArrowLeft size={16} />} onClick={onBack}>{tr("Back")}</Button><ErrorBox error={q.error} /></div>;
  const vehicle = isVehicle(a.kind);
  const fileOf = (eid: string) => a.files.filter((f) => f.event === eid);
  const tabs: { id: Tab; label: ReactNode }[] = [
    { id: "tasks", label: <>{tr("Reminders")}{a.late + a.soon > 0 && <Badge tone={a.late ? "danger" : "warn"}>{a.late + a.soon}</Badge>}</> },
    { id: "history", label: tr("History") },
    { id: "files", label: tr("Invoices") },
  ];
  if (vehicle) tabs.push({ id: "mileage", label: tr("Mileage") });

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <IconButton title={tr("Back")} onClick={onBack}><ArrowLeft size={18} /></IconButton>
        <KindIcon kind={a.kind} size={20} />
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-[20px] font-semibold">{a.name}</h1>
          <div className="text-[12.5px] text-muted">
            {[kindLabel(a.kind), a.model, a.year || "", a.plate].filter(Boolean).join(" · ")}
            {!a.mine && <> · {tr("by {0}", a.owner)}</>}
          </div>
        </div>
        <div className="flex flex-wrap gap-1">
          {a.mine && <IconButton title={tr("Share")} onClick={() => setDialog({ k: "share" })}><Share2 size={17} /></IconButton>}
          <a className="inline-flex h-8 w-8 items-center justify-center rounded-lg text-muted transition hover:bg-panel-2 hover:text-fg" href={`${base(a.id)}/export.csv?lang=${lang}`} title={tr("Export the history (spreadsheet)")} aria-label={tr("Export the history (spreadsheet)")}><Download size={17} /></a>
          {a.canEdit && <IconButton title={tr("Edit")} onClick={() => setDialog({ k: "edit" })}><Pencil size={17} /></IconButton>}
          {a.mine && <IconButton title={tr("Delete")} onClick={async () => { if (await remove(tr("Delete \"{0}\"?", a.name), base(a.id), tr("Its history, reminders and invoices are deleted too."))) onBack(); }}><Trash2 size={17} /></IconButton>}
        </div>
      </div>

      <div className="grid gap-3 sm:grid-cols-3">
        <div className="card p-3.5">
          <div className="text-[12px] text-muted">{tr("Spent this year")}</div>
          <div className="text-[18px] font-semibold">{money(a.costs.thisYear, currency)}</div>
          <div className="text-[12px] text-muted">{tr("{0} in all", money(a.costs.total, currency))}</div>
        </div>
        <div className="card p-3.5">
          <div className="text-[12px] text-muted">{tr("Next")}</div>
          {a.next ? <><div className="truncate text-[15px] font-semibold">{a.next.title}</div><DueBadge d={a.next} /></> : <div className="text-[13px] text-muted">{tr("Nothing planned")}</div>}
        </div>
        {vehicle ? (
          <div className="card p-3.5">
            <div className="flex items-center justify-between text-[12px] text-muted"><span>{tr("Mileage")}</span>
              {a.canEdit && <button type="button" className="text-accent" onClick={() => setDialog({ k: "reading" })}>{tr("Update")}</button>}</div>
            <div className="text-[18px] font-semibold">{a.mileage ? km(a.mileage.km) : "—"}</div>
            <div className="text-[12px] text-muted">{a.mileage ? tr("on {0}", day(a.mileage.date)) : tr("Not entered yet")}{a.kmPerYear > 0 && <> · {tr("about {0} a year", km(a.kmPerYear))}</>}</div>
          </div>
        ) : (
          <div className="card p-3.5">
            <div className="text-[12px] text-muted">{tr("Last work")}</div>
            <div className="text-[15px] font-semibold">{a.lastDone ? day(a.lastDone) : "—"}</div>
            {a.since && <div className="text-[12px] text-muted">{tr("Since {0}", day(a.since))}</div>}
          </div>
        )}
      </div>
      {a.notes && <p className="card whitespace-pre-wrap p-3.5 text-[13px]">{a.notes}</p>}

      <Tabs tabs={tabs} value={tab} onChange={setTab} />

      {tab === "tasks" && (
        <div className="space-y-2">
          {a.tasks.length === 0 ? (
            <Empty icon={<Bell />} title={tr("No reminder yet")} text={tr("Add what must be done regularly: you get a reminder on your phone before it is due.")}
              action={a.canEdit ? <Button variant="primary" icon={<Plus size={16} />} onClick={() => setDialog({ k: "task" })}>{tr("New reminder")}</Button> : undefined} />
          ) : (
            <>
              <ul className="card divide-y divide-line">
                {a.tasks.map((t) => (
                  <li key={t.id} className="flex flex-wrap items-center gap-3 px-3.5 py-3">
                    <div className="min-w-0 flex-1">
                      <div className="font-medium">{t.title}</div>
                      <div className="text-[12px] text-muted">
                        {[every(t), t.due.lastDate && tr("last done on {0}", day(t.due.lastDate)), t.due.date && tr("next on {0}", day(t.due.date)), t.due.km ? tr("or at {0}", km(t.due.km)) : ""].filter(Boolean).join(" · ")}
                      </div>
                    </div>
                    <DueBadge d={t.due} />
                    {a.canEdit && (
                      <div className="flex gap-1">
                        <Button size="sm" icon={<Check size={14} />} onClick={() => setDialog({ k: "event", task: t })}>{tr("Done")}</Button>
                        <IconButton title={tr("Edit")} onClick={() => setDialog({ k: "task", task: t })}><Pencil size={15} /></IconButton>
                        <IconButton title={tr("Delete")} onClick={() => remove(tr("Delete the reminder \"{0}\"?", t.title), `${base(a.id)}/tasks/${t.id}`, tr("The history keeps the work already done."))}><Trash2 size={15} /></IconButton>
                      </div>
                    )}
                  </li>
                ))}
              </ul>
              {a.canEdit && <Button icon={<Plus size={16} />} onClick={() => setDialog({ k: "task" })}>{tr("New reminder")}</Button>}
            </>
          )}
        </div>
      )}

      {tab === "history" && (
        <div className="space-y-2">
          {a.canEdit && <Button variant="primary" icon={<Plus size={16} />} onClick={() => setDialog({ k: "event" })}>{tr("Add to the history")}</Button>}
          {a.events.length === 0 ? (
            <Empty icon={<Wrench />} title={tr("Nothing in the history yet")} text={tr("Write down each service, repair or check with its cost and invoice: handy for the next one, and when you sell.")} />
          ) : (
            <>
              <ul className="card divide-y divide-line">
                {a.events.map((e) => (
                  <li key={e.id} className="flex flex-wrap items-start gap-3 px-3.5 py-3">
                    <div className="w-24 shrink-0 text-[12.5px] text-muted">{day(e.date)}</div>
                    <div className="min-w-0 flex-1">
                      <div className="font-medium">{e.title}</div>
                      <div className="text-[12px] text-muted">{[e.provider, e.km ? km(e.km) : "", e.by !== a.owner ? tr("added by {0}", e.by) : ""].filter(Boolean).join(" · ")}</div>
                      {e.notes && <div className="mt-1 whitespace-pre-wrap text-[12.5px]">{e.notes}</div>}
                      {fileOf(e.id).length > 0 && (
                        <div className="mt-1 flex flex-wrap gap-2">
                          {fileOf(e.id).map((f) => <a key={f.id} href={`${base(a.id)}/files/${f.id}`} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-[12px] text-accent underline"><Receipt size={12} />{f.name}</a>)}
                        </div>
                      )}
                    </div>
                    {e.cost ? <div className="text-[13.5px] font-medium">{money(e.cost, currency)}</div> : null}
                    {a.canEdit && (
                      <div className="flex gap-1">
                        <IconButton title={tr("Edit")} onClick={() => setDialog({ k: "event", event: e })}><Pencil size={15} /></IconButton>
                        <IconButton title={tr("Delete")} onClick={() => remove(tr("Delete this entry?"), `${base(a.id)}/events/${e.id}`, tr("Its invoices stay in the Invoices tab."))}><Trash2 size={15} /></IconButton>
                      </div>
                    )}
                  </li>
                ))}
              </ul>
              {byYear.length > 0 && (
                <div className="flex flex-wrap gap-x-4 gap-y-1 text-[12.5px] text-muted">
                  {byYear.map(([y, c]) => <span key={y}>{y}: <span className="font-medium text-fg">{money(c, currency)}</span></span>)}
                </div>
              )}
            </>
          )}
        </div>
      )}

      {tab === "files" && (
        <div className="space-y-2">
          {a.canEdit && (
            <>
              <Button icon={<Paperclip size={16} />} loading={uploading} onClick={() => fileInput.current?.click()}>{tr("Add an invoice or a photo")}</Button>
              <input ref={fileInput} type="file" multiple hidden accept="image/*,application/pdf" onChange={(e) => { void upload(e.target.files); e.target.value = ""; }} />
            </>
          )}
          {a.files.length === 0 ? (
            <Empty icon={<Receipt />} title={tr("No invoice yet")} text={tr("Keep the invoices and the photos of the nameplate here (PDF or picture).")} />
          ) : (
            <ul className="card divide-y divide-line">
              {a.files.map((f) => {
                const ev = a.events.find((e) => e.id === f.event);
                return (
                  <li key={f.id} className="flex items-center gap-3 px-3.5 py-2.5">
                    <FileText size={16} className="shrink-0 text-muted" />
                    <a href={`${base(a.id)}/files/${f.id}`} target="_blank" rel="noopener noreferrer" className="min-w-0 flex-1 truncate text-[13.5px] text-accent hover:underline">{f.name}</a>
                    <span className="hidden text-[12px] text-muted sm:inline">{ev ? `${day(ev.date)} · ${ev.title}` : ""}</span>
                    <span className="text-[12px] text-muted">{bytes(f.size)}</span>
                    {a.canEdit && <IconButton title={tr("Delete")} onClick={() => remove(tr("Delete \"{0}\"?", f.name), `${base(a.id)}/files/${f.id}`, tr("The file is deleted from the NAS."))}><Trash2 size={15} /></IconButton>}
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      )}

      {tab === "mileage" && (
        <div className="space-y-2">
          {a.canEdit && <Button variant="primary" icon={<Gauge size={16} />} onClick={() => setDialog({ k: "reading" })}>{tr("Update the mileage")}</Button>}
          {a.readings.length === 0 ? (
            <Empty icon={<Gauge />} title={tr("No mileage yet")} text={tr("Enter the mileage from time to time: the reminders by kilometres then know when they come.")} />
          ) : (
            <ul className="card divide-y divide-line">
              {[...a.readings].reverse().map((r) => (
                <li key={r.date} className="flex items-center gap-3 px-3.5 py-2.5 text-[13.5px]">
                  <span className="w-28 text-muted">{day(r.date)}</span>
                  <span className="flex-1 font-medium">{km(r.km)}</span>
                  {a.canEdit && <IconButton title={tr("Delete")} onClick={() => remove(tr("Delete this mileage?"), `${base(a.id)}/readings/${r.date}`, km(r.km))}><Trash2 size={15} /></IconButton>}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      {dialog?.k === "edit" && <AssetModal asset={a} onClose={() => setDialog(null)} onSaved={() => { setDialog(null); void refresh(); }} />}
      {dialog?.k === "share" && <ShareModal asset={a} onClose={() => setDialog(null)} />}
      {dialog?.k === "reading" && <ReadingModal asset={a} onClose={() => setDialog(null)} />}
      {dialog?.k === "task" && <TaskModal asset={a} task={dialog.task} onClose={() => setDialog(null)} />}
      {dialog?.k === "event" && <EventModal asset={a} event={dialog.event} task={dialog.task} currency={currency} onClose={() => setDialog(null)} />}
    </div>
  );
}

/* ---------- Page ---------- */

function AssetCard({ a, currency, onOpen }: { a: AssetSummary; currency: string; onOpen: () => void }) {
  return (
    <button type="button" onClick={onOpen} className="card flex w-full flex-col gap-2 p-3.5 text-left hover:border-accent">
      <div className="flex items-center gap-3">
        <KindIcon kind={a.kind} />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5"><span className="truncate font-semibold">{a.name}</span>{(a.shared || !a.mine) && <Users size={12} className="shrink-0 text-muted" aria-label={tr("Shared")} />}</div>
          <div className="truncate text-[12px] text-muted">{[a.model || kindLabel(a.kind), a.plate, !a.mine ? tr("by {0}", a.owner) : ""].filter(Boolean).join(" · ")}</div>
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[12.5px]">
        {a.next ? <span className="flex min-w-0 items-center gap-1.5"><span className="truncate">{a.next.title}</span><DueBadge d={a.next} /></span> : <span className="text-muted">{tr("Nothing planned")}</span>}
      </div>
      <div className="flex flex-wrap gap-x-3 text-[12px] text-muted">
        {a.mileage && <span><Gauge size={12} className="mr-0.5 inline" />{km(a.mileage.km)}</span>}
        {a.costs.thisYear > 0 && <span>{tr("{0} this year", money(a.costs.thisYear, currency))}</span>}
        {a.entries > 0 && <span>{trn(a.entries, "{0} entry", "{0} entries", a.entries)}</span>}
      </div>
    </button>
  );
}

export default function UpkeepPage({ me }: { me: Me }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState<string | null>(() => new URLSearchParams(location.search).get("a"));
  // Opened from the global search.
  useItemIntent("upkeep", setOpen);
  const [adding, setAdding] = useState(false);
  const [settings, setSettings] = useState(false);
  const list = useQuery({ queryKey: ["upkeep"], queryFn: () => api.get<UpkeepList>("/api/upkeep"), refetchInterval: 60_000 });
  const admin = me.role === "admin";

  // The open asset is in the address (?a=), so a link or a reminder opens it.
  useEffect(() => {
    const u = new URL(location.href);
    if (open) u.searchParams.set("a", open); else u.searchParams.delete("a");
    if (u.href !== location.href) history.replaceState(history.state, "", u);
  }, [open]);

  if (list.error instanceof ApiError && list.error.status === 403) {
    return (
      <div>
        <PageHeader title={tr("Upkeep")} icon={<Wrench size={20} />} />
        <Empty icon={<Wrench />} title={tr("The Upkeep app is turned off")} text={admin ? tr("Turn it on to let everyone keep the logbook of the house and the cars.") : tr("An administrator turned it off.")}
          action={admin ? <Button variant="primary" onClick={async () => { await api.put("/api/upkeep/settings", { off: false }); void qc.invalidateQueries(); }}>{tr("Turn on")}</Button> : undefined} />
      </div>
    );
  }
  const data = list.data;
  const currency = data?.currency ?? "EUR";

  if (open) return <AssetView key={open} id={open} currency={currency} onBack={() => setOpen(null)} />;

  return (
    <div className="space-y-5">
      <PageHeader title={tr("Upkeep")} subtitle={tr("The maintenance logbook of the house and the cars, with reminders.")} icon={<Wrench size={20} />} actions={<>
        {admin && <IconButton title={tr("Upkeep settings")} onClick={() => setSettings(true)}><Settings size={17} /></IconButton>}
        <Button variant="primary" icon={<Plus size={16} />} onClick={() => setAdding(true)}>{tr("Add")}</Button>
      </>} />
      {list.isLoading ? <Spinner /> : !data ? <ErrorBox error={list.error} /> : data.assets.length === 0 ? (
        <Empty icon={<Wrench />} title={tr("Nothing in the logbook yet")}
          text={tr("Add your car, your boiler or your washing machine: write down each service with its invoice, and get a reminder before the MOT, the yearly boiler service or the chimney sweeping.")}
          action={<Button variant="primary" icon={<Plus size={16} />} onClick={() => setAdding(true)}>{tr("Add to the logbook")}</Button>} />
      ) : (
        <>
          {data.due.length > 0 && (
            <section className="card p-0">
              <h2 className="flex items-center gap-2 border-b border-line px-3.5 py-2.5 text-[14px] font-semibold"><Bell size={15} />{tr("Coming up")}</h2>
              <ul className="divide-y divide-line">
                {data.due.map((d) => (
                  <li key={d.asset + d.task}>
                    <button type="button" onClick={() => setOpen(d.asset)} className="flex w-full items-center gap-3 px-3.5 py-2.5 text-left hover:bg-panel-2">
                      <KindIcon kind={d.kind} size={15} />
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-[13.5px] font-medium">{d.title}</div>
                        <div className="truncate text-[12px] text-muted">{[d.name, d.date ? day(d.date) : d.km ? km(d.km) : ""].filter(Boolean).join(" · ")}</div>
                      </div>
                      <DueBadge d={d} />
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          )}
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
            {data.assets.map((a) => <AssetCard key={a.id} a={a} currency={currency} onOpen={() => setOpen(a.id)} />)}
          </div>
          <div className="flex flex-wrap justify-between gap-2 text-[12px] text-muted">
            <span>{tr("Spent this year: {0}", money(data.spentThisYear, currency))}</span>
            {data.space.limit > 0 && <span>{tr("{0} of {1} used", bytes(data.space.used), bytes(data.space.limit))}</span>}
          </div>
        </>
      )}
      {adding && <AssetModal onClose={() => setAdding(false)} onSaved={(a) => { setAdding(false); void qc.invalidateQueries({ queryKey: ["upkeep"] }); setOpen(a.id); }} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}
