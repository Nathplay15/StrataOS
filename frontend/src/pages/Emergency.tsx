// The emergency vault (api/h_emergency.go): what one's family needs if
// something happens (people to call, health, insurances, accounts without
// any password, documents, instructions) for trusted people. A trusted
// person asks for access; it opens after the waiting delay unless the owner
// refuses it. "My vault" is the owner's side, "Trusted to me" the other.
import { useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  ChevronRight, Clock, Download, Eye, FileText, Folder, HeartPulse, History, KeyRound, Landmark, Lock, Mail, Pencil, Phone, Plus, ScrollText,
  ShieldAlert, Siren, Trash2, Umbrella, UserPlus, Users, X,
} from "lucide-react";
import { api, q } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { dateTime } from "../lib/format";
import { tr, trn } from "../lib/i18n";
import { ConfirmPassword } from "../components/ConfirmPassword";
import { AppLink } from "../components/AppLink";
import { Badge, Button, Card, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";
import { DELAYS, delayLabel, KINDS, requestPhase, type Kind } from "../lib/emergency";

interface Entry {
  id: string;
  kind: Kind;
  title: string;
  name?: string;
  phone?: string;
  email?: string;
  number?: string;
  notes?: string;
  path?: string;
  updated: string;
}
interface Person { user: string; name: string }
interface Trusted extends Person { delayHours: number; added: string }
interface Request {
  id: string;
  by: string;
  reason?: string;
  created: string;
  readyAt: string;
  state: string;
  opened?: string;
  until?: string;
  ended?: string;
  viewed?: boolean;
}
interface OwnerRequest extends Request { name: string }
interface Event { time: string; by?: string; what: string; detail?: string; name: string }
interface Shared extends Person { delayHours: number; request: Request | null }
interface Overview {
  vault: { entries: Entry[]; trusted: Trusted[]; requests: OwnerRequest[]; journal: Event[] };
  shared: Shared[];
  channels: { push: boolean; email: boolean };
  limits: { minDelayHours: number; maxDelayHours: number; defaultDelayHours: number; openDays: number };
}
interface Content extends Person { until: string; entries: Entry[] }
interface Settings { off: boolean; vaults: number }

const kindIcon: Record<Kind, ReactNode> = {
  instruction: <ScrollText size={16} />,
  contact: <Phone size={16} />,
  health: <HeartPulse size={16} />,
  insurance: <Umbrella size={16} />,
  account: <Landmark size={16} />,
  document: <FileText size={16} />,
};

const kindTitle = (k: Kind) => ({
  instruction: tr("Instructions"),
  contact: tr("People to call"),
  health: tr("Health"),
  insurance: tr("Insurances and contracts"),
  account: tr("Accounts (without passwords)"),
  document: tr("Documents"),
})[k];

const kindHint = (k: Kind) => ({
  instruction: tr("What to do first, your wishes, who looks after the children or the pets…"),
  contact: tr("Family, friends, neighbours, employer, notary…"),
  health: tr("Doctor, blood group, allergies, treatments, health insurance card…"),
  insurance: tr("Home, car, life and health insurance, contracts to cancel…"),
  account: tr("Banks, savings, online accounts: where they are and their customer number, never their password."),
  document: tr("Identity papers, will, family record book… files of the NAS."),
})[k];

const fileURL = (owner: string, id: string, inline = false) => `/api/emergency/files/${encodeURIComponent(owner)}/${encodeURIComponent(id)}${inline ? "?inline=1" : ""}`;

/* ---------- Entries ---------- */

function EntryView({ e, owner, onEdit, onDelete }: { e: Entry; owner: string; onEdit?: () => void; onDelete?: () => void }) {
  return (
    <div className="rounded-xl border border-line bg-panel-2/40 p-3">
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <div className="font-medium break-words">{e.title}</div>
          {e.name && <div className="text-[13px] text-muted break-words">{e.name}</div>}
        </div>
        {onEdit && <IconButton title={tr("Edit")} onClick={onEdit}><Pencil size={15} /></IconButton>}
        {onDelete && <IconButton title={tr("Delete")} onClick={onDelete}><Trash2 size={15} /></IconButton>}
      </div>
      <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-[13px]">
        {e.phone && <a className="inline-flex items-center gap-1 text-accent" href={`tel:${e.phone.replace(/[^+\d]/g, "")}`}><Phone size={13} />{e.phone}</a>}
        {e.email && <a className="inline-flex items-center gap-1 text-accent" href={`mailto:${e.email}`}><Mail size={13} />{e.email}</a>}
        {e.number && <span className="text-muted">{tr("Number")}: <span className="font-mono text-fg">{e.number}</span></span>}
      </div>
      {e.notes && <p className="mt-2 text-[13px] whitespace-pre-wrap break-words">{e.notes}</p>}
      {e.kind === "document" && (
        <div className="mt-2 flex flex-wrap gap-2">
          <a href={fileURL(owner, e.id, true)} target="_blank" rel="noopener noreferrer"><Button size="sm" icon={<Eye size={14} />}>{tr("Open")}</Button></a>
          <a href={fileURL(owner, e.id)}><Button size="sm" icon={<Download size={14} />}>{tr("Download")}</Button></a>
        </div>
      )}
    </div>
  );
}

function EntryGroups({ entries, owner, onEdit, onDelete, onAdd }: { entries: Entry[]; owner: string; onEdit?: (e: Entry) => void; onDelete?: (e: Entry) => void; onAdd?: (k: Kind) => void }) {
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      {KINDS.map((k) => {
        const list = entries.filter((e) => e.kind === k);
        if (!onAdd && !list.length) return null;
        return (
          <Card key={k} title={<span className="flex items-center gap-2">{kindIcon[k]}{kindTitle(k)}</span>}
            actions={onAdd && <Button size="sm" icon={<Plus size={14} />} onClick={() => onAdd(k)}>{tr("Add")}</Button>}>
            {list.length ? (
              <div className="space-y-2">{list.map((e) => <EntryView key={e.id} e={e} owner={owner} onEdit={onEdit && (() => onEdit(e))} onDelete={onDelete && (() => onDelete(e))} />)}</div>
            ) : <p className="text-[13px] text-muted">{kindHint(k)}</p>}
          </Card>
        );
      })}
    </div>
  );
}

