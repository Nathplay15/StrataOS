// The Kitty app: shared expenses of a trip, flatmates… (api/h_kitty.go).
// The list of kitties, then one kitty with its expenses, where everyone
// stands and the fewest payments to settle up. Nothing is paid from here:
// people pay each other as usual and mark it done. On a phone the list and
// the kitty take the whole screen in turn.
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, ArrowRight, Check, Download, Lock, LockOpen, PiggyBank, Plus, Receipt, Settings, Share2, Trash2, Undo2, UserPlus, Users, X } from "lucide-react";
import { api, ApiError } from "../lib/api";
import type { Me } from "../lib/types";
import { cx } from "../lib/format";
import { locale, srv, tr, trn } from "../lib/i18n";
import {
  CURRENCIES, amountInput, money, parseAmount, parseRate, preview, toBase, toCSV,
  type KittyExpense, type KittyGroup, type KittyPart, type KittySummary, type SplitMode,
} from "../lib/kitty";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";

interface People { users: string[]; groups: string[] }
interface KittySettings { off: boolean; count: number }

const today = () => {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
};

const day = (d: string) => new Date(d + "T12:00:00").toLocaleDateString(locale, { day: "numeric", month: "short", year: "numeric" });

/** Where someone stands, in words. */
function standing(balance: number, currency: string, you: boolean): string {
  if (balance > 0) return you ? tr("You are owed {0}", money(balance, currency)) : tr("is owed {0}", money(balance, currency));
  if (balance < 0) return you ? tr("You owe {0}", money(-balance, currency)) : tr("owes {0}", money(-balance, currency));
  return you ? tr("You are settled up") : tr("settled up");
}

const tone = (b: number) => (b > 0 ? "text-ok" : b < 0 ? "text-danger" : "text-muted");

function useKittyAction() {
  const qc = useQueryClient();
  const { toast } = useUI();
  return async <T,>(p: Promise<T>, ok?: string): Promise<T | undefined> => {
    try {
      const r = await p;
      if (ok) toast(ok);
      void qc.invalidateQueries({ queryKey: ["kitty"] });
      return r;
    } catch (e) {
      toast(srv((e as Error).message), "error");
      return undefined;
    }
  };
}

/* ---------- A new kitty ---------- */

function NewKitty({ onClose, onMade }: { onClose: () => void; onMade: (id: string) => void }) {
  const run = useKittyAction();
  const people = useQuery({ queryKey: ["kitty", "people"], queryFn: () => api.get<People>("/api/kitty/people") });
  const [name, setName] = useState("");
  const [currency, setCurrency] = useState("EUR");
  const [rows, setRows] = useState<{ name: string; user: string }[]>([{ name: "", user: "" }]);
  const [busy, setBusy] = useState(false);
  const save = async () => {
    setBusy(true);
    const g = await run(api.post<KittyGroup>("/api/kitty", { name, currency, members: rows.filter((r) => r.name.trim() || r.user) }));
    setBusy(false);
    if (g) onMade(g.id);
  };
  return (
    <Modal open onClose={onClose} title={tr("New kitty")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={busy} disabled={!name.trim()} onClick={save}>{tr("Create")}</Button>
    </>}>
      <div className="space-y-4">
        <Field label={tr("Name")} hint={tr("A trip, the flat, a present for someone…")}>
          <Input autoFocus value={name} maxLength={80} placeholder={tr("Summer holidays")} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label={tr("Main currency")} hint={tr("Balances are counted in this currency. Expenses in other currencies are converted with a rate you choose.")}>
          <Select value={currency} onChange={(e) => setCurrency(e.target.value)}>
            {CURRENCIES.map((c) => <option key={c} value={c}>{c}</option>)}
          </Select>
        </Field>
        <div>
          <div className="mb-1.5 text-[13px] font-medium">{tr("Who takes part")}</div>
          <p className="mb-2 text-[12.5px] text-muted">{tr("You take part automatically. Add the others by name; link someone to their NAS account so they can add their own expenses.")}</p>
          <div className="space-y-2">
            {rows.map((r, i) => (
              <div key={i} className="flex flex-wrap gap-2">
                <Input className="min-w-0 flex-1" value={r.name} maxLength={80} placeholder={tr("Name")} aria-label={tr("Name")}
                  onChange={(e) => setRows(rows.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))} />
                {(people.data?.users.length ?? 0) > 0 && (
                  <Select className="w-[160px]" value={r.user} aria-label={tr("NAS account")} onChange={(e) => setRows(rows.map((x, j) => (j === i ? { ...x, user: e.target.value, name: x.name || e.target.value } : x)))}>
                    <option value="">{tr("No account")}</option>
                    {people.data!.users.map((u) => <option key={u} value={u}>{u}</option>)}
                  </Select>
                )}
                <IconButton title={tr("Remove")} onClick={() => setRows(rows.filter((_, j) => j !== i))}><X size={15} /></IconButton>
              </div>
            ))}
          </div>
          <Button size="sm" className="mt-2" icon={<UserPlus size={14} />} onClick={() => setRows([...rows, { name: "", user: "" }])}>{tr("Add someone")}</Button>
        </div>
      </div>
    </Modal>
  );
}

