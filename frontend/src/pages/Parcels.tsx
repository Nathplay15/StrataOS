// The Parcels app (api/h_parcels.go): paste a tracking number, the carrier
// is recognised; StrataOS follows the delivery by itself when the carrier
// offers a public tracking service (Chronopost), otherwise it keeps a link
// to the carrier's page and a status the user sets. Tells the family when
// a parcel arrives; private or shared with people or groups.
import { useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Archive, ArchiveRestore, CircleHelp, ExternalLink, MapPin, PackageCheck, PackageSearch, Pencil, Plus, RefreshCw, Settings, Share2, Trash2, TriangleAlert, Truck, Users,
} from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { ago, cx, dateTime } from "../lib/format";
import { srv, tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import {
  groups, lastEvent, needsYou, normalize, parcelName, spaced, statusLabel, statusTone, step, STATUSES, timeline, validNumber, type Parcel, type ParcelStatus,
} from "../lib/parcels";
import { Badge, Button, Checkbox, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Stat, Switch, Tabs, useUI } from "../components/ui";

interface Carrier { id: string; name: string; auto: boolean }
interface ParcelList { parcels: Parcel[]; archived: number; fetch: boolean; carriers: Carrier[] }
interface ParcelsSettings { off: boolean; noFetch: boolean; count: number }

const carrierName = (c: Carrier) => (c.id === "other" ? tr("Other carrier") : c.name);

/** What the app can do with a carrier, in plain words. */
function carrierHint(c: Carrier | undefined, fetch: boolean): string {
  if (!c) return "";
  if (c.auto) return tr("StrataOS follows this parcel by itself and tells you when it arrives.");
  if (c.id === "other") return tr("StrataOS cannot ask this carrier: add the address of its tracking page if you have it, and set the status yourself.");
  if (!fetch) return tr("Automatic checks are turned off on this NAS: open the carrier's page and set the status yourself.");
  return tr("{0} does not let StrataOS read its tracking without an account: open its page with the button and set the status yourself.", c.name);
}

function StatusIcon({ s, size = 18 }: { s: ParcelStatus; size?: number }) {
  switch (s) {
    case "delivered": return <PackageCheck size={size} />;
    case "out": case "transit": return <Truck size={size} />;
    case "pickup": return <MapPin size={size} />;
    case "problem": case "returned": return <TriangleAlert size={size} />;
    case "unknown": return <CircleHelp size={size} />;
    default: return <PackageSearch size={size} />;
  }
}

/** The four steps of a delivery, as a small bar. */
function Steps({ s }: { s: ParcelStatus }) {
  const n = step(s);
  const labels = [tr("Announced"), tr("On its way"), s === "pickup" ? tr("Ready to collect") : tr("Out for delivery"), tr("Delivered")];
  if (n < 0) return null;
  return (
    <div className="flex gap-1" aria-label={statusLabel(s)}>
      {labels.map((l, i) => <span key={i} title={l} className={cx("h-1.5 flex-1 rounded-full", i < n ? (n === 4 ? "bg-ok" : "bg-accent") : "bg-panel-2")} />)}
    </div>
  );
}

/* ---------- Adding a parcel ---------- */

function AddParcel({ carriers, fetch, onDone }: { carriers: Carrier[]; fetch: boolean; onDone: () => void }) {
  const [number, setNumber] = useState("");
  const [carrier, setCarrier] = useState("");
  const [picked, setPicked] = useState(false);
  const [label, setLabel] = useState("");
  const [link, setLink] = useState("");
  const n = normalize(number);
  const ok = validNumber(number);
  const detect = useQuery({
    queryKey: ["parcels-detect", n], enabled: ok, staleTime: 60_000,
    queryFn: () => api.get<{ carriers: string[] }>(`/api/parcels/detect?number=${encodeURIComponent(n)}`),
  });
  const guesses = useMemo(() => (ok ? detect.data?.carriers ?? [] : []), [ok, detect.data]);
  useEffect(() => { if (!picked) setCarrier(guesses[0] ?? ""); }, [guesses, picked]);
  const c = carriers.find((x) => x.id === carrier);
  const add = useAction(() => api.post<Parcel>("/api/parcels", { number: n, carrier: carrier || "other", label, link: carrier === "other" ? link : "" }), {
    success: tr("Parcel added"),
    onDone: () => { setNumber(""); setLabel(""); setLink(""); setPicked(false); onDone(); },
  });
  return (
    <form className="card space-y-3 p-4" onSubmit={(e) => { e.preventDefault(); if (ok) add.mutate(); }}>
      <div className="grid gap-3 md:grid-cols-[2fr_1fr]">
        <Field label={tr("Tracking number")} hint={tr("Paste it from the email or text message of the shop or the carrier.")}>
          <Input value={number} autoComplete="off" spellCheck={false} placeholder="6A12345678901" onChange={(e) => setNumber(e.target.value)} />
        </Field>
        <Field label={tr("What is it? (optional)")}>
          <Input value={label} maxLength={120} placeholder={tr("Shoes for Léa")} onChange={(e) => setLabel(e.target.value)} />
        </Field>
      </div>
      {number.trim() !== "" && !ok && <p className="text-warn text-[12.5px]">{tr("This does not look like a tracking number (6 to 40 letters and digits).")}</p>}
      {ok && (
        <div className="grid gap-3 md:grid-cols-[1fr_2fr] md:items-start">
          <Field label={tr("Carrier")} hint={!guesses.length && !detect.isLoading ? tr("Not recognised: choose it.") : undefined}>
            <Select value={carrier} onChange={(e) => { setCarrier(e.target.value); setPicked(true); }}>
              <option value="">{tr("Choose…")}</option>
              {guesses.length > 0 && <optgroup label={tr("Likely")}>{guesses.map((id) => { const x = carriers.find((y) => y.id === id); return x ? <option key={id} value={id}>{carrierName(x)}</option> : null; })}</optgroup>}
              <optgroup label={tr("All carriers")}>{carriers.map((x) => <option key={x.id} value={x.id}>{carrierName(x)}</option>)}</optgroup>
            </Select>
          </Field>
          <div className="space-y-2 text-[13px] md:pt-6">
            {c && <p className={c.auto && fetch ? "text-ok" : "text-muted"}>{carrierHint(c, fetch)}</p>}
            {carrier === "other" && (
              <Input value={link} placeholder="https://…" aria-label={tr("Tracking page (optional)")} onChange={(e) => setLink(e.target.value)} />
            )}
          </div>
        </div>
      )}
      <ErrorBox error={add.error} />
      <div className="flex justify-end">
        <Button type="submit" variant="primary" icon={<Plus size={15} />} disabled={!ok || !carrier} loading={add.isPending}>{tr("Follow this parcel")}</Button>
      </div>
    </form>
  );
}

/* ---------- One parcel ---------- */

function ParcelCard({ p, simple, onOpen, onRefresh, refreshing }: { p: Parcel; simple: boolean; onOpen: () => void; onRefresh: () => void; refreshing: boolean }) {
  const last = lastEvent(p);
  const tone = statusTone(p.status);
  return (
    <div className="card space-y-2 p-3">
      <button type="button" onClick={onOpen} className="flex w-full items-start gap-3 text-left">
        <span className={cx("mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-lg",
          tone === "ok" ? "bg-ok/10 text-ok" : tone === "danger" ? "bg-danger/10 text-danger" : tone === "accent" ? "bg-accent-soft text-accent" : "bg-panel-2 text-muted")}>
          <StatusIcon s={p.status} />
        </span>
        <span className="min-w-0 flex-1">
          <span className="block truncate font-medium hover:underline">{parcelName(p)}</span>
          <span className="text-muted block truncate text-[12.5px]">{p.carrierName === "Other" ? tr("Other carrier") : p.carrierName}{p.label ? " · " + spaced(p.number) : ""}</span>
        </span>
        <Badge tone={tone}>{statusLabel(p.status)}</Badge>
      </button>
      <Steps s={p.status} />
      <div className="text-muted text-[12.5px]">
        {last ? (
          <span>{last.label}{last.place ? " — " + last.place : ""} · {ago(last.time)}</span>
        ) : p.manual ? (
          <span>{p.note || tr("Status set by hand")} · {ago(p.updated)}</span>
        ) : p.auto ? (
          <span>{p.lastCheck ? tr("The carrier has no news of this parcel yet.") : tr("Asking the carrier…")}</span>
        ) : (
          <span>{tr("Open the carrier's page to see where it is, then set the status.")}</span>
        )}
      </div>
      {p.auto && p.checkError && !simple && <p className="text-warn text-[12px]">{tr("Last check failed: {0}", srv(p.checkError))}</p>}
      <div className="flex flex-wrap items-center gap-1.5">
        {p.shared && p.mine && <span title={tr("Shared")}><Users size={13} className="text-muted" /></span>}
        {!p.mine && <Badge tone="accent">{p.owner}</Badge>}
        <span className="flex-1" />
        {p.link && (
          <a className="inline-flex items-center gap-1.5 rounded-lg border border-border px-2.5 py-1 text-[12.5px] hover:bg-panel-2" href={p.link} target="_blank" rel="noopener noreferrer">
            <ExternalLink size={13} />{tr("Carrier's page")}
          </a>
        )}
        {p.mine && p.auto && p.canRefresh && p.status !== "delivered" && (
          <IconButton title={tr("Check now")} onClick={onRefresh} disabled={refreshing}><RefreshCw size={14} className={refreshing ? "animate-spin" : ""} /></IconButton>
        )}
      </div>
    </div>
  );
}

function ParcelModal({ p, carriers, simple, onClose }: { p: Parcel; carriers: Carrier[]; simple: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const [tab, setTab] = useState<"news" | "edit" | "share">("news");
  const [status, setStatus] = useState<ParcelStatus>(p.status);
  const [note, setNote] = useState(p.manual ? p.note : "");
  const [f, setF] = useState({ number: p.number, carrier: p.carrier, label: p.label, link: p.carrier === "other" ? p.link : "" });
  const done = () => { void qc.invalidateQueries({ queryKey: ["parcels"] }); };
  const setSt = useAction(() => api.put<Parcel>(`/api/parcels/${p.id}/status`, { status, note }), { success: tr("Status saved"), onDone: () => { done(); onClose(); } });
  const save = useAction((archived: boolean) => api.put<Parcel>(`/api/parcels/${p.id}`, { ...f, archived }), { success: tr("Parcel saved"), onDone: () => { done(); onClose(); } });
  const del = useAction(() => api.del(`/api/parcels/${p.id}`), { success: tr("Parcel deleted"), onDone: () => { done(); onClose(); } });
  const events = timeline(p);
  const remove = async () => {
    const text = p.shared ? tr("The people it is shared with will no longer see it either.") : tr("Its tracking history is deleted.");
    if (await confirm({ title: tr("Stop following \"{0}\"?", parcelName(p)), text, confirm: tr("Delete"), danger: true })) del.mutate();
  };
  return (
    <Modal open onClose={onClose} wide title={<span className="flex items-center gap-2"><StatusIcon s={p.status} size={16} />{parcelName(p)}</span>} footer={
      p.mine ? <>
        <Button icon={<Trash2 size={14} />} onClick={() => void remove()} loading={del.isPending}>{tr("Delete")}</Button>
        <span className="flex-1" />
        <Button icon={p.archived ? <ArchiveRestore size={14} /> : <Archive size={14} />} onClick={() => save.mutate(!p.archived)} loading={save.isPending}>{p.archived ? tr("Back in the list") : tr("Archive this parcel")}</Button>
        <Button onClick={onClose}>{tr("Close")}</Button>
      </> : <Button onClick={onClose}>{tr("Close")}</Button>
    }>
      <div className="space-y-4 text-[13.5px]">
        {!p.mine && <Notice>{tr("{0} shares this parcel with you: you can follow it, not change it.", p.owner)}</Notice>}
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={statusTone(p.status)}>{statusLabel(p.status)}</Badge>
          <span className="font-mono text-[13px]">{spaced(p.number)}</span>
          <span className="text-muted">{p.carrierName === "Other" ? tr("Other carrier") : p.carrierName}</span>
          {p.link && <a className="text-accent inline-flex items-center gap-1 hover:underline" href={p.link} target="_blank" rel="noopener noreferrer"><ExternalLink size={13} />{tr("Carrier's page")}</a>}
        </div>
        {p.mine && (
          <Tabs value={tab} onChange={setTab} tabs={[
            { id: "news", label: tr("Where is it?") },
            { id: "edit", label: <span className="inline-flex items-center gap-1.5"><Pencil size={13} />{tr("Change")}</span> },
            { id: "share", label: <span className="inline-flex items-center gap-1.5"><Share2 size={13} />{tr("Share")}</span> },
          ]} />
        )}
        {tab === "news" && (
          <>
            {events.length > 0 ? (
              <ol className="space-y-2 border-l border-border pl-4">
                {events.map((e, i) => (
                  <li key={i} className="relative">
                    <span className={cx("absolute -left-[21px] top-1.5 h-2.5 w-2.5 rounded-full", i === 0 ? "bg-accent" : "bg-panel-2 border border-border")} />
                    <div className={i === 0 ? "font-medium" : ""}>{e.label}</div>
                    <div className="text-muted text-[12px]">{dateTime(e.time)}{e.place ? " · " + e.place : ""}</div>
                  </li>
                ))}
              </ol>
            ) : (
              <p className="text-muted">{p.auto ? tr("The carrier has no news of this parcel yet: StrataOS asks again later.") : tr("StrataOS cannot ask this carrier: open its page to see where the parcel is.")}</p>
            )}
            {p.manual && <p className="text-muted text-[12.5px]">{tr("Status set by hand on {0}", dateTime(p.updated))}{p.note ? " — " + p.note : ""}</p>}
            {p.mine && (
              <div className="card space-y-2 p-3">
                <div className="font-medium">{tr("Set the status yourself")}</div>
                <p className="text-muted text-[12.5px]">{p.auto ? tr("Useful when the carrier is late with its news; its next news replaces it.") : tr("Look at the carrier's page, then say where the parcel is: the people you share it with see it too.")}</p>
                <div className="grid gap-2 sm:grid-cols-[1fr_2fr_auto]">
                  <Select value={status} aria-label={tr("Status")} onChange={(e) => setStatus(e.target.value as ParcelStatus)}>
                    {STATUSES.map((s) => <option key={s} value={s}>{statusLabel(s)}</option>)}
                  </Select>
                  <Input value={note} maxLength={300} placeholder={tr("Note (optional): post office, neighbour…")} onChange={(e) => setNote(e.target.value)} />
                  <Button variant="primary" loading={setSt.isPending} onClick={() => setSt.mutate()}>{tr("Save")}</Button>
                </div>
                <ErrorBox error={setSt.error} />
              </div>
            )}
            {p.auto && !simple && (
              <Details label={tr("Automatic checks")}>
                <div className="text-muted space-y-1 text-[12.5px]">
                  <div>{tr("Last check: {0}", p.lastCheck ? dateTime(p.lastCheck) : tr("not yet"))}</div>
                  {p.nextCheck && <div>{tr("Next check: {0}", dateTime(p.nextCheck))}</div>}
                  {!p.nextCheck && p.status !== "delivered" && p.status !== "returned" && <div>{tr("No more automatic checks (archived, or followed for more than 60 days).")}</div>}
                  {p.checkError && <div className="text-warn">{tr("Last check failed: {0}", srv(p.checkError))}</div>}
                </div>
              </Details>
            )}
          </>
        )}
        {tab === "edit" && p.mine && (
          <div className="space-y-3">
            <Field label={tr("What is it? (optional)")}><Input value={f.label} maxLength={120} onChange={(e) => setF({ ...f, label: e.target.value })} /></Field>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={tr("Tracking number")} hint={tr("Changing the number or the carrier starts the tracking again.")}><Input value={f.number} spellCheck={false} onChange={(e) => setF({ ...f, number: e.target.value })} /></Field>
              <Field label={tr("Carrier")}>
                <Select value={f.carrier} onChange={(e) => setF({ ...f, carrier: e.target.value })}>
                  {carriers.map((x) => <option key={x.id} value={x.id}>{carrierName(x)}</option>)}
                </Select>
              </Field>
            </div>
            {f.carrier === "other" && <Field label={tr("Tracking page (optional)")}><Input value={f.link} placeholder="https://…" onChange={(e) => setF({ ...f, link: e.target.value })} /></Field>}
            <ErrorBox error={save.error} />
            <div className="flex justify-end"><Button variant="primary" disabled={!validNumber(f.number)} loading={save.isPending} onClick={() => save.mutate(p.archived)}>{tr("Save")}</Button></div>
          </div>
        )}
        {tab === "share" && p.mine && <SharePanel p={p} onDone={() => { done(); onClose(); }} />}
      </div>
    </Modal>
  );
}

function SharePanel({ p, onDone }: { p: Parcel; onDone: () => void }) {
  const people = useQuery({ queryKey: ["parcels-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/parcels/people") });
  const [users, setUsers] = useState<string[]>(p.share?.users ?? []);
  const [grps, setGroups] = useState<string[]>(p.share?.groups ?? []);
  const save = useAction(() => api.put(`/api/parcels/${p.id}`, { number: p.number, carrier: p.carrier, label: p.label, link: p.carrier === "other" ? p.link : "", archived: p.archived, share: { users, groups: grps } }), {
    success: tr("Sharing saved"), onDone,
  });
  const toggle = (l: string[], set: (v: string[]) => void, x: string) => set(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  if (people.isLoading) return <Spinner />;
  return (
    <div className="space-y-4">
      <p className="text-muted">{tr("Choose who in the family can follow this parcel; they are told when it arrives too. Only you can change it.")}</p>
      <Field label={tr("People")}>
        {people.data?.users.length ? (
          <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data.users.map((u) => <Checkbox key={u} checked={users.includes(u)} onChange={() => toggle(users, setUsers, u)} label={u} />)}</div>
        ) : <p className="text-muted text-[12.5px]">{tr("No other account on this NAS yet.")}</p>}
      </Field>
      {(people.data?.groups.length ?? 0) > 0 && (
        <Field label={tr("Groups")}>
          <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data!.groups.map((g) => <Checkbox key={g} checked={grps.includes(g)} onChange={() => toggle(grps, setGroups, g)} label={<span><Users size={12} className="mr-1 inline" />{g}</span>} />)}</div>
        </Field>
      )}
      <ErrorBox error={save.error} />
      <div className="flex justify-end"><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{users.length + grps.length === 0 ? tr("Keep private") : tr("Share")}</Button></div>
    </div>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const s = useQuery({ queryKey: ["parcels-settings"], queryFn: () => api.get<ParcelsSettings>("/api/parcels/settings") });
  const [f, setF] = useState<ParcelsSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/parcels/settings", { off: f!.off, noFetch: f!.noFetch }), {
    success: tr("Settings saved"),
    onDone: () => { void qc.invalidateQueries({ queryKey: ["ui"] }); void qc.invalidateQueries({ queryKey: ["parcels"] }); onClose(); },
  });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Parcels settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("App turned on")} hint={tr("Turned off, it leaves the menus of the users and checks nothing; nothing is deleted.")} />
          <Switch checked={!f.noFetch} disabled={f.off} onChange={(v) => setF({ ...f, noFetch: !v })} label={tr("Ask the carriers for news")}
            hint={tr("Only carriers with a public tracking service (Chronopost) are asked, gently: the tracking number is sent to them, nothing else. Turned off, every status is set by hand.")} />
          <p className="text-muted">{trn(f.count, "{0} parcel on this NAS.", "{0} parcels on this NAS.", f.count)}</p>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Page ---------- */