type Listing = { path: string; entries: { name: string; path: string; dir: boolean }[] };
const ROOT = "/srv/strata";

/** Picks one of the caller's files on the NAS. */
function FilePicker({ onPick, onClose }: { onPick: (p: string) => void; onClose: () => void }) {
  const [path, setPath] = useState(ROOT);
  const list = useQuery({ queryKey: ["emergency-files", path], queryFn: () => api.get<Listing>(`/api/files${q({ path })}`), retry: false });
  const up = path.lastIndexOf("/") > ROOT.length ? path.slice(0, path.lastIndexOf("/")) : ROOT;
  const entries = [...(list.data?.entries ?? [])].sort((a, b) => Number(b.dir) - Number(a.dir) || a.name.localeCompare(b.name));
  return (
    <Modal open onClose={onClose} title={tr("Choose a file")} footer={<Button onClick={onClose}>{tr("Cancel")}</Button>}>
      <div className="mb-2 truncate font-mono text-[12px] text-muted">{path}</div>
      {path !== ROOT && <button className="mb-1 flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left text-[13px] hover:bg-panel-2" onClick={() => setPath(up)}><Folder size={15} />..</button>}
      {list.isLoading ? <Spinner /> : <ErrorBox error={list.error} />}
      <div className="max-h-[50vh] overflow-y-auto">
        {entries.map((e) => (
          <button key={e.path} className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left text-[13px] hover:bg-panel-2"
            onClick={() => (e.dir ? setPath(e.path) : onPick(e.path))}>
            {e.dir ? <Folder size={15} className="text-accent" /> : <FileText size={15} />}
            <span className="min-w-0 flex-1 truncate">{e.name}</span>
            {e.dir && <ChevronRight size={14} className="text-muted" />}
          </button>
        ))}
      </div>
    </Modal>
  );
}

