// The "Guests and babysitter" app (api/h_guests.go): a house book per
// account (guest Wi-Fi, house instructions, emergency contacts), possibly
// shared with people or a group, and temporary guest passes that show it
// without a NAS account (pages/GuestPass.tsx at /g/<token>). A pass is given
// in a few taps, shown as a QR code to scan, and can be extended or revoked.
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import QRCode from "qrcode";
import { Ban, CalendarClock, Copy, DoorOpen, NotebookPen, Pencil, Plus, QrCode, Settings, Share2, Siren, Trash2, Users, Wifi } from "lucide-react";
import { api } from "../lib/api";
import { copyText } from "../lib/clipboard";
import { dateTime } from "../lib/format";
import { localInput, passEnd, passURL, type Duration } from "../lib/guests";
import { useAction } from "../lib/hooks";
import { useLinkBase } from "../lib/useLinkBase";
import { LinkReach } from "../components/LinkReach";
import { tr, trn } from "../lib/i18n";
import type { Me } from "../lib/types";
import { Badge, Button, Card, Checkbox, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";

interface Contact { name: string; phone: string; note?: string }
interface WiFi { mode: "" | "hotspot" | "manual"; ssid?: string; password?: string; security?: string; hidden?: boolean }
interface Home {
  owner: string; title?: string; wifi: WiFi; instructions?: string; contacts: Contact[]; users: string[]; groups: string[];
  updated: string; mine: boolean; created: boolean; hotspotOff: boolean;
}
interface Visit { time: string; ip: string }
interface Pass {
  id: string; token: string; home: string; name: string; note?: string; wifi: boolean; instructions: boolean; contacts: boolean;
  created: string; createdBy: string; expires: string; revoked?: string; revokedBy?: string; opens: number; visits: Visit[];
  state: "active" | "expired" | "revoked"; homeTitle: string; manage: boolean;
  /** The Wi-Fi of the pass now; isolated: a phone on it cannot open the NAS. */
  wifiCode?: { ssid: string; qr: string; isolated: boolean };
}
interface Hotspot { available: boolean; on?: boolean; ssid?: string; guest?: boolean }
interface GuestsData { homes: Home[]; passes: Pass[]; maxDays: number; canGive: boolean; hotspot?: Hotspot }
interface GuestsSettings { off: boolean; maxDays: number; adminsOnly: boolean; count: number; homes: number }

const homeName = (h: { title?: string; owner: string }) => h.title || tr("House of {0}", h.owner);

/** A QR code of the pass dialog, with its step and what it does. */
function CodeStep({ title, text, value, alt, children }: { title: string; text: string; value: string; alt: string; children?: ReactNode }) {
  const [qr, setQr] = useState("");
  useEffect(() => { QRCode.toDataURL(value, { margin: 1, width: 320 }).then(setQr).catch(() => setQr("")); }, [value]);
  return (
    <section className="flex min-w-0 flex-1 flex-col items-center gap-3">
      <h3 className="text-[14px] font-semibold">{title}</h3>
      {qr ? <img src={qr} alt={alt} width={220} height={220} className="rounded-xl bg-white p-2" /> : <Spinner />}
      <p className="text-[13px]">{text}</p>
      {children}
    </section>
  );
}

/** What to show the guest: the Wi-Fi first when the page only opens at home
 *  (a phone not on the Wi-Fi cannot open it), then the page. */
function QRModal({ pass, onClose }: { pass: Pass; onClose: () => void }) {
  const { base, reach } = useLinkBase(true);
  const url = passURL(base, pass.token);
  const [copied, setCopied] = useState(false);
  const share = typeof navigator !== "undefined" && "share" in navigator;
  const wifi = pass.wifiCode;
  const page = reach === "internet" || !wifi?.isolated;
  return (
    <Modal open onClose={onClose} wide={!!wifi && page} title={<span className="flex items-center gap-2"><QrCode size={16} />{tr("Pass for {0}", pass.name)}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <div className="flex flex-col items-center gap-4 text-center" data-pass-codes>
        <div className="flex w-full flex-col items-center gap-6 sm:flex-row sm:items-start sm:justify-center">
          {wifi && <CodeStep title={page ? tr("1. Join the Wi-Fi") : tr("Join the Wi-Fi")} text={tr("The guest scans this code to join \"{0}\".", wifi.ssid)} value={wifi.qr} alt={tr("QR code of the Wi-Fi")} />}
          {page && (
            <CodeStep title={wifi ? tr("2. Open the page") : tr("Open the page")} text={tr("Let your guest scan this code with their phone's camera, or send them the link.")} value={url} alt={tr("QR code")}>
              <code className="max-w-full break-all rounded-lg bg-panel-2 px-2 py-1 text-[12px]">{url}</code>
              <div className="flex flex-wrap justify-center gap-2">
                <Button icon={<Copy size={14} />} onClick={async () => setCopied(await copyText(url))}>{copied ? tr("Copied") : tr("Copy the link")}</Button>
                {share && <Button icon={<Share2 size={14} />} onClick={() => navigator.share({ title: pass.homeTitle || tr("Guest pass"), url }).catch(() => {})}>{tr("Send…")}</Button>}
              </div>
            </CodeStep>
          )}
        </div>
        {page ? <LinkReach reach={reach} /> : <Notice tone="warn">{tr("The guest hotspot of the NAS only gives the Internet: a phone on it cannot open the page of the pass. Show your guest the instructions and the contacts yourself, or give your box's Wi-Fi in the house book.")}</Notice>}
        {pass.wifi && !wifi && <Notice tone="warn">{tr("This pass should give the Wi-Fi, but the house book has none now, or the hotspot of the NAS is off.")}</Notice>}
        <p className="text-muted text-[12px]">{tr("Anyone with this link sees what the pass shows until {0}. Revoke it if it is lost.", dateTime(pass.expires))}</p>
      </div>
    </Modal>
  );
}

function PassModal({ home, pass, maxDays, onClose, onGiven }: { home: Home; pass?: Pass; maxDays: number; onClose: () => void; onGiven: (p: Pass) => void }) {
  const [name, setName] = useState(pass?.name ?? "");
  const [note, setNote] = useState(pass?.note ?? "");
  const hasWiFi = home.wifi.mode !== "";
  const hasInstr = !!home.instructions;
  const hasContacts = home.contacts.length > 0;
  const [show, setShow] = useState({ wifi: pass ? pass.wifi : hasWiFi, instructions: pass ? pass.instructions : hasInstr, contacts: pass ? pass.contacts : hasContacts });
  const [dur, setDur] = useState<Duration>(pass ? "custom" : "tonight");
  const [custom, setCustom] = useState(localInput(pass ? new Date(pass.expires) : new Date(Date.now() + 24 * 3600_000)));
  const end = passEnd(dur, new Date(), custom);
  const save = useAction(
    () => {
      const body = { home: home.owner, name, note, ...show, expires: end?.toISOString() };
      return pass ? api.put<Pass>(`/api/guests/passes/${pass.id}`, body) : api.post<Pass>("/api/guests/passes", body);
    },
    { success: pass ? tr("Pass changed") : tr("Pass given"), onDone: (p) => { onClose(); if (!pass) onGiven(p); } },
  );
  return (
    <Modal open onClose={onClose} title={pass ? tr("Change the pass") : tr("Give a guest pass")} footer={<>
      <Button variant="ghost" onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!name.trim() || !end} onClick={() => save.mutate()}>{pass ? tr("Save") : tr("Give the pass")}</Button>
    </>}>
      <div className="space-y-4">
        <Field label={tr("Who is it for?")}><Input autoFocus value={name} maxLength={80} onChange={(e) => setName(e.target.value)} placeholder={tr("Julie, babysitter")} /></Field>
        <Field label={tr("Until when?")} hint={tr("At most {0} days. You can revoke it before.", maxDays)}>
          <Select value={dur} onChange={(e) => setDur(e.target.value as Duration)}>
            <option value="3h">{tr("3 hours")}</option>
            <option value="tonight">{tr("Tonight, until 9 tomorrow morning")}</option>
            <option value="1d">{tr("24 hours")}</option>
            <option value="3d">{tr("3 days (a weekend)")}</option>
            <option value="1w">{tr("1 week")}</option>
            <option value="custom">{tr("Another date…")}</option>
          </Select>
        </Field>
        {dur === "custom" && <Input type="datetime-local" value={custom} onChange={(e) => setCustom(e.target.value)} />}
        {end && <p className="text-muted text-[12.5px]">{tr("The pass stops on {0}.", dateTime(end.getTime()))}</p>}
        <div>
          <div className="mb-1.5 text-[12.5px] font-medium text-muted">{tr("What the guest sees")}</div>
          <div className="flex flex-col gap-2">
            <Checkbox checked={show.wifi} disabled={!hasWiFi} onChange={(v) => setShow({ ...show, wifi: v })} label={<span className="flex items-center gap-1.5"><Wifi size={14} />{tr("The Wi-Fi")}{!hasWiFi && <span className="text-muted text-[12px]">· {tr("not filled in")}</span>}</span>} />
            <Checkbox checked={show.instructions} disabled={!hasInstr} onChange={(v) => setShow({ ...show, instructions: v })} label={<span className="flex items-center gap-1.5"><NotebookPen size={14} />{tr("The house instructions")}{!hasInstr && <span className="text-muted text-[12px]">· {tr("not filled in")}</span>}</span>} />
            <Checkbox checked={show.contacts} disabled={!hasContacts} onChange={(v) => setShow({ ...show, contacts: v })} label={<span className="flex items-center gap-1.5"><Siren size={14} />{tr("The emergency contacts")}{!hasContacts && <span className="text-muted text-[12px]">· {tr("not filled in")}</span>}</span>} />
          </div>
        </div>
        <Field label={tr("A message for this guest (optional)")}>
          <textarea className="input h-20 w-full" value={note} maxLength={1000} onChange={(e) => setNote(e.target.value)} placeholder={tr("Thank you! Dinner is in the fridge.")} />
        </Field>
        <p className="text-muted text-[12px]">{tr("The guest needs no account: the pass opens only this page, nothing else of the NAS.")}</p>
      </div>
    </Modal>
  );
}

function PassRow({ p, onQR, onEdit }: { p: Pass; onQR: () => void; onEdit: () => void }) {
  const { confirm } = useUI();
  const revoke = useAction(() => api.del(`/api/guests/passes/${p.id}`), { success: tr("Pass revoked") });
  const tone = p.state === "active" ? "ok" : p.state === "revoked" ? "danger" : "neutral";
  const label = p.state === "active" ? tr("Works until {0}", dateTime(p.expires)) : p.state === "revoked" ? tr("Revoked") : tr("Expired");
  const last = p.visits.length ? p.visits[p.visits.length - 1] : null;
  return (
    <li className="flex flex-wrap items-center gap-3 py-3 first:pt-0 last:pb-0">
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2"><span className="font-medium">{p.name}</span><Badge tone={tone} dot>{label}</Badge></div>
        <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-muted text-[12.5px]">
          {p.wifi && <span className="inline-flex items-center gap-1"><Wifi size={12} />{tr("Wi-Fi")}</span>}
          {p.instructions && <span className="inline-flex items-center gap-1"><NotebookPen size={12} />{tr("Instructions")}</span>}
          {p.contacts && <span className="inline-flex items-center gap-1"><Siren size={12} />{tr("Contacts")}</span>}
          <span>{p.opens ? trn(p.opens, "Opened {0} time", "Opened {0} times") : tr("Not opened yet")}{last ? ` · ${tr("last on {0}", dateTime(last.time))}` : ""}</span>
          {!p.manage && <span>{tr("Given by {0}", p.createdBy)}</span>}
        </div>
        {p.visits.length > 0 && (
          <Details label={tr("Openings")} className="mt-1">
            <ul>{[...p.visits].reverse().map((v, i) => <li key={i}>{dateTime(v.time)} · {v.ip}</li>)}</ul>
          </Details>
        )}
      </div>
      <div className="flex items-center gap-1">
        {p.manage && p.state === "active" && <Button size="sm" variant="primary" icon={<QrCode size={14} />} onClick={onQR}>{tr("Show")}</Button>}
        {p.manage && p.state !== "revoked" && <IconButton title={p.state === "expired" ? tr("Extend") : tr("Change")} onClick={onEdit}><Pencil size={16} /></IconButton>}
        {p.state === "active" && (
          <IconButton title={tr("Revoke")} onClick={async () => {
            if (await confirm({ title: tr("Revoke the pass of {0}?", p.name), text: tr("The link and the QR code stop working at once."), confirm: tr("Revoke"), danger: true })) revoke.mutate();
          }}><Ban size={16} /></IconButton>
        )}
      </div>
    </li>
  );
}

function BookForm({ home, hotspot }: { home: Home; hotspot?: Hotspot }) {
  const [f, setF] = useState<Home>(home);
  useEffect(() => setF(home), [home]);
  const people = useQuery({ queryKey: ["guests-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/guests/people"), enabled: home.mine });
  const save = useAction(() => api.put<Home>(`/api/guests/homes/${encodeURIComponent(home.owner)}`, f), { success: tr("House book saved") });
  const setWiFi = (w: Partial<WiFi>) => setF({ ...f, wifi: { ...f.wifi, ...w } });
  const setContact = (i: number, c: Partial<Contact>) => setF({ ...f, contacts: f.contacts.map((x, j) => (j === i ? { ...x, ...c } : x)) });
  const toggle = (list: string[], v: string) => (list.includes(v) ? list.filter((x) => x !== v) : [...list, v]);
  const canHotspot = !!hotspot?.available && home.mine;
  return (
    <div className="space-y-4">
      <Card>
        <Field label={tr("Name of the house")} hint={tr("Shown at the top of the guest's page.")}>
          <Input value={f.title ?? ""} maxLength={80} onChange={(e) => setF({ ...f, title: e.target.value })} placeholder={tr("At the Martins'")} />
        </Field>
      </Card>
      <Card title={<span className="flex items-center gap-2"><Wifi size={16} />{tr("Wi-Fi for guests")}</span>}>
        <div className="space-y-3">
          <Select value={f.wifi.mode} onChange={(e) => setWiFi({ mode: e.target.value as WiFi["mode"] })} aria-label={tr("Wi-Fi for guests")}>
            <option value="">{tr("Do not give the Wi-Fi")}</option>
            {(canHotspot || f.wifi.mode === "hotspot") && <option value="hotspot">{tr("The Wi-Fi hotspot of the NAS ({0})", hotspot?.ssid ?? "")}</option>}
            <option value="manual">{tr("My home Wi-Fi (type its name and password)")}</option>
          </Select>
          {f.wifi.mode === "hotspot" && (
            <>
              {(home.hotspotOff || hotspot?.on === false) && <Notice tone="warn">{tr("The hotspot of the NAS is off: guests will not see any Wi-Fi until it is turned on.")}</Notice>}
              {hotspot?.on && !hotspot.guest && <Notice tone="warn">{tr("The hotspot is not in guest mode: its users can reach your network and the NAS. Turn on guest mode in Network > Wi-Fi.")}</Notice>}
              <p className="text-muted text-[12.5px]">{tr("The name and password are read from the hotspot each time: change them there.")}</p>
            </>
          )}
          {f.wifi.mode === "manual" && (
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={tr("Network name")}><Input value={f.wifi.ssid ?? ""} maxLength={32} onChange={(e) => setWiFi({ ssid: e.target.value })} /></Field>
              <Field label={tr("Password")}><Input value={f.wifi.password ?? ""} maxLength={63} disabled={f.wifi.security === "nopass"} onChange={(e) => setWiFi({ password: e.target.value })} autoComplete="off" /></Field>
              <Field label={tr("Security")}>
                <Select value={f.wifi.security || "WPA"} onChange={(e) => setWiFi({ security: e.target.value })}>
                  <option value="WPA">{tr("WPA2 / WPA3 (most networks)")}</option>
                  <option value="WEP">WEP</option>
                  <option value="nopass">{tr("Open network (no password)")}</option>
                </Select>
              </Field>
              <div className="flex items-end pb-2"><Checkbox checked={!!f.wifi.hidden} onChange={(v) => setWiFi({ hidden: v })} label={tr("Hidden network")} /></div>
              <p className="text-muted text-[12px] sm:col-span-2">{tr("Type them exactly as on your box: the NAS does not create this network, it only shows it to your guests.")} {tr("Tip: if your box has a guest Wi-Fi, give that one rather than your main network.")}</p>
            </div>
          )}
        </div>
      </Card>
      <Card title={<span className="flex items-center gap-2"><NotebookPen size={16} />{tr("House instructions")}</span>}>
        <textarea className="input h-40 w-full" value={f.instructions ?? ""} maxLength={8000} onChange={(e) => setF({ ...f, instructions: e.target.value })}
          placeholder={tr("Bedtime at 8 p.m. after a story.\nNo sweets after dinner.\nThe spare key is with the neighbour at number 12.")} />
      </Card>
      <Card title={<span className="flex items-center gap-2"><Siren size={16} />{tr("Emergency contacts")}</span>}
        actions={f.contacts.length < 20 && <Button size="sm" icon={<Plus size={14} />} onClick={() => setF({ ...f, contacts: [...f.contacts, { name: "", phone: "" }] })}>{tr("Add a contact")}</Button>}>
        {f.contacts.length === 0 ? <p className="text-muted text-[13px]">{tr("Parents, a neighbour, the doctor, the poison control centre…")}</p> : (
          <ul className="space-y-3">
            {f.contacts.map((c, i) => (
              <li key={i} className="grid items-end gap-2 sm:grid-cols-[1fr_1fr_1fr_auto]">
                <Field label={tr("Name")}><Input value={c.name} maxLength={80} onChange={(e) => setContact(i, { name: e.target.value })} placeholder={tr("Mum")} /></Field>
                <Field label={tr("Phone")}><Input type="tel" value={c.phone} maxLength={40} onChange={(e) => setContact(i, { phone: e.target.value })} placeholder="+33 6 12 34 56 78" /></Field>
                <Field label={tr("Note (optional)")}><Input value={c.note ?? ""} maxLength={200} onChange={(e) => setContact(i, { note: e.target.value })} placeholder={tr("Always reachable")} /></Field>
                <IconButton title={tr("Remove")} onClick={() => setF({ ...f, contacts: f.contacts.filter((_, j) => j !== i) })}><Trash2 size={16} /></IconButton>
              </li>
            ))}
          </ul>
        )}
      </Card>
      {home.mine && (
        <Card title={<span className="flex items-center gap-2"><Users size={16} />{tr("Shared with")}</span>}>
          <p className="mb-3 text-muted text-[13px]">{tr("These people can also change this book and give passes (so they can see the Wi-Fi password).")}</p>
          {people.isLoading ? <Spinner /> : (
            <div className="space-y-3">
              {people.data?.users.length ? <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data.users.map((u) => <Checkbox key={u} checked={f.users.includes(u)} onChange={() => setF({ ...f, users: toggle(f.users, u) })} label={u} />)}</div> : <p className="text-muted text-[13px]">{tr("No other account on this NAS.")}</p>}
              {(people.data?.groups.length ?? 0) > 0 && <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data!.groups.map((g) => <Checkbox key={g} checked={f.groups.includes(g)} onChange={() => setF({ ...f, groups: toggle(f.groups, g) })} label={<span><Users size={12} className="mr-1 inline" />{g}</span>} />)}</div>}
            </div>
          )}
        </Card>
      )}
      <div className="flex justify-end"><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save the house book")}</Button></div>
    </div>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const q = useQuery({ queryKey: ["guests-settings"], queryFn: () => api.get<GuestsSettings>("/api/guests/settings") });
  const all = useQuery({ queryKey: ["guests-all"], queryFn: () => api.get<GuestsData>("/api/guests?all=1"), enabled: q.data?.off === false });
  const [s, setS] = useState<GuestsSettings | null>(null);
  useEffect(() => { if (q.data) setS(q.data); }, [q.data]);
  const save = useAction(() => api.put("/api/guests/settings", { off: s!.off, maxDays: s!.maxDays, adminsOnly: s!.adminsOnly }), { success: tr("Settings saved"), onDone: onClose });
  const active = (all.data?.passes ?? []).filter((p) => p.state === "active");
  return (
    <Modal open onClose={onClose} title={tr("Guest passes settings")} footer={<>
      <Button variant="ghost" onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!s} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!s ? <Spinner /> : (
        <div className="space-y-4">
          <Switch checked={!s.off} onChange={(v) => setS({ ...s, off: !v })} label={tr("Guest passes app on")} hint={tr("Turned off, the app leaves the users' menus and every pass stops working.")} />
          <Switch checked={s.adminsOnly} onChange={(v) => setS({ ...s, adminsOnly: v })} label={tr("Only administrators give passes")} />
          <Field label={tr("Longest pass (days)")}><Input type="number" min={1} max={365} value={s.maxDays} onChange={(e) => setS({ ...s, maxDays: Number(e.target.value) || 1 })} /></Field>
          <div>
            <div className="mb-1.5 text-[12.5px] font-medium text-muted">{trn(active.length, "{0} pass in use on the NAS", "{0} passes in use on the NAS")}</div>
            {active.length > 0 && <ul className="divide-y divide-line rounded-xl border border-line px-3">{active.map((p) => <PassRow key={p.id} p={{ ...p, manage: false }} onQR={() => {}} onEdit={() => {}} />)}</ul>}
          </div>
        </div>
      )}
    </Modal>
  );
}