type View = "current" | "done" | "archived";

export default function ParcelsPage({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const simple = simpleMode(ui);
  const qc = useQueryClient();
  const { toast } = useUI();
  const [view, setView] = useState<View>("current");
  const list = useQuery({
    queryKey: ["parcels", view === "archived"], refetchInterval: 120_000,
    queryFn: () => api.get<ParcelList>(view === "archived" ? "/api/parcels?archived=1" : "/api/parcels"),
  });
  const [open, setOpen] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [settings, setSettings] = useState(false);
  const [refreshing, setRefreshing] = useState<string | null>(null);
  const admin = me.role === "admin";
  const parcels = useMemo(() => list.data?.parcels ?? [], [list.data]);
  const carriers = list.data?.carriers ?? [];
  const fetch = list.data?.fetch ?? true;
  const { active, done } = groups(parcels);
  const urgent = needsYou(active);
  const current = open ? parcels.find((p) => p.id === open) ?? null : null;
  const shown = view === "current" ? active : view === "done" ? done : parcels;
  const empty = !list.isLoading && !list.error && view !== "archived" && parcels.length === 0;

  const refresh = async (p: Parcel) => {
    setRefreshing(p.id);
    try {
      const n = await api.post<Parcel>(`/api/parcels/${p.id}/refresh`, {});
      toast(n.status !== p.status ? statusLabel(n.status) : tr("No news since the last check"));
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
    setRefreshing(null);
    void qc.invalidateQueries({ queryKey: ["parcels"] });
  };
  const added = () => { setAdding(false); setView("current"); void qc.invalidateQueries({ queryKey: ["parcels"] }); };

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("Parcels")}
        subtitle={tr("Paste a tracking number: StrataOS recognises the carrier, follows the delivery when it can, and tells the family when the parcel arrives.")}
        icon={<PackageSearch size={20} />}
        actions={<>
          {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={16} /></IconButton>}
          {!empty && <Button variant="primary" icon={<Plus size={15} />} onClick={() => setAdding((v) => !v)}>{tr("Add a parcel")}</Button>}
        </>}
      />
      {(adding || empty) && list.data && <AddParcel carriers={carriers} fetch={fetch} onDone={added} />}
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : empty ? (
        <Empty icon={<PackageSearch />} title={tr("No parcel followed yet")}
          text={tr("Paste the tracking number above. Chronopost parcels are followed by StrataOS itself; for La Poste, Colissimo, DHL, UPS and the others, you get a button to their tracking page and set the status in one click.")} />
      ) : (
        <>
          {view !== "archived" && (
            <div className="grid gap-3 sm:grid-cols-3">
              <Stat label={tr("On their way")} value={active.length} icon={<Truck size={16} />} />
              <Stat label={tr("To collect or check")} value={urgent.length} icon={<MapPin size={16} />} tone={urgent.length ? "warn" : "ok"} />
              <Stat label={tr("Delivered")} value={done.length} icon={<PackageCheck size={16} />} tone="ok" />
            </div>
          )}
          {view !== "archived" && urgent.length > 0 && (
            <Notice tone="warn">
              <div className="font-medium">{trn(urgent.length, "A parcel needs you: to collect, or a delivery problem.", "{0} parcels need you: to collect, or a delivery problem.", urgent.length)}</div>
              <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1">
                {urgent.map((p) => <button key={p.id} type="button" className="text-accent hover:underline" onClick={() => setOpen(p.id)}>{parcelName(p)} ({statusLabel(p.status)})</button>)}
              </div>
            </Notice>
          )}
          {!fetch && <Notice>{tr("Automatic checks are turned off on this NAS: set the status of each parcel yourself.")}</Notice>}
          <Tabs<View> value={view} onChange={setView} tabs={[
            { id: "current", label: <span className="inline-flex items-center gap-1.5"><Truck size={14} />{tr("On their way")} {view !== "archived" && <span className="text-muted">{active.length}</span>}</span> },
            { id: "done", label: <span className="inline-flex items-center gap-1.5"><PackageCheck size={14} />{tr("Delivered")} {view !== "archived" && <span className="text-muted">{done.length}</span>}</span> },
            { id: "archived", label: <span className="inline-flex items-center gap-1.5"><Archive size={14} />{tr("Archived")} <span className="text-muted">{list.data?.archived ?? 0}</span></span> },
          ]} />
          {!shown.length ? (
            view === "current" ? <Empty icon={<Truck />} title={tr("Nothing on its way")} action={<Button icon={<Plus size={15} />} onClick={() => setAdding(true)}>{tr("Add a parcel")}</Button>} />
              : view === "done" ? <Empty icon={<PackageCheck />} title={tr("Nothing delivered yet")} />
                : <Empty icon={<Archive />} title={tr("Nothing archived")} text={tr("Archive a parcel to take it out of the list without losing its history.")} />
          ) : (
            <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
              {shown.map((p) => <ParcelCard key={p.id} p={p} simple={simple} onOpen={() => setOpen(p.id)} onRefresh={() => void refresh(p)} refreshing={refreshing === p.id} />)}
            </div>
          )}
        </>
      )}
      {current && <ParcelModal key={current.id} p={current} carriers={carriers} simple={simple} onClose={() => setOpen(null)} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}