function EntryForm({ entry, kind, onClose }: { entry?: Entry; kind: Kind; onClose: () => void }) {
  const [f, setF] = useState<Omit<Entry, "id" | "updated">>(() => ({ kind, title: "", name: "", phone: "", email: "", number: "", notes: "", path: "", ...entry }));
  const [pick, setPick] = useState(false);
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const save = useAction(() => (entry ? api.put(`/api/emergency/entries/${entry.id}`, f) : api.post("/api/emergency/entries", f)), { success: tr("Saved"), onDone: onClose });
  const k = f.kind;
  const titleLabel = k === "contact" ? tr("Name") : k === "instruction" ? tr("Subject") : tr("Title");
  const nameLabel = ({ health: tr("Doctor, hospital or pharmacy"), insurance: tr("Insurer or company"), account: tr("Bank or organisation") } as Record<string, string>)[k] ?? tr("Relation");
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2">{kindIcon[k]}{kindTitle(k)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-3">
        <Field label={titleLabel}><Input value={f.title} maxLength={120} onChange={set("title")} autoFocus /></Field>
        {k !== "instruction" && k !== "document" && <Field label={nameLabel}><Input value={f.name} maxLength={200} onChange={set("name")} /></Field>}
        {(k === "contact" || k === "health" || k === "insurance") && (
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Phone")}><Input type="tel" value={f.phone} maxLength={40} onChange={set("phone")} /></Field>
            <Field label={tr("E-mail")}><Input type="email" value={f.email} maxLength={200} onChange={set("email")} /></Field>
          </div>
        )}
        {(k === "insurance" || k === "account") && (
          <Field label={k === "account" ? tr("Customer number or identifier") : tr("Contract or member number")} hint={k === "account" ? tr("Never the password or the PIN code.") : undefined}>
            <Input value={f.number} maxLength={200} onChange={set("number")} autoComplete="off" />
          </Field>
        )}
        {k === "document" && (
          <Field label={tr("File")} hint={tr("A trusted person can open it only while their access is open, and only as long as you can open it yourself.")}>
            <div className="flex gap-2">
              <Input value={f.path} readOnly placeholder={tr("No file chosen")} className="flex-1" />
              <Button icon={<Folder size={14} />} onClick={() => setPick(true)}>{tr("Choose")}</Button>
            </div>
          </Field>
        )}
        <Field label={tr("Notes")}>
          <textarea className="input min-h-[110px]" value={f.notes} maxLength={4000} onChange={set("notes")} />
        </Field>
        <p className="flex items-start gap-2 text-[12px] text-muted"><KeyRound size={14} className="mt-0.5 shrink-0" /><span>{tr("Never write a password or a PIN code here: keep them in the Passwords app and write only where they are.")} <AppLink to="/passwords" className="text-accent hover:underline">{tr("Open Passwords")}</AppLink></span></p>
        <ErrorBox error={save.error} />
      </div>
      {pick && <FilePicker onClose={() => setPick(false)} onPick={(p) => { setF({ ...f, path: p, title: f.title || p.slice(p.lastIndexOf("/") + 1) }); setPick(false); }} />}
    </Modal>
  );
}

/* ---------- Trusted people and requests (owner) ---------- */

