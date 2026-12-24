// The Subscriptions app (api/h_subscriptions.go): the family's subscriptions
// (streaming, phone, internet, insurance…) with their price, how often they
// are paid, the next renewal and the end of the commitment, and what they
// cost per month and per year. Tracking only: nothing is paid or cancelled
// from here. A form to add or change one, sharing with the family, reminders
// before a renewal or the end of a commitment, and a spreadsheet export.
import { useEffect, useMemo, useState, type ComponentType } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  AlarmClock, Bus, CalendarSync, CircleEllipsis, Clapperboard, Cloud, Download, Dumbbell, ExternalLink, Gamepad2, Landmark, Music, Newspaper, Plus, Repeat, Search, Settings, Share2, Shield, Smartphone, Trash2, Users, Wallet, Wifi, Zap,
} from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { cx } from "../lib/format";
import { lang, locale, tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import {
  CATEGORIES, COMMIT_SOON_DAYS, costs, CURRENCIES, defaultRemind, formatPrice, parsePrice, PERIODS, priceInput, safeURL, subState, sumCosts, type Category, type Period,
} from "../lib/subscriptions";
import { Badge, Button, Checkbox, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Stat, Switch, Tabs, useUI } from "../components/ui";
import { useItemIntent } from "../lib/intent";

interface Sub {
  id: string;
  name: string;
  category: string;
  price: number;
  currency: string;
  period: Period;
  renewal: string;
  commitmentEnd: string;
  ends: string;
  remindDays: number;
  paidWith: string;
  url: string;
  notes: string;
  owner: string;
  mine: boolean;
  shared: boolean;
  canEdit: boolean;
  share: { users: string[]; groups: string[]; edit?: boolean };
  monthly: number;
  yearly: number;
  active: boolean;
  nextRenewal: string;
  daysToRenewal: number | null;
  commitmentDays: number | null;
  rev: number;
  updated: string;
  updatedBy: string;
}

interface SubList { items: Sub[]; totals: { currency: string; count: number; monthly: number; yearly: number }[] }
interface SubsSettings { off: boolean; count: number }

const CATEGORY_LABELS: Record<Category, string> = {
  video: tr("Video streaming"), music: tr("Music"), phone: tr("Mobile phone"), internet: tr("Internet and TV"), energy: tr("Energy and water"),
  insurance: tr("Insurance"), bank: tr("Bank"), news: tr("News and magazines"), software: tr("Software and cloud"), games: tr("Games"),
  sport: tr("Sport and leisure"), transport: tr("Transport"), other: tr("Other"),
};

const CATEGORY_ICONS: Record<Category, ComponentType<{ size?: number; className?: string }>> = {
  video: Clapperboard, music: Music, phone: Smartphone, internet: Wifi, energy: Zap, insurance: Shield, bank: Landmark, news: Newspaper,
  software: Cloud, games: Gamepad2, sport: Dumbbell, transport: Bus, other: CircleEllipsis,
};

const catOf = (c: string): Category => ((CATEGORIES as readonly string[]).includes(c) ? (c as Category) : "other");

const PERIOD_LABELS: Record<Period, string> = {
  week: tr("Every week"), month: tr("Every month"), quarter: tr("Every three months"), half: tr("Every six months"), year: tr("Every year"),
};

/** "13,99 € / month" */
function perPeriod(cents: number, currency: string, p: Period): string {
  const amount = formatPrice(cents, currency, locale);
  switch (p) {
    case "week": return tr("{0} / week", amount);
    case "quarter": return tr("{0} / 3 months", amount);
    case "half": return tr("{0} / 6 months", amount);
    case "year": return tr("{0} / year", amount);
  }
  return tr("{0} / month", amount);
}

const fmtDay = (d: string) => (d ? new Date(d + "T12:00:00").toLocaleDateString(locale, { day: "numeric", month: "long", year: "numeric" }) : "");
const today = () => {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
};

/** The badge of a subscription on a card. */
function StateBadge({ s }: { s: Sub }) {
  switch (subState(s)) {
    case "ended": return <Badge tone="neutral">{tr("Ended on {0}", fmtDay(s.ends))}</Badge>;
    case "ending": return <Badge tone="neutral">{tr("Cancelled, ends on {0}", fmtDay(s.ends))}</Badge>;
    case "soon": return <Badge tone="warn"><AlarmClock size={11} className="mr-1 inline" />{s.daysToRenewal === 0 ? tr("Renews today") : trn(s.daysToRenewal!, "Renews in {0} day", "Renews in {0} days", s.daysToRenewal!)}</Badge>;
  }
  return s.nextRenewal ? <Badge tone="ok"><CalendarSync size={11} className="mr-1 inline" />{tr("Next on {0}", fmtDay(s.nextRenewal))}</Badge> : null;
}

/* ---------- Subscription form ---------- */

interface Form {
  name: string; category: string; price: string; currency: string; period: Period; renewal: string; commitmentEnd: string;
  remindDays: number; cancelled: boolean; ends: string; paidWith: string; url: string; notes: string;
}

function formOf(s: Sub | null, currency: string): Form {
  return {
    name: s?.name ?? "", category: s?.category ?? "", price: s ? priceInput(s.price, locale) : "", currency: s?.currency || currency, period: s?.period ?? "month",
    renewal: s?.nextRenewal || s?.renewal || "", commitmentEnd: s?.commitmentEnd ?? "", remindDays: s?.remindDays ?? 0,
    cancelled: !!s?.ends, ends: s?.ends ?? "", paidWith: s?.paidWith ?? "", url: s?.url ?? "", notes: s?.notes ?? "",
  };
}

/** The examples offered when typing a name. */
const SUGGESTIONS = ["Netflix", "Disney+", "Prime Video", "Canal+", "Spotify", "Deezer", "Apple Music", "YouTube Premium", "iCloud", "Google One", "Microsoft 365", "Xbox Game Pass", "PlayStation Plus"];

function SubModal({ sub, currency, simple, onClose }: { sub: Sub | null; currency: string; simple: boolean; onClose: () => void }) {
  const { confirm } = useUI();
  const [f, setF] = useState<Form>(() => formOf(sub, currency));
  const [sharing, setSharing] = useState(false);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((x) => ({ ...x, [k]: v }));
  const ro = !!sub && !sub.canEdit;
  const price = parsePrice(f.price);
  const valid = f.name.trim() !== "" && price !== null && (!f.cancelled || !!f.ends);
  const c = costs(price ?? 0, f.period);
  const auto = defaultRemind(f.period);
  const body = () => ({
    name: f.name, category: f.category, price: price ?? 0, currency: f.currency, period: f.period,
    // The day shown is the next renewal: the first one is kept while unchanged (the 31st stays the end of each month).
    renewal: sub && f.renewal === (sub.nextRenewal || sub.renewal) ? sub.renewal : f.renewal, commitmentEnd: f.commitmentEnd,
    remindDays: f.remindDays, ends: f.cancelled ? f.ends : "", paidWith: f.paidWith, url: f.url, notes: f.notes,
  });
  const save = useAction(() => (sub ? api.put<Sub>(`/api/subscriptions/${sub.id}`, { ...body(), rev: sub.rev }) : api.post<Sub>("/api/subscriptions", body())), {
    success: sub ? tr("Subscription saved") : tr("Subscription added"),
    onDone: onClose,
  });
  const del = useAction(() => api.del(`/api/subscriptions/${sub!.id}`), { success: tr("Subscription deleted"), onDone: onClose });
  const askDelete = async () => {
    const text = sub!.shared
      ? tr("\"{0}\" is shared: the people who see it will lose it too. This only removes it from the list: it does not cancel it.", sub!.name)
      : tr("\"{0}\" is removed from the list. This does not cancel it: do that with the provider.", sub!.name);
    if (await confirm({ title: tr("Delete this subscription?"), text, confirm: tr("Delete"), danger: true })) del.mutate();
  };
  const hasDetails = !!(sub && (sub.paidWith || sub.url || sub.notes || sub.ends));
  const details = (
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label={tr("Paid with")} hint={tr("A card, a bank account… never its number.")}>
        <Input value={f.paidWith} disabled={ro} maxLength={120} placeholder={tr("Direct debit, joint account")} onChange={(e) => set("paidWith", e.target.value)} />
      </Field>
      <Field label={tr("Web page of the account")} hint={tr("Where to manage or cancel it.")}>
        <Input value={f.url} disabled={ro} maxLength={500} inputMode="url" placeholder="https://" onChange={(e) => set("url", e.target.value)} />
      </Field>
      <Field label={tr("Notes")} className="sm:col-span-2">
        <textarea className="input min-h-[70px] w-full" value={f.notes} disabled={ro} maxLength={2000} onChange={(e) => set("notes", e.target.value)} placeholder={tr("Customer number, notice period, who uses it…")} />
      </Field>
      <div className="sm:col-span-2 space-y-2">
        <Switch checked={f.cancelled} disabled={ro} onChange={(v) => setF((x) => ({ ...x, cancelled: v, ends: v && !x.ends ? sub?.nextRenewal || today() : x.ends }))}
          label={tr("I cancelled it")} hint={tr("It then stops counting in the totals after its last day.")} />
        {f.cancelled && <Input type="date" value={f.ends} disabled={ro} aria-label={tr("Last day")} onChange={(e) => set("ends", e.target.value)} />}
      </div>
    </div>
  );
  return (
    <>
      <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><Repeat size={16} />{sub ? sub.name : tr("Add a subscription")}</span>} footer={<>
        {sub?.mine && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} title={tr("Delete")} aria-label={tr("Delete")} onClick={() => void askDelete()}><span className="hidden sm:inline">{tr("Delete")}</span></Button>}
        {sub?.mine && <Button icon={<Share2 size={14} />} title={tr("Share")} aria-label={tr("Share")} onClick={() => setSharing(true)}><span className="hidden sm:inline">{tr("Share")}</span></Button>}
        <Button onClick={onClose}>{ro ? tr("Close") : tr("Cancel")}</Button>
        {!ro && <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={() => save.mutate()}>{sub ? tr("Save") : tr("Add")}</Button>}
      </>}>
        <div className="space-y-4 text-[13.5px]">
          {ro && <Notice>{tr("{0} shares this subscription with you: you can see it, not change it.", sub!.owner)}</Notice>}
          {sub && !sub.mine && !ro && <Notice>{tr("{0} shares this subscription with you: you can change it.", sub.owner)}</Notice>}
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Name")}>
              <Input autoFocus={!sub} value={f.name} disabled={ro} maxLength={120} list="subs-names" placeholder={tr("Netflix, home insurance, mobile plan…")} onChange={(e) => set("name", e.target.value)} />
              <datalist id="subs-names">{SUGGESTIONS.map((n) => <option key={n} value={n} />)}</datalist>
            </Field>
            <Field label={tr("Category")}>
              <Select value={f.category} disabled={ro} onChange={(e) => set("category", e.target.value)}>
                <option value="">{tr("Choose…")}</option>
                {CATEGORIES.map((k) => <option key={k} value={k}>{CATEGORY_LABELS[k]}</option>)}
              </Select>
            </Field>
            <Field label={tr("Price")} hint={price === null ? <span className="text-danger">{tr("Type an amount, for example 13,99")}</span>
              : f.period !== "month" && price ? tr("That is {0} a month", formatPrice(c.monthly, f.currency, locale))
              : price ? tr("That is {0} a year", formatPrice(c.yearly, f.currency, locale)) : undefined}>
              <div className="flex gap-2">
                <Input inputMode="decimal" value={f.price} disabled={ro} placeholder="0" onChange={(e) => set("price", e.target.value)} />
                <Select className="w-24" value={f.currency} disabled={ro} aria-label={tr("Currency")} onChange={(e) => set("currency", e.target.value)}>
                  {[...new Set([f.currency, ...CURRENCIES])].map((x) => <option key={x} value={x}>{x}</option>)}
                </Select>
              </div>
            </Field>
            <Field label={tr("How often it is paid")}>
              <Select value={f.period} disabled={ro} onChange={(e) => set("period", e.target.value as Period)}>
                {PERIODS.map((p) => <option key={p} value={p}>{PERIOD_LABELS[p]}</option>)}
              </Select>
            </Field>
            <Field label={tr("Next payment or renewal")} hint={tr("The following ones are worked out by themselves.")}>
              <Input type="date" value={f.renewal} disabled={ro} onChange={(e) => set("renewal", e.target.value)} />
            </Field>
            <Field label={tr("Committed until")} hint={tr("Leave empty if you can cancel at any time.")}>
              <Input type="date" value={f.commitmentEnd} disabled={ro} onChange={(e) => set("commitmentEnd", e.target.value)} />
            </Field>
            <Field label={tr("Remind me")} className="sm:col-span-2"
              hint={f.remindDays === -1 ? undefined : f.commitmentEnd ? tr("You are also reminded a month before the end of the commitment.") : undefined}>
              <Select value={String(f.remindDays)} disabled={ro} onChange={(e) => set("remindDays", Number(e.target.value))}>
                <option value="0">{auto ? trn(auto, "Automatic: {0} day before each renewal", "Automatic: {0} days before each renewal", auto) : tr("Automatic: not before each renewal (too often)")}</option>
                <option value="3">{tr("Three days before each renewal")}</option>
                <option value="7">{tr("A week before each renewal")}</option>
                <option value="14">{tr("Two weeks before each renewal")}</option>
                <option value="30">{tr("A month before each renewal")}</option>
                <option value="60">{tr("Two months before each renewal")}</option>
                <option value="-1">{tr("No reminder")}</option>
              </Select>
            </Field>
          </div>
          {simple && !hasDetails ? <Details label={tr("More details (paid with, web page, notes, cancellation…)")}>{details}</Details> : details}
          <p className="text-muted text-[12.5px]">{tr("StrataOS only keeps track: to subscribe, pay or cancel, go to the provider.")}</p>
          <ErrorBox error={save.error ?? del.error} />
        </div>
      </Modal>
      {sharing && sub && <ShareModal sub={sub} onClose={() => setSharing(false)} />}
    </>
  );
}