export default function GuestsPage({ me }: { me: Me }) {
  const q = useQuery({ queryKey: ["guests"], queryFn: () => api.get<GuestsData>("/api/guests") });
  const [owner, setOwner] = useState(me.username);
  const [tab, setTab] = useState<"passes" | "book">("passes");
  const [modal, setModal] = useState<{ kind: "give" } | { kind: "edit"; pass: Pass } | { kind: "qr"; pass: Pass } | { kind: "settings" } | null>(null);
  const { confirm } = useUI();
  const home = useMemo(() => q.data?.homes.find((h) => h.owner === owner) ?? q.data?.homes[0], [q.data, owner]);
  const passes = (q.data?.passes ?? []).filter((p) => p.home === home?.owner);
  const activeN = passes.filter((p) => p.state === "active").length;
  const revokeAll = useAction(() => api.post<{ revoked: number }>(`/api/guests/homes/${encodeURIComponent(home!.owner)}/revoke`), { success: (r) => trn(r.revoked, "{0} pass revoked", "{0} passes revoked") });
  const admin = me.role === "admin";
  const empty = home && !home.wifi.mode && !home.instructions && home.contacts.length === 0;

  return (
    <div>
      <PageHeader title={tr("Guests")} subtitle={tr("A temporary pass for a babysitter or guests: the Wi-Fi, the house instructions and who to call, without a NAS account.")} icon={<DoorOpen size={20} />}
        actions={<>
          {admin && <IconButton title={tr("Settings")} onClick={() => setModal({ kind: "settings" })}><Settings size={17} /></IconButton>}
          {q.data?.canGive && home?.created && <Button variant="primary" icon={<Plus size={15} />} onClick={() => setModal({ kind: "give" })}>{tr("Give a pass")}</Button>}
        </>} />
      {q.isLoading ? <Spinner /> : q.error ? <ErrorBox error={q.error} /> : !home ? null : (
        <div className="space-y-4">
          {q.data!.homes.length > 1 && (
            <Field label={tr("House book")}>
              <Select value={home.owner} onChange={(e) => setOwner(e.target.value)}>
                {q.data!.homes.map((h) => <option key={h.owner} value={h.owner}>{homeName(h)}{h.mine ? "" : ` · ${tr("shared by {0}", h.owner)}`}</option>)}
              </Select>
            </Field>
          )}
          {!q.data!.canGive && <Notice>{tr("On this NAS, only administrators give guest passes.")}</Notice>}
          <Tabs value={tab} onChange={setTab} tabs={[{ id: "passes", label: tr("Passes") }, { id: "book", label: tr("House book") }]} />
          {tab === "book" ? <BookForm home={home} hotspot={q.data!.hotspot} /> : (
            <Card title={tr("Passes")} actions={activeN > 1 && (
              <Button size="sm" variant="ghost" icon={<Ban size={14} />} onClick={async () => {
                if (await confirm({ title: tr("Revoke every pass?"), text: tr("All the links and QR codes of this house stop working at once."), confirm: tr("Revoke all"), danger: true })) revokeAll.mutate();
              }}>{tr("Revoke all")}</Button>
            )}>
              {passes.length === 0 ? (
                <Empty icon={<CalendarClock />} title={tr("No pass yet")}
                  text={empty || !home.created ? tr("Start with the house book: the Wi-Fi, the instructions and the emergency contacts. Then give a pass in a few taps.") : tr("Give a pass to a babysitter, a house-sitter or friends staying over: it stops by itself at the end.")}
                  action={empty || !home.created ? <Button variant="primary" onClick={() => setTab("book")}>{tr("Fill in the house book")}</Button> : q.data!.canGive && <Button variant="primary" icon={<Plus size={15} />} onClick={() => setModal({ kind: "give" })}>{tr("Give a pass")}</Button>} />
              ) : (
                <ul className="divide-y divide-line">
                  {passes.map((p) => <PassRow key={p.id} p={p} onQR={() => setModal({ kind: "qr", pass: p })} onEdit={() => setModal({ kind: "edit", pass: p })} />)}
                </ul>
              )}
            </Card>
          )}
        </div>
      )}
      {modal?.kind === "give" && home && <PassModal home={home} maxDays={q.data!.maxDays} onClose={() => setModal(null)} onGiven={(p) => setModal({ kind: "qr", pass: p })} />}
      {modal?.kind === "edit" && home && <PassModal home={home} pass={modal.pass} maxDays={q.data!.maxDays} onClose={() => setModal(null)} onGiven={() => {}} />}
      {modal?.kind === "qr" && <QRModal pass={modal.pass} onClose={() => setModal(null)} />}
      {modal?.kind === "settings" && <SettingsModal onClose={() => setModal(null)} />}
    </div>
  );
}