/* ---------- An expense or a repayment ---------- */

function ExpenseForm({ g, edit, transfer, onClose }: { g: KittyGroup; edit?: KittyExpense; transfer?: { from: string; to: string; amount: number }; onClose: () => void }) {
  const run = useKittyAction();
  const { confirm } = useUI();
  const isTransfer = edit ? edit.kind === "transfer" : !!transfer;
  const meID = g.me || g.members[0]?.id || "";
  const [title, setTitle] = useState(edit?.title ?? "");
  const [amount, setAmount] = useState(edit ? amountInput(edit.amount) : transfer?.amount ? amountInput(transfer.amount) : "");
  const [currency, setCurrency] = useState(edit?.currency ?? g.currency);
  const [date, setDate] = useState(edit?.date ?? today());
  const [paidBy, setPaidBy] = useState(edit?.paidBy ?? transfer?.from ?? meID);
  const [to, setTo] = useState(edit?.for[0]?.member ?? transfer?.to ?? g.members.find((m) => m.id !== meID)?.id ?? "");
  const [split, setSplit] = useState<SplitMode>(edit?.split ?? "equal");
  const [parts, setParts] = useState<Record<string, string>>(() => {
    const out: Record<string, string> = {};
    for (const m of g.members) {
      const p = edit?.for.find((x) => x.member === m.id);
      out[m.id] = !edit ? (split === "shares" ? "1" : "") : !p ? "" : edit.split === "amounts" ? amountInput(p.value ?? 0) : edit.split === "shares" ? String(p.value ?? 1) : "1";
    }
    return out;
  });
  const [chosen, setChosen] = useState<Set<string>>(() => new Set(edit ? edit.for.map((p) => p.member) : g.members.map((m) => m.id)));
  const [note, setNote] = useState(edit?.note ?? "");
  const [busy, setBusy] = useState(false);
  const cents = parseAmount(amount);
  const currencies = [g.currency, ...Object.keys(g.rates).sort()];

  const forParts: KittyPart[] = g.members.filter((m) => chosen.has(m.id)).map((m) => {
    if (split === "shares") return { member: m.id, value: Math.max(0, Math.round(Number(parts[m.id] || "0"))) };
    if (split === "amounts") return { member: m.id, value: parseAmount(parts[m.id] || "") ?? 0 };
    return { member: m.id };
  });
  const each = cents ? preview(cents, split, forParts) : [];
  const amountsSum = split === "amounts" ? forParts.reduce((a, p) => a + (p.value ?? 0), 0) : 0;

  const save = async () => {
    const body = isTransfer
      ? { kind: "transfer", date, paidBy, amount: cents, currency, for: [{ member: to }], note }
      : { kind: "expense", title, date, paidBy, amount: cents, currency, split, for: forParts, note };
    setBusy(true);
    const r = await run(edit ? api.put(`/api/kitty/${g.id}/expenses/${edit.id}`, body) : api.post(`/api/kitty/${g.id}/expenses`, body), isTransfer ? tr("Repayment recorded") : tr("Expense saved"));
    setBusy(false);
    if (r) onClose();
  };
  const remove = async () => {
    if (!edit || !(await confirm({ title: isTransfer ? tr("Delete this repayment?") : tr("Delete this expense?"), text: isTransfer ? "" : edit.title, confirm: tr("Delete"), danger: true }))) return;
    if ((await run(api.del(`/api/kitty/${g.id}/expenses/${edit.id}`), tr("Deleted"))) !== undefined) onClose();
  };
  const ok = !!cents && !!date && !!paidBy && (isTransfer ? !!to && to !== paidBy : !!title.trim() && forParts.length > 0 && (split !== "amounts" || amountsSum === cents) && each.some((v) => v > 0));

  return (
    <Modal open onClose={onClose} title={isTransfer ? (edit ? tr("Repayment") : tr("Record a repayment")) : edit ? tr("Edit the expense") : tr("Add an expense")} footer={<>
      {edit && g.canEdit && <Button variant="ghost" className="mr-auto text-danger" icon={<Trash2 size={15} />} onClick={remove}>{tr("Delete")}</Button>}
      <Button onClick={onClose}>{g.canEdit ? tr("Cancel") : tr("Close")}</Button>
      {g.canEdit && <Button variant="primary" loading={busy} disabled={!ok} onClick={save}>{tr("Save")}</Button>}
    </>}>
      <fieldset disabled={!g.canEdit} className="space-y-4">
        {isTransfer && <Notice>{tr("StrataOS does not send money: pay as usual (cash, bank transfer…), then record it here so the balances are up to date.")}</Notice>}
        {!isTransfer && (
          <Field label={tr("What for")}>
            <Input autoFocus value={title} maxLength={120} placeholder={tr("Groceries, train tickets, rent…")} onChange={(e) => setTitle(e.target.value)} />
          </Field>
        )}
        <div className="grid grid-cols-[1fr_auto] gap-2">
          <Field label={tr("Amount")}>
            <Input inputMode="decimal" value={amount} placeholder="0,00" onChange={(e) => setAmount(e.target.value)} aria-invalid={!!amount && !cents} />
          </Field>
          <Field label={tr("Currency")}>
            <Select value={currency} onChange={(e) => setCurrency(e.target.value)}>
              {currencies.map((c) => <option key={c} value={c}>{c}</option>)}
            </Select>
          </Field>
        </div>
        {cents && currency !== g.currency && <p className="-mt-2 text-[12.5px] text-muted">{tr("= {0} at the rate of the kitty", money(toBase(cents, currency, g), g.currency))}</p>}
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={isTransfer ? tr("From") : tr("Paid by")}>
            <Select value={paidBy} onChange={(e) => setPaidBy(e.target.value)}>
              {g.members.map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
            </Select>
          </Field>
          {isTransfer ? (
            <Field label={tr("To")}>
              <Select value={to} onChange={(e) => setTo(e.target.value)}>
                {g.members.filter((m) => m.id !== paidBy).map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
              </Select>
            </Field>
          ) : (
            <Field label={tr("Date")}>
              <Input type="date" value={date} onChange={(e) => setDate(e.target.value)} />
            </Field>
          )}
        </div>
        {isTransfer && (
          <Field label={tr("Date")}>
            <Input type="date" value={date} onChange={(e) => setDate(e.target.value)} />
          </Field>
        )}
        {!isTransfer && (
          <div>
            <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
              <span className="text-[13px] font-medium">{tr("For whom")}</span>
              <Select className="w-auto" value={split} aria-label={tr("How to split")} onChange={(e) => {
                const v = e.target.value as SplitMode;
                setSplit(v);
                if (v === "shares") setParts(Object.fromEntries(g.members.map((m) => [m.id, parts[m.id] && /^\d+$/.test(parts[m.id]) ? parts[m.id] : "1"])));
                if (v === "amounts") setParts(Object.fromEntries(g.members.map((m) => [m.id, ""])));
              }}>
                <option value="equal">{tr("Equally")}</option>
                <option value="shares">{tr("By parts (e.g. 2 for a couple)")}</option>
                <option value="amounts">{tr("By exact amounts")}</option>
              </Select>
            </div>
            <ul className="divide-y divide-line rounded-lg border border-line">
              {g.members.map((m) => {
                const on = chosen.has(m.id);
                const k = forParts.findIndex((p) => p.member === m.id);
                return (
                  <li key={m.id} className="flex items-center gap-2 px-3 py-1.5">
                    <div className="min-w-0 flex-1">
                      <Checkbox checked={on} label={m.name} onChange={(v) => {
                        const n = new Set(chosen);
                        if (v) n.add(m.id); else n.delete(m.id);
                        setChosen(n);
                      }} />
                    </div>
                    {on && split !== "equal" && (
                      <Input className="w-[90px] text-right" inputMode={split === "shares" ? "numeric" : "decimal"} value={parts[m.id] ?? ""} aria-label={split === "shares" ? tr("Parts of {0}", m.name) : tr("Amount of {0}", m.name)}
                        onChange={(e) => setParts({ ...parts, [m.id]: e.target.value })} />
                    )}
                    <span className="w-[90px] text-right text-[12.5px] text-muted tabular-nums">{on && k >= 0 && each[k] !== undefined ? money(each[k], currency) : ""}</span>
                  </li>
                );
              })}
            </ul>
            {split === "amounts" && cents && amountsSum !== cents && (
              <p className="mt-1.5 text-[12.5px] text-danger">{tr("The amounts add up to {0} instead of {1}.", money(amountsSum, currency), money(cents, currency))}</p>
            )}
          </div>
        )}
        <Field label={tr("Note (optional)")}>
          <Input value={note} maxLength={1000} onChange={(e) => setNote(e.target.value)} />
        </Field>
        {edit && <p className="text-[11.5px] text-muted">{tr("Written by {0}", edit.by)}{edit.updatedBy && edit.updatedBy !== edit.by ? " · " + tr("changed by {0}", edit.updatedBy) : ""}</p>}
      </fieldset>
    </Modal>
  );
}

/* ---------- The tabs of a kitty ---------- */

function Expenses({ g, onOpen }: { g: KittyGroup; onOpen: (e: KittyExpense) => void }) {
  const name = (id: string) => g.members.find((m) => m.id === id)?.name ?? "?";
  if (g.expenses.length === 0) {
    return <Empty icon={<Receipt />} title={tr("No expense yet")} text={g.canEdit ? tr("Add what each one pays: the kitty works out who owes whom.") : undefined} />;
  }
  return (
    <ul className="divide-y divide-line">
      {g.expenses.map((e) => {
        const mine = g.me ? e.shares.find((p) => p.member === g.me)?.value ?? 0 : 0;
        return (
          <li key={e.id}>
            <button type="button" onClick={() => onOpen(e)} className="flex w-full items-center gap-3 px-4 py-2.5 text-left hover:bg-panel-2">
              <div className={cx("flex h-9 w-9 shrink-0 items-center justify-center rounded-full", e.kind === "transfer" ? "bg-ok/10 text-ok" : "bg-accent-soft text-accent")}>
                {e.kind === "transfer" ? <ArrowRight size={16} /> : <Receipt size={16} />}
              </div>
              <div className="min-w-0 flex-1">
                <div className="truncate text-[13.5px] font-medium">{e.kind === "transfer" ? tr("{0} paid {1} back", name(e.paidBy), name(e.for[0]?.member ?? "")) : e.title}</div>
                <div className="truncate text-[12px] text-muted">
                  {day(e.date)}{e.kind !== "transfer" && <> · {tr("paid by {0}", name(e.paidBy))} · {e.for.length === g.members.length ? tr("for everyone") : e.for.map((p) => name(p.member)).join(", ")}</>}
                </div>
              </div>
              <div className="shrink-0 text-right">
                <div className="text-[13.5px] font-medium tabular-nums">{money(e.amount, e.currency)}</div>
                {e.currency !== g.currency && <div className="text-[11.5px] text-muted tabular-nums">{money(e.base, g.currency)}</div>}
                {e.kind !== "transfer" && g.me && mine > 0 && <div className="text-[11.5px] text-muted tabular-nums">{tr("your share {0}", money(mine, g.currency))}</div>}
              </div>
            </button>
          </li>
        );
      })}
    </ul>
  );
}

function Balances({ g, onSettle }: { g: KittyGroup; onSettle: (t: { from: string; to: string; amount: number }) => void }) {
  const name = (id: string) => g.members.find((m) => m.id === id)?.name ?? "?";
  const maxAbs = Math.max(1, ...g.balances.map((b) => Math.abs(b.balance)));
  const exportCSV = () => {
    const csv = toCSV(g, {
      date: tr("Date"), description: tr("Description"), kind: tr("Kind"), expense: tr("Expense"), repayment: tr("Repayment"), paidBy: tr("Paid by"),
      amount: tr("Amount"), currency: tr("Currency"), rate: tr("Rate"), inMain: tr("In the main currency"), note: tr("Note"), balance: tr("Balance"),
      paid: tr("Paid"), share: tr("Share of the expenses"),
    });
    const url = URL.createObjectURL(new Blob([csv], { type: "text/csv;charset=utf-8" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = `${g.name.replace(/[\\/:*?"<>|]+/g, "-") || "kitty"}.csv`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10_000);
  };
  return (
    <div className="space-y-5 p-4">
      <div>
        <h3 className="mb-2 text-[13.5px] font-semibold">{tr("Where everyone stands")}</h3>
        <ul className="space-y-2">
          {g.balances.map((b) => (
            <li key={b.member} className="rounded-lg border border-line px-3 py-2">
              <div className="flex flex-wrap items-baseline justify-between gap-x-3">
                <span className="font-medium">{name(b.member)}{b.member === g.me && <span className="ml-1 text-[12px] text-muted">({tr("you")})</span>}</span>
                <span className={cx("text-[13px] font-medium tabular-nums", tone(b.balance))}>{standing(b.balance, g.currency, false)}</span>
              </div>
              <div className="mt-1.5 flex h-1.5 overflow-hidden rounded-full bg-panel-2" aria-hidden>
                <div className="w-1/2">{b.balance < 0 && <div className="ml-auto h-full rounded-l-full bg-danger" style={{ width: `${(100 * -b.balance) / maxAbs}%` }} />}</div>
                <div className="w-1/2">{b.balance > 0 && <div className="h-full rounded-r-full bg-ok" style={{ width: `${(100 * b.balance) / maxAbs}%` }} />}</div>
              </div>
              <div className="mt-1 text-[11.5px] text-muted">{tr("paid {0} · spent {1}", money(b.paid, g.currency), money(b.spent, g.currency))}</div>
            </li>
          ))}
        </ul>
      </div>
      <div>
        <h3 className="mb-1 text-[13.5px] font-semibold">{tr("To settle up")}</h3>
        {g.settle.length === 0 ? (
          <p className="text-[13px] text-ok"><Check size={14} className="mr-1 inline" />{tr("Everyone is settled up.")}</p>
        ) : (
          <>
            <p className="mb-2 text-[12.5px] text-muted">{trn(g.settle.length, "The fewest payments to settle everything: {0}. StrataOS does not send money: pay as usual, then mark it paid.", "The fewest payments to settle everything: {0}. StrataOS does not send money: pay as usual, then mark them paid.", g.settle.length)}</p>
            <ul className="space-y-2">
              {g.settle.map((t, i) => (
                <li key={i} className="flex flex-wrap items-center gap-2 rounded-lg border border-line px-3 py-2">
                  <span className="min-w-0 flex-1 text-[13.5px]">{tr("{0} gives {1} to {2}", name(t.from), money(t.amount, g.currency), name(t.to))}</span>
                  {g.canEdit && <Button size="sm" icon={<Check size={14} />} onClick={() => onSettle(t)}>{tr("Mark as paid")}</Button>}
                </li>
              ))}
            </ul>
          </>
        )}
      </div>
      <Button icon={<Download size={15} />} onClick={exportCSV} disabled={g.expenses.length === 0}>{tr("Export (CSV spreadsheet)")}</Button>
    </div>
  );
}

function GroupSettings({ g, me, onDeleted }: { g: KittyGroup; me: Me; onDeleted: () => void }) {
  const run = useKittyAction();
  const { confirm } = useUI();
  const people = useQuery({ queryKey: ["kitty", "people"], queryFn: () => api.get<People>("/api/kitty/people") });
  const [name, setName] = useState(g.name);
  const [currency, setCurrency] = useState(g.currency);
  const [rates, setRates] = useState<[string, string][]>(() => Object.entries(g.rates).sort().map(([c, r]) => [c, String(r).replace(".", amountInput(150).includes(",") ? "," : ".")]));
  const [member, setMember] = useState<{ id?: string; name: string; user: string } | null>(null);
  const [shareUsers, setShareUsers] = useState<string[]>(g.share.users);
  const [shareGroups, setShareGroups] = useState<string[]>(g.share.groups);
  const [shareEdit, setShareEdit] = useState(!!g.share.edit);
  useEffect(() => { setName(g.name); setCurrency(g.currency); }, [g.name, g.currency]);
  const base = `/api/kitty/${g.id}`;
  const ro = !g.canEdit;
  const ratesOK = rates.every(([c, r]) => /^[A-Za-z]{3}$/.test(c.trim()) && parseRate(r) !== null);
  const saveMain = () => run(api.put(base, { name, currency, rates: Object.fromEntries(rates.map(([c, r]) => [c.trim().toUpperCase(), parseRate(r)])) }), tr("Saved"));
  const users = people.data?.users ?? [];
  const linked = new Set(g.members.map((m) => m.user).filter(Boolean));

  return (
    <div className="space-y-5 p-4">
      {g.closed && <Notice>{g.mine ? tr("This kitty is closed: reopen it to change it.") : tr("This kitty is closed by its owner.")}</Notice>}
      <Card title={tr("Kitty")}>
        <fieldset disabled={ro} className="space-y-3">
          <Field label={tr("Name")}><Input value={name} maxLength={80} onChange={(e) => setName(e.target.value)} /></Field>
          <Field label={tr("Main currency")} hint={g.expenses.length ? tr("It cannot change once there are expenses.") : undefined}>
            <Select value={currency} disabled={g.expenses.length > 0} onChange={(e) => setCurrency(e.target.value)}>
              {[...new Set([g.currency, ...CURRENCIES])].map((c) => <option key={c} value={c}>{c}</option>)}
            </Select>
          </Field>
          <div>
            <div className="text-[13px] font-medium">{tr("Other currencies")}</div>
            <p className="mb-2 text-[12.5px] text-muted">{tr("For expenses paid abroad: say what one unit is worth in {0}. You choose the rate (the one of your bank, or of the day).", g.currency)}</p>
            <div className="space-y-2">
              {rates.map(([c, r], i) => (
                <div key={i} className="flex flex-wrap items-center gap-2 text-[13px]">
                  <span>1</span>
                  <Input className="w-[80px] uppercase" value={c} maxLength={3} list="kitty-currencies" aria-label={tr("Currency")} onChange={(e) => setRates(rates.map((x, j) => (j === i ? [e.target.value, x[1]] : x)))} />
                  <span>=</span>
                  <Input className="w-[110px]" inputMode="decimal" value={r} aria-label={tr("Rate")} onChange={(e) => setRates(rates.map((x, j) => (j === i ? [x[0], e.target.value] : x)))} />
                  <span>{g.currency}</span>
                  <IconButton title={tr("Remove")} onClick={() => setRates(rates.filter((_, j) => j !== i))}><X size={15} /></IconButton>
                </div>
              ))}
              <datalist id="kitty-currencies">{CURRENCIES.map((c) => <option key={c} value={c} />)}</datalist>
            </div>
            {!ro && <Button size="sm" className="mt-2" icon={<Plus size={14} />} onClick={() => setRates([...rates, ["", ""]])}>{tr("Add a currency")}</Button>}
          </div>
          {!ro && <Button variant="primary" disabled={!name.trim() || !ratesOK} onClick={saveMain}>{tr("Save")}</Button>}
        </fieldset>
      </Card>

      <Card title={tr("Participants")} actions={!ro && <Button size="sm" icon={<UserPlus size={14} />} onClick={() => setMember({ name: "", user: "" })}>{tr("Add someone")}</Button>}>
        <ul className="divide-y divide-line">
          {g.members.map((m) => (
            <li key={m.id} className="flex items-center gap-2 py-2">
              <div className="min-w-0 flex-1">
                <div className="truncate text-[13.5px] font-medium">{m.name}</div>
                <div className="text-[12px] text-muted">{m.user ? tr("NAS account {0}", m.user) : tr("No NAS account")}</div>
              </div>
              {!ro && <Button size="sm" variant="ghost" onClick={() => setMember({ id: m.id, name: m.name, user: m.user ?? "" })}>{tr("Edit")}</Button>}
              {!ro && m.user !== g.owner && (
                <IconButton title={tr("Remove")} onClick={async () => {
                  if (await confirm({ title: tr("Remove {0} from the kitty?", m.name), text: tr("Only someone without any expense can be removed."), confirm: tr("Remove"), danger: true })) await run(api.del(`${base}/members/${m.id}`));
                }}><Trash2 size={15} /></IconButton>
              )}
            </li>
          ))}
        </ul>
        <p className="mt-2 text-[12px] text-muted">{tr("People linked to their NAS account see this kitty and can add expenses.")}</p>
      </Card>

      {g.mine && (
        <Card title={tr("Sharing")}>
          <p className="mb-3 text-[12.5px] text-muted">{tr("Let other people of the NAS follow this kitty without taking part (parents following the children's trip…).")}</p>
          <div className="space-y-3">
            <div className="flex flex-wrap gap-x-4 gap-y-1.5">
              {users.filter((u) => !linked.has(u)).map((u) => <Checkbox key={u} label={u} checked={shareUsers.includes(u)} onChange={(v) => setShareUsers(v ? [...shareUsers, u] : shareUsers.filter((x) => x !== u))} />)}
              {(people.data?.groups ?? []).map((x) => <Checkbox key={"@" + x} label={<span><Users size={12} className="mr-1 inline" />{x}</span>} checked={shareGroups.includes(x)} onChange={(v) => setShareGroups(v ? [...shareGroups, x] : shareGroups.filter((y) => y !== x))} />)}
            </div>
            <Switch checked={shareEdit} onChange={setShareEdit} label={tr("They can add and change expenses")} />
            <Button icon={<Share2 size={15} />} onClick={() => run(api.put(`${base}/share`, { users: shareUsers, groups: shareGroups, edit: shareEdit }), tr("Sharing saved"))}>{tr("Save the sharing")}</Button>
          </div>
        </Card>
      )}

      {g.mine && (
        <div className="flex flex-wrap gap-2">
          <Button icon={g.closed ? <LockOpen size={15} /> : <Lock size={15} />} onClick={() => run(api.put(`${base}/closed`, { closed: !g.closed }), g.closed ? tr("Kitty reopened") : tr("Kitty closed"))}>
            {g.closed ? tr("Reopen") : tr("Close (settled, read only)")}
          </Button>
          <Button variant="danger" icon={<Trash2 size={15} />} onClick={async () => {
            if (!(await confirm({ title: tr("Delete this kitty?"), text: tr("\"{0}\" and all its expenses are deleted for everyone. This cannot be undone.", g.name), confirm: tr("Delete"), danger: true }))) return;
            if ((await run(api.del(base), tr("Kitty deleted"))) !== undefined) onDeleted();
          }}>{tr("Delete the kitty")}</Button>
        </div>
      )}
      {!g.mine && <p className="text-[12px] text-muted">{tr("Owner: {0}", g.owner === me.username ? tr("you") : g.owner)}</p>}

      {member && (
        <Modal open onClose={() => setMember(null)} title={member.id ? tr("Participant") : tr("Add someone")} footer={<>
          <Button onClick={() => setMember(null)}>{tr("Cancel")}</Button>
          <Button variant="primary" disabled={!member.name.trim() && !member.user} onClick={async () => {
            const body = { name: member.name, user: member.user };
            if ((await run(member.id ? api.put(`${base}/members/${member.id}`, body) : api.post(`${base}/members`, body))) !== undefined) setMember(null);
          }}>{tr("Save")}</Button>
        </>}>
          <div className="space-y-3">
            <Field label={tr("Name")}><Input autoFocus value={member.name} maxLength={80} onChange={(e) => setMember({ ...member, name: e.target.value })} /></Field>
            <Field label={tr("NAS account")} hint={tr("Optional: they will see the kitty and add their own expenses.")}>
              <Select value={member.user} disabled={!!member.id && member.user === g.owner} onChange={(e) => setMember({ ...member, user: e.target.value, name: member.name || e.target.value })}>
                <option value="">{tr("No account")}</option>
                {[...new Set([...(member.user ? [member.user] : []), ...users.filter((u) => !linked.has(u))])].map((u) => <option key={u} value={u}>{u === me.username ? tr("{0} (you)", u) : u}</option>)}
              </Select>
            </Field>
          </div>
        </Modal>
      )}
    </div>
  );
}

/* ---------- One kitty ---------- */

function GroupView({ id, me, onBack }: { id: string; me: Me; onBack: () => void }) {
  const q = useQuery({ queryKey: ["kitty", id], queryFn: () => api.get<KittyGroup>(`/api/kitty/${id}`), refetchInterval: 30_000 });
  const [tab, setTab] = useState<"expenses" | "balances" | "group">("expenses");
  const [form, setForm] = useState<{ edit?: KittyExpense; transfer?: { from: string; to: string; amount: number }; blankTransfer?: boolean } | null>(null);
  const g = q.data;
  if (q.error) return <div className="p-4"><Button variant="ghost" icon={<ArrowLeft size={16} />} onClick={onBack}>{tr("Back")}</Button><ErrorBox error={q.error} /></div>;
  if (!g) return <Spinner />;
  const meBal = g.balances.find((b) => b.member === g.me)?.balance ?? 0;
  const newTransfer = () => {
    const owe = g.settle.find((t) => t.from === g.me) ?? g.settle[0];
    setForm(owe ? { transfer: owe } : { blankTransfer: true });
  };
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="border-b border-line px-4 py-3">
        <div className="flex items-center gap-2">
          <IconButton title={tr("Back")} className="lg:hidden" onClick={onBack}><ArrowLeft size={17} /></IconButton>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="truncate text-[16px] font-semibold">{g.name}</h2>
              {g.closed && <Badge><Lock size={11} className="mr-0.5 inline" />{tr("Closed")}</Badge>}
              {!g.canEdit && !g.closed && <Badge>{tr("Read only")}</Badge>}
            </div>
            <div className="text-[12.5px] text-muted">
              {tr("{0} spent in all", money(g.total, g.currency))}
              {g.me && <> · <span className={tone(meBal)}>{standing(meBal, g.currency, true)}</span></>}
            </div>
          </div>
        </div>
        {g.canEdit && g.members.length > 0 && (
          <div className="mt-3 flex flex-wrap gap-2">
            <Button variant="primary" icon={<Plus size={16} />} onClick={() => setForm({})}>{tr("Add an expense")}</Button>
            {g.members.length > 1 && <Button icon={<Undo2 size={15} />} onClick={newTransfer}>{tr("Record a repayment")}</Button>}
          </div>
        )}
        <div className="mt-3">
          <Tabs value={tab} onChange={setTab} tabs={[
            { id: "expenses", label: tr("Expenses") },
            { id: "balances", label: g.settle.length ? <>{tr("Balances")} <Badge tone="warn">{g.settle.length}</Badge></> : tr("Balances") },
            { id: "group", label: <><Settings size={13} className="mr-1 inline" />{tr("Participants and settings")}</> },
          ]} />
        </div>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {tab === "expenses" && <Expenses g={g} onOpen={(e) => setForm({ edit: e })} />}
        {tab === "balances" && <Balances g={g} onSettle={(t) => setForm({ transfer: t })} />}
        {tab === "group" && <GroupSettings key={g.id + g.updated} g={g} me={me} onDeleted={onBack} />}
      </div>
      {form && (
        <ExpenseForm g={g} edit={form.edit} transfer={form.transfer ?? (form.blankTransfer ? { from: g.me || g.members[0].id, to: g.members.find((m) => m.id !== (g.me || g.members[0].id))?.id ?? "", amount: 0 } : undefined)} onClose={() => setForm(null)} />
      )}
    </div>
  );
}

/* ---------- Administrator settings ---------- */

function SettingsModal({ onClose }: { onClose: () => void }) {
  const run = useKittyAction();
  const q = useQuery({ queryKey: ["kitty", "settings"], queryFn: () => api.get<KittySettings>("/api/kitty/settings") });
  return (
    <Modal open onClose={onClose} title={tr("Kitty settings")} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      {!q.data ? <Spinner /> : (
        <div className="space-y-3">
          <Switch checked={!q.data.off} label={tr("Kitty app turned on")} hint={tr("Turned off, it leaves everyone's menu; the kitties are kept.")}
            onChange={(v) => run(api.put("/api/kitty/settings", { off: !v }), v ? tr("Kitty app turned on") : tr("Kitty app turned off"))} />
          <p className="text-[12.5px] text-muted">{trn(q.data.count, "{0} kitty on this NAS.", "{0} kitties on this NAS.", q.data.count)}</p>
        </div>
      )}
    </Modal>
  );
}

/* ---------- Page ---------- */

function KittyCard({ k, onOpen, active }: { k: KittySummary; onOpen: () => void; active: boolean }) {
  return (
    <button type="button" onClick={onOpen} className={cx("block w-full border-b border-line px-4 py-3 text-left", active ? "bg-accent-soft" : "hover:bg-panel-2")}>
      <div className="flex items-center gap-1.5">
        <span className="min-w-0 flex-1 truncate text-[14px] font-medium">{k.name}</span>
        {k.closed && <Lock size={12} className="shrink-0 text-muted" aria-label={tr("Closed")} />}
        {(k.shared || !k.mine) && <Users size={12} className="shrink-0 text-muted" aria-label={tr("Shared")} />}
      </div>
      <div className="mt-0.5 truncate text-[12px] text-muted">{k.names.join(", ")}</div>
      <div className="mt-1 flex flex-wrap items-center justify-between gap-x-2 text-[12px]">
        <span className="text-muted">{trn(k.count, "{0} expense", "{0} expenses", k.count)} · {money(k.total, k.currency)}</span>
        {k.me && <span className={cx("font-medium", tone(k.myBalance))}>{standing(k.myBalance, k.currency, true)}</span>}
      </div>
    </button>
  );
}

export default function KittyPage({ me }: { me: Me }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState<string | null>(() => new URLSearchParams(location.search).get("k"));
  const [creating, setCreating] = useState(false);
  const [settings, setSettings] = useState(false);
  const list = useQuery({ queryKey: ["kitty", "list"], queryFn: () => api.get<{ groups: KittySummary[] }>("/api/kitty"), refetchInterval: 30_000 });
  const admin = me.role === "admin";

  // The open kitty is in the address (?k=), so a link or a reload opens it.
  useEffect(() => {
    const u = new URL(location.href);
    if (open) u.searchParams.set("k", open); else u.searchParams.delete("k");
    if (u.href !== location.href) history.replaceState(history.state, "", u);
  }, [open]);

  const groups = useMemo(() => list.data?.groups ?? [], [list.data]);
  const header: ReactNode = (
    <PageHeader title={tr("Kitty")} subtitle={tr("Share the expenses of a trip or a shared flat: who paid what, who owes whom.")} icon={<PiggyBank size={20} />} actions={<>
      {admin && <IconButton title={tr("Kitty settings")} onClick={() => setSettings(true)}><Settings size={17} /></IconButton>}
      <Button variant="primary" icon={<Plus size={16} />} onClick={() => setCreating(true)}>{tr("New kitty")}</Button>
    </>} />
  );

  if (list.error instanceof ApiError && list.error.status === 403) {
    return (
      <div>
        <PageHeader title={tr("Kitty")} icon={<PiggyBank size={20} />} />
        <Empty icon={<PiggyBank />} title={tr("The Kitty app is turned off")} text={admin ? tr("Turn it on to let everyone share the expenses of a trip or a shared flat.") : tr("An administrator turned it off.")}
          action={admin ? <Button variant="primary" onClick={async () => { await api.put("/api/kitty/settings", { off: false }); void qc.invalidateQueries(); }}>{tr("Turn on")}</Button> : undefined} />
      </div>
    );
  }

  return (
    <div className="flex h-[calc(100dvh-11rem)] min-h-[480px] flex-col lg:h-[calc(100dvh-7rem)]">
      <div className={cx(open ? "hidden lg:block" : "")}>{header}</div>
      {list.error && <ErrorBox error={list.error} />}
      <div className="card flex min-h-0 flex-1 overflow-hidden">
        <div className={cx("flex min-h-0 w-full flex-col border-line lg:w-[340px] lg:shrink-0 lg:border-r", open ? "hidden lg:flex" : "flex")}>
          <div className="min-h-0 flex-1 overflow-y-auto">
            {list.isLoading ? <Spinner /> : groups.length === 0 ? (
              <Empty icon={<PiggyBank />} title={tr("No kitty yet")} text={tr("Holidays with friends, the shared flat, a group present: note who pays what, the kitty says who owes whom and the fewest payments to settle up. No money goes through the NAS.")}
                action={<Button variant="primary" icon={<Plus size={16} />} onClick={() => setCreating(true)}>{tr("New kitty")}</Button>} />
            ) : groups.map((k) => <KittyCard key={k.id} k={k} active={open === k.id} onOpen={() => setOpen(k.id)} />)}
          </div>
        </div>
        <div className={cx("min-h-0 min-w-0 flex-1", open ? "block" : "hidden lg:block")}>
          {open ? <GroupView key={open} id={open} me={me} onBack={() => setOpen(null)} /> : (
            <div className="flex h-full items-center justify-center p-6 text-center text-[13.5px] text-muted">{tr("Choose a kitty, or make a new one.")}</div>
          )}
        </div>
      </div>
      {creating && <NewKitty onClose={() => setCreating(false)} onMade={(id) => { setCreating(false); setOpen(id); }} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}