function ShareModal({ sub, onClose }: { sub: Sub; onClose: () => void }) {
  const people = useQuery({ queryKey: ["subscriptions-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/subscriptions/people") });
  const [users, setUsers] = useState<string[]>(sub.share.users);
  const [groups, setGroups] = useState<string[]>(sub.share.groups);
  const [edit, setEdit] = useState(!!sub.share.edit);
  const save = useAction(() => api.put(`/api/subscriptions/${sub.id}/share`, { users, groups, edit }), { success: tr("Sharing saved"), onDone: onClose });
  const toggle = (l: string[], setL: (v: string[]) => void, x: string) => setL(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", sub.name)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Choose who in the family can see this subscription and its price. Only you can delete it or change who sees it.")}</p>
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
              <option value="edit">{tr("See and change it")}</option>
            </Select>
          </Field>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["subscriptions-settings"], queryFn: () => api.get<SubsSettings>("/api/subscriptions/settings") });
  const [f, setF] = useState<SubsSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/subscriptions/settings", { off: f!.off }), { success: tr("Settings saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Subscriptions settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("App turned on")} hint={tr("Turned off, it leaves the menus of the users; nothing is deleted.")} />
          <p className="text-muted">{trn(f.count, "{0} subscription on this NAS.", "{0} subscriptions on this NAS.", f.count)}</p>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Page ---------- */