function AddTrusted({ current, limits, onClose }: { current?: Trusted; limits: Overview["limits"]; onClose: () => void }) {
  const people = useQuery({ queryKey: ["emergency-people"], queryFn: () => api.get<Person[]>("/api/emergency/people") });
  const [user, setUser] = useState(current?.user ?? "");
  const [delay, setDelay] = useState(current?.delayHours ?? limits.defaultDelayHours);
  const [password, setPassword] = useState("");
  const save = useAction(() => api.put(`/api/emergency/trusted/${encodeURIComponent(user)}`, { delayHours: delay, password }), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={current ? tr("Waiting delay of {0}", current.name) : tr("Add a trusted person")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!user} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-3">
        {!current && (
          <Field label={tr("Person")} hint={tr("A person with an account on this NAS.")}>
            <Select value={user} onChange={(e) => setUser(e.target.value)}>
              <option value="">{tr("Choose…")}</option>
              {(people.data ?? []).map((p) => <option key={p.user} value={p.user}>{p.name === p.user ? p.user : `${p.name} (${p.user})`}</option>)}
            </Select>
          </Field>
        )}
        <Field label={tr("Waiting delay")} hint={tr("When this person asks for access, you are told at once and have this long to refuse. Without an answer, the access opens for {0} days.", limits.openDays)}>
          <Select value={delay} onChange={(e) => setDelay(Number(e.target.value))}>
            {DELAYS.filter((h) => h >= limits.minDelayHours && h <= limits.maxDelayHours).map((h) => <option key={h} value={h}>{delayLabel(h)}</option>)}
          </Select>
        </Field>
        <ConfirmPassword value={password} onChange={setPassword} />
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function Approve({ r, onClose }: { r: OwnerRequest; onClose: () => void }) {
  const [password, setPassword] = useState("");
  const go = useAction(() => api.post(`/api/emergency/requests/${r.id}/approve`, { password }), { success: tr("Access opened"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Open your vault to {0} now?", r.name)} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={go.isPending} onClick={() => go.mutate()}>{tr("Open now")}</Button>
    </>}>
      <div className="space-y-3">
        <p className="text-[13px]">{tr("{0} will be able to read your vault and open its documents until you close the access.", r.name)}</p>
        <ConfirmPassword value={password} onChange={setPassword} />
        <ErrorBox error={go.error} />
      </div>
    </Modal>
  );
}

function OwnerRequests({ requests }: { requests: OwnerRequest[] }) {
  const { confirm } = useUI();
  const [approve, setApprove] = useState<OwnerRequest | null>(null);
  const deny = useAction((r: OwnerRequest) => api.post(`/api/emergency/requests/${r.id}/deny`), { success: tr("Done") });
  const active = requests.filter((r) => r.state === "waiting" || r.state === "open");
  if (!active.length) return null;
  return (
    <div className="space-y-3">
      {active.map((r) => (
        <div key={r.id} className={r.state === "waiting" ? "rounded-xl border border-warn/40 bg-warn/10 p-4" : "rounded-xl border border-danger/40 bg-danger/10 p-4"}>
          <div className="flex flex-wrap items-start gap-3">
            <ShieldAlert size={20} className={r.state === "waiting" ? "text-warn" : "text-danger"} />
            <div className="min-w-0 flex-1 text-[13.5px]">
              {r.state === "waiting" ? (
                <>
                  <div className="font-semibold">{tr("{0} asked for access to your vault", r.name)}</div>
                  <div>{tr("Asked on {0}. If you do nothing, it opens on {1}.", dateTime(r.created), dateTime(r.readyAt))}</div>
                </>
              ) : (
                <>
                  <div className="font-semibold">{tr("{0} can read your vault", r.name)}</div>
                  <div>{tr("Until {0}.", dateTime(r.until))} {r.viewed ? tr("Already read.") : tr("Not read yet.")}</div>
                </>
              )}
              {r.reason && <div className="mt-1 whitespace-pre-wrap text-muted">“{r.reason}”</div>}
            </div>
            <div className="flex flex-wrap gap-2">
              {r.state === "waiting" && <Button size="sm" onClick={() => setApprove(r)}>{tr("Open now")}</Button>}
              <Button size="sm" variant="danger" loading={deny.isPending}
                onClick={async () => { if (await confirm({ title: r.state === "waiting" ? tr("Refuse the request of {0}?", r.name) : tr("Close the access of {0}?", r.name), text: tr("{0} is told.", r.name), danger: true })) deny.mutate(r); }}>
                {r.state === "waiting" ? tr("Refuse") : tr("Close the access")}
              </Button>
            </div>
          </div>
        </div>
      ))}
      {approve && <Approve r={approve} onClose={() => setApprove(null)} />}
    </div>
  );
}

const eventLabel = (w: string) => ({
  added: tr("Added"),
  changed: tr("Changed"),
  deleted: tr("Deleted"),
  trusted: tr("Trusted person added"),
  untrusted: tr("Trusted person removed"),
  delay: tr("Waiting delay changed"),
  requested: tr("Access requested"),
  withdrawn: tr("Request withdrawn"),
  denied: tr("Request refused"),
  approved: tr("Access opened by you"),
  opened: tr("Access opened at the end of the delay"),
  closed: tr("Access closed"),
  expired: tr("Access ended"),
  viewed: tr("Vault read"),
  file: tr("Document opened"),
  imported: tr("Restored from a configuration backup"),
} as Record<string, string>)[w] ?? w;

function MyVault({ ov, me }: { ov: Overview; me: Me }) {
  const { confirm } = useUI();
  const [edit, setEdit] = useState<{ kind: Kind; entry?: Entry } | null>(null);
  const [trust, setTrust] = useState<{ current?: Trusted } | null>(null);
  const del = useAction((e: Entry) => api.del(`/api/emergency/entries/${e.id}`), { success: tr("Deleted") });
  const untrust = useAction((t: Trusted) => api.del(`/api/emergency/trusted/${encodeURIComponent(t.user)}`), { success: tr("Done") });
  const v = ov.vault;
  const silent = !ov.channels.push && !ov.channels.email;
  return (
    <div className="space-y-5">
      <OwnerRequests requests={v.requests} />
      {silent && v.trusted.length > 0 && (
        <Notice tone="warn">{tr("You would not be told when someone asks for access: add an e-mail address to your account (My account) or install the StrataOS app on your phone.")}</Notice>
      )}
      <Card title={<span className="flex items-center gap-2"><Users size={16} />{tr("Trusted people")}</span>}
        actions={<Button size="sm" icon={<UserPlus size={14} />} onClick={() => setTrust({})}>{tr("Add")}</Button>}>
        {v.trusted.length ? (
          <div className="divide-y divide-line">
            {v.trusted.map((t) => (
              <div key={t.user} className="flex flex-wrap items-center gap-2 py-2">
                <div className="min-w-0 flex-1">
                  <div className="font-medium">{t.name}</div>
                  <div className="text-[12.5px] text-muted">{tr("Waiting delay: {0}", delayLabel(t.delayHours))}</div>
                </div>
                <IconButton title={tr("Change the delay")} onClick={() => setTrust({ current: t })}><Clock size={15} /></IconButton>
                <IconButton title={tr("Remove")} onClick={async () => { if (await confirm({ title: tr("Remove {0} from the trusted people?", t.name), text: tr("A request or an access in progress closes."), danger: true })) untrust.mutate(t); }}><X size={15} /></IconButton>
              </div>
            ))}
          </div>
        ) : <p className="text-[13px] text-muted">{tr("Nobody yet. Choose one or two people close to you: they will be able to ask for access, and you will have time to refuse.")}</p>}
      </Card>
      <EntryGroups entries={v.entries} owner={me.username} onAdd={(k) => setEdit({ kind: k })} onEdit={(e) => setEdit({ kind: e.kind, entry: e })}
        onDelete={async (e) => { if (await confirm({ title: tr("Delete “{0}”?", e.title), text: tr("It is removed from your vault."), danger: true })) del.mutate(e); }} />
      {v.journal.length > 0 && (
        <Details label={tr("Journal ({0})", v.journal.length)}>
          <div className="mt-2 max-h-[360px] overflow-y-auto text-[13px]">
            {v.journal.map((e, i) => (
              <div key={i} className="flex flex-wrap gap-x-3 border-b border-line py-1.5 last:border-0">
                <span className="w-36 shrink-0 text-muted">{dateTime(e.time)}</span>
                <span className="font-medium">{eventLabel(e.what)}</span>
                {e.detail && <span className="text-muted break-all">{e.detail}</span>}
                {e.name && <span className="ml-auto text-muted">{e.name}</span>}
              </div>
            ))}
          </div>
        </Details>
      )}
      {edit && <EntryForm kind={edit.kind} entry={edit.entry} onClose={() => setEdit(null)} />}
      {trust && <AddTrusted current={trust.current} limits={ov.limits} onClose={() => setTrust(null)} />}
    </div>
  );
}

/* ---------- Trusted to me ---------- */

function Ask({ s, onClose }: { s: Shared; onClose: () => void }) {
  const [reason, setReason] = useState("");
  const ask = useAction(() => api.post(`/api/emergency/shared/${encodeURIComponent(s.user)}/request`, { reason }), { success: tr("Request sent"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Ask for access to the vault of {0}", s.name)} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={ask.isPending} onClick={() => ask.mutate()}>{tr("Ask for access")}</Button>
    </>}>
      <div className="space-y-3">
        <p className="text-[13px]">{tr("{0} is told at once and can refuse. Without an answer, you can read the vault in {1}.", s.name, delayLabel(s.delayHours))}</p>
        <Field label={tr("Message (optional)")}>
          <textarea className="input min-h-[80px]" value={reason} maxLength={500} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <ErrorBox error={ask.error} />
      </div>
    </Modal>
  );
}

function ReadVault({ owner, onClose }: { owner: string; onClose: () => void }) {
  const c = useQuery({ queryKey: ["emergency-content", owner], queryFn: () => api.get<Content>(`/api/emergency/shared/${encodeURIComponent(owner)}`) });
  return (
    <Modal open wide="xl" onClose={onClose} title={<span className="flex items-center gap-2"><Siren size={16} />{tr("Emergency vault of {0}", c.data?.name ?? owner)}</span>}
      footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      {c.isLoading ? <Spinner /> : <ErrorBox error={c.error} />}
      {c.data && (
        <div className="space-y-4">
          <Notice>{tr("Open until {0}. {1} sees in the journal when you read it.", dateTime(c.data.until), c.data.name)}</Notice>
          {c.data.entries.length ? <EntryGroups entries={c.data.entries} owner={owner} /> : <Empty title={tr("This vault is empty")} />}
        </div>
      )}
    </Modal>
  );
}

function TrustedToMe({ shared }: { shared: Shared[] }) {
  const { confirm } = useUI();
  const [ask, setAsk] = useState<Shared | null>(null);
  const [read, setRead] = useState<string | null>(null);
  const withdraw = useAction((s: Shared) => api.post(`/api/emergency/shared/${encodeURIComponent(s.user)}/withdraw`), { success: tr("Done") });
  if (!shared.length) {
    return <Empty icon={<Lock size={28} />} title={tr("Nobody trusted you with their vault")} text={tr("When someone adds you to their trusted people, their vault shows here. You can then ask for access if something happens.")} />;
  }
  return (
    <div className="space-y-3">
      {shared.map((s) => {
        const r = s.request;
        const phase = requestPhase(r);
        return (
          <Card key={s.user} title={<span className="flex items-center gap-2"><Siren size={16} />{s.name}</span>}>
            <div className="flex flex-wrap items-center gap-3">
              <div className="min-w-0 flex-1 text-[13.5px]">
                {phase === "open" && r && <><Badge tone="ok">{tr("Open")}</Badge> <span>{tr("You can read it until {0}.", dateTime(r.until))}</span></>}
                {phase === "waiting" && r && <><Badge tone="warn">{tr("Waiting")}</Badge> <span>{tr("Asked on {0}. Opens on {1} if {2} does not refuse.", dateTime(r.created), dateTime(r.readyAt), s.name)}</span></>}
                {phase === "denied" && <><Badge tone="danger">{tr("Refused")}</Badge> <span>{tr("{0} refused your last request.", s.name)}</span></>}
                {phase === "closed" && <span className="text-muted">{tr("Your last access is closed.")}</span>}
                {phase === "none" && <span className="text-muted">{tr("In case of emergency, ask for access: it opens after {0} unless {1} refuses.", delayLabel(s.delayHours), s.name)}</span>}
              </div>
              <div className="flex flex-wrap gap-2">
                {phase === "open" && <Button variant="primary" icon={<Eye size={14} />} onClick={() => setRead(s.user)}>{tr("Open the vault")}</Button>}
                {(phase === "open" || phase === "waiting") && (
                  <Button onClick={async () => { if (await confirm({ title: phase === "open" ? tr("End your access to this vault?") : tr("Withdraw your request?"), text: tr("{0} is told.", s.name) })) withdraw.mutate(s); }}>
                    {phase === "open" ? tr("End my access") : tr("Withdraw")}
                  </Button>
                )}
                {(phase === "none" || phase === "denied" || phase === "closed") && <Button icon={<Siren size={14} />} onClick={() => setAsk(s)}>{tr("Ask for access")}</Button>}
              </div>
            </div>
          </Card>
        );
      })}
      {ask && <Ask s={ask} onClose={() => setAsk(null)} />}
      {read && <ReadVault owner={read} onClose={() => setRead(null)} />}
    </div>
  );
}

/* ---------- Administrators ---------- */

function AdminSettings() {
  const s = useQuery({ queryKey: ["emergency-settings"], queryFn: () => api.get<Settings>("/api/emergency/settings") });
  const save = useAction((off: boolean) => api.put("/api/emergency/settings", { off }), { success: tr("Saved") });
  if (!s.data) return null;
  return (
    <Card title={tr("For administrators")}>
      <Switch checked={!s.data.off} onChange={(on) => save.mutate(!on)} label={tr("Emergency vault app on")}
        hint={tr("Turned off, it leaves the menus and nobody can ask for access; the vaults are kept. Administrators cannot read the vaults.")} />
      <p className="mt-2 text-[12.5px] text-muted">{trn(s.data.vaults, "{0} account has a vault.", "{0} accounts have a vault.", s.data.vaults)}</p>
    </Card>
  );
}

export default function EmergencyPage({ me }: { me: Me }) {
  const ov = useQuery({ queryKey: ["emergency"], queryFn: () => api.get<Overview>("/api/emergency"), refetchInterval: 60_000, retry: false });
  const [tab, setTab] = useState<"mine" | "shared">("mine");
  const waiting = ov.data?.shared.filter((s) => requestPhase(s.request) === "open").length ?? 0;
  return (
    <div className="space-y-5">
      <PageHeader icon={<Siren size={20} />} title={tr("Emergency vault")} subtitle={tr("What your family needs if something happens to you, for the people you trust.")} />
      {ov.isLoading && <Spinner />}
      <ErrorBox error={ov.error} />
      {ov.data && (
        <>
          <Tabs value={tab} onChange={setTab} tabs={[
            { id: "mine", label: tr("My vault") },
            { id: "shared", label: <>{tr("Trusted to me")}{ov.data.shared.length > 0 && <span className="ml-1.5 opacity-75">{waiting ? `${waiting}/${ov.data.shared.length}` : ov.data.shared.length}</span>}</> },
          ]} />
          {tab === "mine" ? (
            <>
              {ov.data.vault.entries.length === 0 && ov.data.vault.trusted.length === 0 && (
                <Notice>{tr("Write down what your family would need: who to call, your doctor, your insurances, where your accounts are, your important papers. Then choose trusted people. They read nothing until they ask, and you have time to refuse.")}</Notice>
              )}
              <MyVault ov={ov.data} me={me} />
            </>
          ) : <TrustedToMe shared={ov.data.shared} />}
          <p className="flex items-start gap-2 text-[12px] text-muted"><History size={14} className="mt-0.5 shrink-0" />{tr("Your vault is encrypted on the NAS. Every request, opening and reading is written in its journal, which only you see.")}</p>
        </>
      )}
      {me.role === "admin" && <AdminSettings />}
    </div>
  );
}