function SubCard({ s, onOpen }: { s: Sub; onOpen: () => void }) {
  const cat = catOf(s.category);
  const Icon = CATEGORY_ICONS[cat];
  const link = s.url ? safeURL(s.url) : null;
  return (
    <div className={cx("card flex gap-3 p-3 transition hover:border-accent/50", !s.active && "opacity-60")}>
      <button type="button" onClick={onOpen} className="flex min-w-0 flex-1 gap-3 text-left">
        <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent"><Icon size={20} /></div>
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex items-start gap-2">
            <span className="min-w-0 flex-1 truncate font-medium">{s.name}</span>
            <span className="shrink-0 font-semibold tabular-nums">{perPeriod(s.price, s.currency, s.period)}</span>
          </div>
          <div className="text-muted truncate text-[12.5px]">
            {[s.period !== "month" ? tr("{0} a month", formatPrice(s.monthly, s.currency, locale)) : tr("{0} a year", formatPrice(s.yearly, s.currency, locale)), s.paidWith].filter(Boolean).join(" · ")}
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <StateBadge s={s} />
            {s.active && !s.ends && s.commitmentDays != null && s.commitmentDays >= 0 && (
              <Badge tone={s.commitmentDays <= COMMIT_SOON_DAYS ? "warn" : "neutral"}>{tr("Committed until {0}", fmtDay(s.commitmentEnd))}</Badge>
            )}
            {s.shared && s.mine && <span title={tr("Shared")}><Users size={13} className="text-muted" /></span>}
            {!s.mine && <Badge tone="accent">{s.owner}</Badge>}
          </div>
        </div>
      </button>
      {link && <a className="self-start text-muted hover:text-fg" href={link} target="_blank" rel="noopener noreferrer" title={tr("Web page of the account")} aria-label={tr("Web page of the account")}><ExternalLink size={15} /></a>}
    </div>
  );
}

type View = "running" | "mine" | "ended";

export default function SubscriptionsPage({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const simple = simpleMode(ui);
  const list = useQuery({ queryKey: ["subscriptions"], queryFn: () => api.get<SubList>("/api/subscriptions") });
  const [search, setSearch] = useState("");
  const [view, setView] = useState<View>("running");
  const [open, setOpen] = useState<string | "new" | null>(null);
  // Opened from the global search.
  useItemIntent("subscriptions", setOpen);
  const [settings, setSettings] = useState(false);
  const admin = me.role === "admin";

  const items = useMemo(() => list.data?.items ?? [], [list.data]);
  const fold = (s: string) => s.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "");
  const words = fold(search).split(/\s+/).filter(Boolean);
  const shown = items.filter((s) => {
    if (view === "ended" ? s.active : !s.active) return false;
    if (view === "mine" && !s.mine) return false;
    const hay = fold([s.name, s.paidWith, s.notes, CATEGORY_LABELS[catOf(s.category)]].join(" "));
    return words.every((w) => hay.includes(w));
  });
  const tot = sumCosts(view === "mine" ? items.filter((s) => s.mine) : items);
  const main = tot[0]?.currency ?? "EUR";
  const soon = items.filter((s) => subState(s) === "soon");
  const commits = items.filter((s) => s.active && !s.ends && s.commitmentDays != null && s.commitmentDays >= 0 && s.commitmentDays <= COMMIT_SOON_DAYS);
  const ended = items.filter((s) => !s.active).length;
  const current = open && open !== "new" ? items.find((x) => x.id === open) ?? null : null;
  const groups = new Map<Category, Sub[]>();
  for (const s of [...shown].sort((a, b) => b.monthly - a.monthly)) groups.set(catOf(s.category), [...(groups.get(catOf(s.category)) ?? []), s]);
  const cats = CATEGORIES.filter((c) => groups.has(c));
  const money = (field: "monthly" | "yearly") => tot.map((t) => formatPrice(t[field], t.currency, locale)).join(" + ") || formatPrice(0, main, locale);

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("Subscriptions")}
        subtitle={tr("Streaming, phone, internet, insurance…: what they cost each month and each year, and a reminder before they renew.")}
        icon={<Repeat size={20} />}
        actions={<>
          {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={16} /></IconButton>}
          {items.length > 0 && <a className="btn btn-secondary inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-[9px] border border-line bg-panel-2 px-3.5 py-2 text-[13.5px] font-medium text-fg transition hover:border-accent/50"
            href={`/api/subscriptions/export.csv?${new URLSearchParams({ lang })}`} download><Download size={15} />{tr("Spreadsheet (CSV)")}</a>}
          <Button variant="primary" icon={<Plus size={15} />} onClick={() => setOpen("new")}>{tr("Add a subscription")}</Button>
        </>}
      />
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !items.length ? (
        <Empty icon={<Repeat />} title={tr("No subscription yet")}
          text={tr("Add what the family pays for regularly: streaming, music, mobile phones, internet box, insurance, energy, gym… StrataOS adds them up per month and per year, and reminds you before a yearly renewal or the end of a commitment, so you can cancel in time.")}
          action={<Button variant="primary" icon={<Plus size={15} />} onClick={() => setOpen("new")}>{tr("Add a subscription")}</Button>} />
      ) : (
        <>
          <div className="grid gap-3 sm:grid-cols-3">
            <Stat label={tr("Per month")} value={money("monthly")} sub={trn(tot.reduce((n, t) => n + t.count, 0), "{0} subscription running", "{0} subscriptions running", tot.reduce((n, t) => n + t.count, 0))} icon={<Wallet size={16} />} />
            <Stat label={tr("Per year")} value={money("yearly")} icon={<CalendarSync size={16} />} tone="ok" />
            <Stat label={tr("Renewals this week")} value={soon.length} sub={tr("in the next seven days")} icon={<AlarmClock size={16} />} tone={soon.length ? "warn" : "accent"} />
          </div>
          {commits.length > 0 && (
            <Notice tone="warn">
              <div className="font-medium">{trn(commits.length, "A commitment ends soon: a good time to cancel it or ask for a better price.", "{0} commitments end soon: a good time to cancel them or ask for a better price.", commits.length)}</div>
              <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1">
                {commits.map((s) => <button key={s.id} type="button" className="text-accent hover:underline" onClick={() => setOpen(s.id)}>{s.name} ({fmtDay(s.commitmentEnd)})</button>)}
              </div>
            </Notice>
          )}
          <div className="relative">
            <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
            <Input className="pl-9" value={search} placeholder={tr("Search a subscription…")} aria-label={tr("Search")} onChange={(e) => setSearch(e.target.value)} />
          </div>
          <Tabs<View> value={view} onChange={setView} tabs={[
            { id: "running", label: tr("Running") },
            ...(items.some((s) => !s.mine) ? [{ id: "mine" as View, label: tr("Mine") }] : []),
            ...(ended ? [{ id: "ended" as View, label: tr("Ended") }] : []),
          ]} />
          {!shown.length ? <Empty icon={<Search />} title={tr("No subscription matches")} /> : cats.map((c) => (
            <section key={c} className="space-y-2">
              <h2 className="flex items-baseline gap-2 text-[14px] font-semibold">{CATEGORY_LABELS[c]}<span className="text-muted text-[12px] font-normal">{groups.get(c)!.length}</span></h2>
              <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
                {groups.get(c)!.map((s) => <SubCard key={s.id} s={s} onOpen={() => setOpen(s.id)} />)}
              </div>
            </section>
          ))}
        </>
      )}
      {open && (open === "new" || current) && (
        <SubModal key={open} sub={open === "new" ? null : current} currency={main} simple={simple} onClose={() => setOpen(null)} />
      )}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}
