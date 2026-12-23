// The Budget app: the household budget (api/h_budget.go). Plain tracking:
// bank statements imported as files (CSV, OFX, QIF), categories chosen by
// rules, a monthly view with simple charts, recurring expenses to expect,
// shared with chosen family members. No bank connection, no advice.
import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  ArrowDownLeft, ArrowUpRight, CalendarClock, Check, ChevronLeft, ChevronRight, FileUp, ListFilter, Pencil, PiggyBank, Plus, Repeat, Search, Settings,
  Share2, SlidersHorizontal, Tags, Trash2, Undo2, Users, Wallet,
} from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { cx, dateTime } from "../lib/format";
import { tr, trn } from "../lib/i18n";
import {
  addMonths, dayName, defaultNames, fileBase64, MAX_FILE, money, moneyInput, monthName, niceMax, parseMoney, ruleText, thisMonth, today,
  type Account, type Budget, type BudgetSummary, type Category, type Every, type Mapping, type MonthAnswer, type Preview, type Recurring, type Tx,
} from "../lib/budget";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Stat, Switch, Tabs, useUI } from "../components/ui";

const LAST = "strata.budget";
const COLORS = ["#16a34a", "#7c3aed", "#f59e0b", "#0ea5e9", "#2563eb", "#e11d48", "#ea580c", "#db2777", "#9333ea", "#475569", "#14b8a6", "#b45309", "#64748b", "#0d9488", "#059669", "#94a3b8"];
const CURRENCIES = ["EUR", "CHF", "GBP", "USD", "CAD", "XOF", "MAD", "CNY"];

const everyName = (e: Every) => ({ week: tr("Every week"), month: tr("Every month"), quarter: tr("Every three months"), year: tr("Every year") })[e];
const kindName = (k: Account["kind"]) => ({ current: tr("Current account"), savings: tr("Savings account"), cash: tr("Cash") })[k];

/* ---------- Creating a budget ---------- */

function CreateModal({ onClose, onCreated }: { onClose: () => void; onCreated: (id: string) => void }) {
  const [name, setName] = useState(tr("Household budget"));
  const [currency, setCurrency] = useState("EUR");
  const create = useAction(() => api.post<Budget>("/api/budget", { name, currency, defaults: true, names: defaultNames() }), { success: tr("Budget created"), onDone: (b) => onCreated(b.id) });
  return (
    <Modal open onClose={onClose} title={tr("New budget")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={create.isPending} disabled={!name.trim()} onClick={() => create.mutate()}>{tr("Create")}</Button>
    </>}>
      <div className="space-y-4">
        <Field label={tr("Name")}><Input value={name} maxLength={60} onChange={(e) => setName(e.target.value)} autoFocus /></Field>
        <Field label={tr("Currency")}>
          <Select value={currency} onChange={(e) => setCurrency(e.target.value)}>{CURRENCIES.map((c) => <option key={c} value={c}>{c}</option>)}</Select>
        </Field>
        <p className="text-[12.5px] text-muted">{tr("It starts with one current account and the usual categories (groceries, housing, energy…), which recognise most French bank labels. You can change them all.")}</p>
        <ErrorBox error={create.error} />
      </div>
    </Modal>
  );
}

/* ---------- Charts ---------- */

/** Money in and out of the last twelve months: two bars per month. */
function HistoryChart({ b, history, month, onPick }: { b: Budget; history: MonthAnswer["history"]; month: string; onPick: (m: string) => void }) {
  const top = niceMax(Math.max(...history.map((h) => Math.max(h.income, h.expense)), 0));
  return (
    <div>
      <div className="flex h-36 items-end gap-1 sm:gap-1.5" role="img" aria-label={tr("Money in and out, month by month")}>
        {history.map((h) => (
          <button key={h.month} type="button" onClick={() => onPick(h.month)} title={`${monthName(h.month)} · ${tr("In")} ${money(h.income, b.currency)} · ${tr("Out")} ${money(h.expense, b.currency)}`}
            className={cx("group flex h-full flex-1 flex-col justify-end rounded-md px-0.5 pb-0.5", h.month === month ? "bg-accent-soft" : "hover:bg-panel-2")}>
            <div className="flex h-full items-end justify-center gap-[2px]">
              <div className="w-1/2 max-w-[14px] rounded-t bg-ok/80" style={{ height: `${(h.income / top) * 100}%` }} />
              <div className="w-1/2 max-w-[14px] rounded-t bg-danger/70" style={{ height: `${(h.expense / top) * 100}%` }} />
            </div>
          </button>
        ))}
      </div>
      <div className="mt-1 flex gap-1 sm:gap-1.5">
        {history.map((h) => <div key={h.month} className={cx("flex-1 truncate text-center text-[10.5px]", h.month === month ? "font-semibold text-accent" : "text-muted")}>{monthName(h.month, true)}</div>)}
      </div>
      <div className="mt-2 flex gap-4 text-[12px] text-muted">
        <span className="flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-sm bg-ok/80" />{tr("Money in")}</span>
        <span className="flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-sm bg-danger/70" />{tr("Money out")}</span>
      </div>
    </div>
  );
}

/** Spending by category, with the amount planned when there is one. */
function CategoryBars({ b, view, onPick }: { b: Budget; view: MonthAnswer["view"]; onPick: (id: string) => void }) {
  const spend = view.categories.filter((c) => !c.income && (c.total < 0 || c.limit > 0));
  const top = Math.max(...spend.map((c) => Math.max(-c.total, c.limit)), 1);
  if (!spend.length) return <p className="text-[13px] text-muted">{tr("No spending classified this month.")}</p>;
  return (
    <ul className="space-y-3">
      {spend.map((c) => {
        const spent = Math.max(-c.total, 0);
        const over = c.limit > 0 && spent > c.limit;
        return (
          <li key={c.id}>
            <button type="button" className="w-full text-left" onClick={() => onPick(c.id)}>
              <div className="mb-1 flex items-baseline justify-between gap-2 text-[13px]">
                <span className="flex min-w-0 items-center gap-2"><span className="h-2.5 w-2.5 shrink-0 rounded-full" style={{ background: c.color }} /><span className="truncate">{c.name}</span></span>
                <span className={cx("shrink-0 tabular-nums", over && "font-semibold text-danger")}>
                  {money(spent, b.currency)}{c.limit > 0 && <span className="text-muted font-normal"> / {money(c.limit, b.currency)}</span>}
                </span>
              </div>
              <div className="relative h-2 rounded-full bg-panel-2">
                <div className="h-2 rounded-full" style={{ width: `${Math.min(100, (spent / top) * 100)}%`, background: over ? "var(--danger, #dc2626)" : c.color }} />
                {c.limit > 0 && <div className="absolute top-[-2px] h-3 w-[2px] bg-fg/60" style={{ left: `${Math.min(100, (c.limit / top) * 100)}%` }} title={tr("Planned")} />}
              </div>
            </button>
          </li>
        );
      })}
    </ul>
  );
}

/* ---------- Transactions ---------- */

function CategorySelect({ b, value, onChange, disabled, empty }: { b: Budget; value: string; onChange: (v: string) => void; disabled?: boolean; empty?: string }) {
  const income = b.categories.filter((c) => c.income), spend = b.categories.filter((c) => !c.income);
  return (
    <Select value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}>
      <option value="">{empty ?? tr("To classify")}</option>
      <optgroup label={tr("Spending")}>{spend.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}</optgroup>
      {income.length > 0 && <optgroup label={tr("Income")}>{income.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}</optgroup>}
    </Select>
  );
}

/** Classifies a transaction, and the next ones of the same label when asked. */
function ClassifyModal({ b, tx, category, onClose }: { b: Budget; tx: Tx; category: string; onClose: () => void }) {
  const [cat, setCat] = useState(category);
  const guess = ruleText(tx.label);
  const [remember, setRemember] = useState(!!guess);
  const [text, setText] = useState(guess);
  const save = useAction(() => api.put(`/api/budget/${b.id}/tx/${tx.id}/category`, { category: cat, remember: remember && cat ? text : "" }), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Classify")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={remember && !!cat && !text.trim()} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <div className="rounded-lg bg-panel-2 px-3 py-2 text-[13px]"><div className="font-medium break-words">{tx.label}</div><div className="text-muted">{dayName(tx.date)} · {money(tx.amount, b.currency)}</div></div>
        <Field label={tr("Category")}><CategorySelect b={b} value={cat} onChange={setCat} /></Field>
        {cat && (
          <div className="space-y-2">
            <Checkbox checked={remember} onChange={setRemember} label={tr("Do the same for the other transactions whose label contains:")} />
            {remember && <Input value={text} maxLength={60} onChange={(e) => setText(e.target.value)} />}
            {remember && <p className="text-[12px] text-muted">{tr("A rule is made: the transactions already here and the next imports are classified this way (a category you chose yourself is never changed).")}</p>}
          </div>
        )}
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

/** Adds or changes a transaction typed in (cash, a cheque…). */
function TxModal({ b, tx, account, onClose }: { b: Budget; tx?: Tx; account: string; onClose: () => void }) {
  const [out, setOut] = useState(tx ? tx.amount < 0 : true);
  const [amount, setAmount] = useState(tx ? moneyInput(Math.abs(tx.amount)) : "");
  const [label, setLabel] = useState(tx?.label ?? "");
  const [date, setDate] = useState(tx?.date ?? today());
  const [acc, setAcc] = useState(tx?.account ?? (account || b.accountList[0]?.id || ""));
  const [cat, setCat] = useState(tx?.category ?? "");
  const [note, setNote] = useState(tx?.note ?? "");
  const cents = parseMoney(amount);
  const body = () => ({ account: acc, date, amount: cents === null ? 0 : (out ? -Math.abs(cents) : Math.abs(cents)), label, note, ...(cat || tx ? { category: cat } : {}) });
  const save = useAction(() => (tx ? api.put(`/api/budget/${b.id}/tx/${tx.id}`, body()) : api.post(`/api/budget/${b.id}/tx`, body())), { success: tr("Saved"), onDone: onClose });
  const del = useAction(() => api.del(`/api/budget/${b.id}/tx/${tx!.id}`), { success: tr("Transaction deleted"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tx ? tr("Transaction") : tr("Add a transaction")} footer={<>
      {tx && b.canEdit && <Button variant="danger" className="mr-auto" loading={del.isPending} onClick={() => del.mutate()}>{tr("Delete")}</Button>}
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      {b.canEdit && <Button variant="primary" loading={save.isPending} disabled={cents === null || !label.trim() || !acc} onClick={() => save.mutate()}>{tr("Save")}</Button>}
    </>}>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("Kind")}>
          <Select value={out ? "out" : "in"} onChange={(e) => setOut(e.target.value === "out")}><option value="out">{tr("Money out")}</option><option value="in">{tr("Money in")}</option></Select>
        </Field>
        <Field label={tr("Amount ({0})", b.currency)}><Input inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} placeholder="12,50" autoFocus={!tx} /></Field>
        <Field label={tr("Label")} className="sm:col-span-2"><Input value={label} maxLength={200} onChange={(e) => setLabel(e.target.value)} /></Field>
        <Field label={tr("Date")}><Input type="date" value={date} onChange={(e) => setDate(e.target.value)} /></Field>
        <Field label={tr("Account")}>
          <Select value={acc} onChange={(e) => setAcc(e.target.value)}>{b.accountList.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</Select>
        </Field>
        <Field label={tr("Category")} className="sm:col-span-2"><CategorySelect b={b} value={cat} onChange={setCat} empty={tx ? tr("To classify") : tr("Chosen by the rules")} /></Field>
        <Field label={tr("Note")} className="sm:col-span-2"><Input value={note} maxLength={500} onChange={(e) => setNote(e.target.value)} /></Field>
      </div>
      <ErrorBox error={save.error ?? del.error} />
    </Modal>
  );
}

/* ---------- Import ---------- */

function ImportModal({ b, account, onClose }: { b: Budget; account: string; onClose: () => void }) {
  const [acc, setAcc] = useState(account || b.accountList[0]?.id || "");
  const [file, setFile] = useState<File | null>(null);
  const [data, setData] = useState("");
  const [preview, setPreview] = useState<Preview | null>(null);
  const [mapping, setMapping] = useState<Mapping | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const { toast } = useUI();
  const run = async (d: string, m: Mapping | null, a: string) => {
    setBusy(true);
    setError(null);
    try {
      const p = await api.post<Preview>(`/api/budget/${b.id}/import`, { account: a, name: file?.name ?? "", data: d, preview: true, mapping: m });
      setPreview(p);
      if (p.mapping) setMapping(p.mapping);
    } catch (e) {
      setError(e);
      setPreview(null);
    } finally {
      setBusy(false);
    }
  };
  const pick = async (f: File | undefined) => {
    if (!f) return;
    setFile(f);
    setPreview(null);
    setMapping(null);
    if (f.size > MAX_FILE) { setError(new Error(tr("The file is too large (2 MB at most)."))); return; }
    const d = await fileBase64(f);
    setData(d);
    void run(d, null, acc);
  };
  const save = useAction(() => api.post<{ import: { added: number; skipped: number }; classified: number }>(`/api/budget/${b.id}/import`, { account: acc, name: file?.name ?? "", data, mapping: preview?.format === "csv" ? mapping : null }), {
    onDone: (r) => { toast(trn(r.import.added, "{0} transaction added", "{0} transactions added", r.import.added) + (r.classified ? " · " + trn(r.classified, "{0} classified", "{0} classified", r.classified) : "")); onClose(); },
  });
  const setCol = (k: keyof Mapping, v: number) => { const m = { ...(mapping as Mapping), [k]: v }; setMapping(m); void run(data, m, acc); };
  const cols = preview?.columns ?? [];
  const colSel = (k: "date" | "label" | "amount" | "debit" | "credit", label: string) => (
    <Field label={label}>
      <Select value={String(mapping?.[k] ?? -1)} onChange={(e) => setCol(k, Number(e.target.value))}>
        <option value="-1">—</option>
        {cols.map((c, i) => <option key={i} value={i}>{c}</option>)}
      </Select>
    </Field>
  );
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><FileUp size={16} />{tr("Import a bank statement")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!preview || preview.new === 0 || !!preview.problem} onClick={() => save.mutate()}>
        {preview && preview.new > 0 ? trn(preview.new, "Add {0} transaction", "Add {0} transactions", preview.new) : tr("Import")}
      </Button>
    </>}>
      <div className="space-y-4 text-[13.5px]">
        <p className="text-muted">{tr("In your bank's website, download the statement of the account as a CSV, OFX or QIF file, then choose it here. Transactions already in the budget are skipped, so importing the same months again is safe.")}</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("Account")}>
            <Select value={acc} onChange={(e) => { setAcc(e.target.value); if (data) void run(data, mapping, e.target.value); }}>{b.accountList.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</Select>
          </Field>
          <Field label={tr("File")}>
            <input type="file" accept=".csv,.ofx,.qfx,.qif,.txt,text/csv" onChange={(e) => void pick(e.target.files?.[0])} className="block w-full text-[13px] file:mr-3 file:rounded-lg file:border-0 file:bg-panel-2 file:px-3 file:py-1.5 file:text-fg" />
          </Field>
        </div>
        {busy && <Spinner label={tr("Reading the file…")} />}
        <ErrorBox error={error ?? save.error} />
        {preview && !busy && (
          <div className="space-y-3">
            {preview.problem ? <Notice tone="warn">{tr("The columns of this file were not recognised: choose which column holds the date and the amount.")}</Notice> : (
              <div className="flex flex-wrap gap-2">
                <Badge tone="accent">{preview.format.toUpperCase()}</Badge>
                {preview.from && <Badge>{dayName(preview.from)} → {dayName(preview.to)}</Badge>}
                <Badge tone="ok">{trn(preview.new, "{0} new transaction", "{0} new transactions", preview.new)}</Badge>
                {preview.duplicates > 0 && <Badge>{trn(preview.duplicates, "{0} already here", "{0} already here", preview.duplicates)}</Badge>}
                {preview.ignored > 0 && <Badge>{trn(preview.ignored, "{0} line skipped (not a transaction)", "{0} lines skipped (not transactions)", preview.ignored)}</Badge>}
              </div>
            )}
            {preview.format === "csv" && mapping && (
              <details open={!!preview.problem} className="rounded-lg border border-line p-3">
                <summary className="cursor-pointer text-[13px] font-medium"><SlidersHorizontal size={13} className="mr-1.5 inline" />{tr("Columns of the file")}</summary>
                <div className="mt-3 grid gap-3 sm:grid-cols-3">
                  {colSel("date", tr("Date"))}{colSel("label", tr("Label"))}{colSel("amount", tr("Amount"))}
                  {colSel("debit", tr("Debit (if separate)"))}{colSel("credit", tr("Credit (if separate)"))}
                  <Field label={tr("Dates written")}>
                    <Select value={mapping.dayFirst ? "dm" : "md"} onChange={(e) => { const m = { ...mapping, dayFirst: e.target.value === "dm" }; setMapping(m); void run(data, m, acc); }}>
                      <option value="dm">{tr("day/month/year")}</option><option value="md">{tr("month/day/year")}</option>
                    </Select>
                  </Field>
                </div>
                {preview.lines.length > 0 && (
                  <div className="mt-3 overflow-x-auto"><table className="text-[11.5px]"><tbody>
                    {preview.lines.map((l, i) => <tr key={i}>{l.map((c, j) => <td key={j} className="border border-line px-1.5 py-0.5 whitespace-nowrap">{c}</td>)}</tr>)}
                  </tbody></table></div>
                )}
              </details>
            )}
            {preview.sample.length > 0 && (
              <div className="overflow-x-auto rounded-lg border border-line">
                <table className="w-full text-[12.5px]">
                  <thead><tr className="text-left text-muted"><th className="px-3 py-2">{tr("Date")}</th><th className="px-3 py-2">{tr("Label")}</th><th className="px-3 py-2">{tr("Category")}</th><th className="px-3 py-2 text-right">{tr("Amount")}</th></tr></thead>
                  <tbody>
                    {preview.sample.map((r, i) => (
                      <tr key={i} className="border-t border-line">
                        <td className="px-3 py-1.5 whitespace-nowrap">{dayName(r.date)}</td>
                        <td className="max-w-[280px] truncate px-3 py-1.5">{r.label}</td>
                        <td className="px-3 py-1.5 text-muted">{r.category || tr("To classify")}</td>
                        <td className={cx("px-3 py-1.5 text-right tabular-nums whitespace-nowrap", r.amount > 0 && "text-ok")}>{money(r.amount, b.currency)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                {preview.new > preview.sample.length && <p className="border-t border-line px-3 py-1.5 text-[12px] text-muted">{tr("…and {0} more", preview.new - preview.sample.length)}</p>}
              </div>
            )}
          </div>
        )}
      </div>
    </Modal>
  );
}

/* ---------- Managing the budget ---------- */

type ManageTab = "accounts" | "categories" | "rules" | "recurring" | "imports";

function AccountsTab({ b }: { b: Budget }) {
  const { confirm } = useUI();
  const [edit, setEdit] = useState<Partial<Account> | null>(null);
  const [opening, setOpening] = useState("");
  const save = useAction(() => {
    const body = { name: edit!.name, kind: edit!.kind ?? "current", opening: parseMoney(opening) ?? 0 };
    return edit!.id ? api.put(`/api/budget/${b.id}/accounts/${edit!.id}`, body) : api.post(`/api/budget/${b.id}/accounts`, body);
  }, { success: tr("Saved"), onDone: () => setEdit(null) });
  const del = useAction((a: Account) => api.del(`/api/budget/${b.id}/accounts/${a.id}`), { success: tr("Account deleted") });
  const open = (a: Partial<Account>) => { setEdit(a); setOpening(a.opening ? moneyInput(a.opening) : ""); };
  return (
    <div className="space-y-3">
      <ul className="divide-y divide-line rounded-lg border border-line">
        {b.accountList.map((a) => (
          <li key={a.id} className="flex items-center gap-3 px-3 py-2.5 text-[13.5px]">
            <div className="min-w-0 flex-1"><div className="font-medium truncate">{a.name}</div><div className="text-[12px] text-muted">{kindName(a.kind)} · {trn(a.tx, "{0} transaction", "{0} transactions", a.tx)}</div></div>
            <div className="tabular-nums">{money(a.balance, b.currency)}</div>
            {b.canEdit && <IconButton title={tr("Edit")} onClick={() => open(a)}><Pencil size={15} /></IconButton>}
            {b.canEdit && <IconButton title={tr("Delete")} onClick={async () => {
              if (await confirm({ title: tr("Delete the account \"{0}\"?", a.name), text: trn(a.tx, "Its {0} transaction is deleted with it.", "Its {0} transactions are deleted with it.", a.tx), confirm: tr("Delete"), danger: true })) del.mutate(a);
            }}><Trash2 size={15} /></IconButton>}
          </li>
        ))}
      </ul>
      <p className="text-[12px] text-muted">{tr("Only a name: the budget never asks for the bank's account number or passwords.")}</p>
      {b.canEdit && !edit && <Button icon={<Plus size={15} />} onClick={() => open({ kind: "current", name: "" })}>{tr("Add an account")}</Button>}
      {edit && (
        <div className="grid gap-3 rounded-lg border border-line p-3 sm:grid-cols-3">
          <Field label={tr("Name")}><Input value={edit.name ?? ""} maxLength={60} onChange={(e) => setEdit({ ...edit, name: e.target.value })} autoFocus /></Field>
          <Field label={tr("Kind")}>
            <Select value={edit.kind} onChange={(e) => setEdit({ ...edit, kind: e.target.value as Account["kind"] })}>
              {(["current", "savings", "cash"] as const).map((k) => <option key={k} value={k}>{kindName(k)}</option>)}
            </Select>
          </Field>
          <Field label={tr("Balance before the first transaction")} hint={tr("To see the real balance; 0 if unsure.")}><Input inputMode="decimal" value={opening} onChange={(e) => setOpening(e.target.value)} /></Field>
          <div className="flex gap-2 sm:col-span-3">
            <Button onClick={() => setEdit(null)}>{tr("Cancel")}</Button>
            <Button variant="primary" loading={save.isPending} disabled={!edit.name?.trim() || (opening !== "" && parseMoney(opening) === null)} onClick={() => save.mutate()}>{tr("Save")}</Button>
          </div>
        </div>
      )}
      <ErrorBox error={save.error ?? del.error} />
    </div>
  );
}

function CategoriesTab({ b }: { b: Budget }) {
  const { confirm } = useUI();
  const [edit, setEdit] = useState<Partial<Category> | null>(null);
  const [limit, setLimit] = useState("");
  const save = useAction(() => {
    const body = { name: edit!.name, color: edit!.color, income: !!edit!.income, limit: parseMoney(limit) ?? 0 };
    return edit!.id ? api.put(`/api/budget/${b.id}/categories/${edit!.id}`, body) : api.post(`/api/budget/${b.id}/categories`, body);
  }, { success: tr("Saved"), onDone: () => setEdit(null) });
  const del = useAction((c: Category) => api.del(`/api/budget/${b.id}/categories/${c.id}`), { success: tr("Category deleted") });
  const open = (c: Partial<Category>) => { setEdit(c); setLimit(c.limit ? moneyInput(c.limit) : ""); };
  return (
    <div className="space-y-3">
      <p className="text-[12.5px] text-muted">{tr("A planned amount per month shows how much is left in the category; it is only a marker, nothing is blocked.")}</p>
      <ul className="divide-y divide-line rounded-lg border border-line">
        {b.categories.map((c) => (
          <li key={c.id} className="flex items-center gap-3 px-3 py-2 text-[13.5px]">
            <span className="h-3 w-3 shrink-0 rounded-full" style={{ background: c.color }} />
            <span className="min-w-0 flex-1 truncate">{c.name}{c.income && <Badge tone="ok">{tr("Income")}</Badge>}</span>
            {!!c.limit && <span className="text-[12px] text-muted tabular-nums">{tr("{0} per month", money(c.limit, b.currency))}</span>}
            {b.canEdit && <IconButton title={tr("Edit")} onClick={() => open(c)}><Pencil size={15} /></IconButton>}
            {b.canEdit && <IconButton title={tr("Delete")} onClick={async () => {
              if (await confirm({ title: tr("Delete the category \"{0}\"?", c.name), text: tr("Its transactions go back to \"To classify\" and its rules are deleted."), confirm: tr("Delete"), danger: true })) del.mutate(c);
            }}><Trash2 size={15} /></IconButton>}
          </li>
        ))}
      </ul>
      {b.canEdit && !edit && <Button icon={<Plus size={15} />} onClick={() => open({ name: "", color: COLORS[b.categories.length % COLORS.length] })}>{tr("Add a category")}</Button>}
      {edit && (
        <div className="grid gap-3 rounded-lg border border-line p-3 sm:grid-cols-2">
          <Field label={tr("Name")}><Input value={edit.name ?? ""} maxLength={60} onChange={(e) => setEdit({ ...edit, name: e.target.value })} autoFocus /></Field>
          <Field label={tr("Planned per month ({0})", b.currency)} hint={tr("Empty: none.")}><Input inputMode="decimal" value={limit} onChange={(e) => setLimit(e.target.value)} /></Field>
          <Field label={tr("Color")}>
            <div className="flex flex-wrap gap-1.5">{COLORS.map((col) => <button key={col} type="button" aria-label={col} onClick={() => setEdit({ ...edit, color: col })} className={cx("h-6 w-6 rounded-full", edit.color === col && "ring-2 ring-fg ring-offset-2 ring-offset-panel")} style={{ background: col }} />)}</div>
          </Field>
          <div className="pt-6"><Switch checked={!!edit.income} onChange={(v) => setEdit({ ...edit, income: v })} label={tr("Money coming in (income)")} /></div>
          <div className="flex gap-2 sm:col-span-2">
            <Button onClick={() => setEdit(null)}>{tr("Cancel")}</Button>
            <Button variant="primary" loading={save.isPending} disabled={!edit.name?.trim() || (limit !== "" && parseMoney(limit) === null)} onClick={() => save.mutate()}>{tr("Save")}</Button>
          </div>
        </div>
      )}
      <ErrorBox error={save.error ?? del.error} />
    </div>
  );
}

function RulesTab({ b }: { b: Budget }) {
  const [match, setMatch] = useState("");
  const [cat, setCat] = useState("");
  const [filter, setFilter] = useState("");
  const [showDefaults, setShowDefaults] = useState(false);
  const add = useAction(() => api.post(`/api/budget/${b.id}/rules`, { match, category: cat, sign: 0 }), { success: tr("Rule added"), onDone: () => setMatch("") });
  const del = useAction((id: string) => api.del(`/api/budget/${b.id}/rules/${id}`));
  const apply = useAction(() => api.post<{ changed: number }>(`/api/budget/${b.id}/rules/apply`), { success: (r) => trn(r.changed, "{0} transaction classified again", "{0} transactions classified again", r.changed) });
  const f = filter.trim().toLowerCase();
  const rules = b.rules.filter((r) => (showDefaults || !r.default) && (!f || r.match.toLowerCase().includes(f) || b.categories.find((c) => c.id === r.category)?.name.toLowerCase().includes(f)));
  const ndef = b.rules.filter((r) => r.default).length;
  return (
    <div className="space-y-3">
      <p className="text-[12.5px] text-muted">{tr("A rule puts every transaction whose label contains a text in a category. The newest rule wins. A category you chose yourself for a transaction is never changed by the rules.")}</p>
      {b.canEdit && (
        <div className="flex flex-wrap items-end gap-2">
          <Field label={tr("When the label contains")} className="min-w-[160px] flex-1"><Input value={match} maxLength={60} onChange={(e) => setMatch(e.target.value)} placeholder="NETFLIX" /></Field>
          <Field label={tr("Category")} className="min-w-[160px] flex-1"><CategorySelect b={b} value={cat} onChange={setCat} empty="—" /></Field>
          <Button variant="primary" loading={add.isPending} disabled={!match.trim() || !cat} onClick={() => add.mutate()}>{tr("Add")}</Button>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-3">
        <div className="relative min-w-[160px] flex-1"><Search size={14} className="absolute left-2.5 top-2.5 text-muted" /><Input className="pl-8" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={tr("Search")} /></div>
        <Checkbox checked={showDefaults} onChange={setShowDefaults} label={trn(ndef, "Show the {0} usual rule", "Show the {0} usual rules", ndef)} />
        {b.canEdit && <Button size="sm" loading={apply.isPending} onClick={() => apply.mutate()}>{tr("Run the rules again")}</Button>}
      </div>
      {rules.length === 0 ? <p className="text-[13px] text-muted">{tr("No rule of yours yet: classify a transaction and tick \"Do the same…\" to make one.")}</p> : (
        <ul className="max-h-[40vh] divide-y divide-line overflow-y-auto rounded-lg border border-line">
          {rules.map((r) => {
            const c = b.categories.find((x) => x.id === r.category);
            return (
              <li key={r.id} className="flex items-center gap-3 px-3 py-2 text-[13px]">
                <span className="min-w-0 flex-1 truncate">« {r.match} » → <span style={{ color: c?.color }}>●</span> {c?.name}{r.sign === 1 && <span className="text-muted"> ({tr("income only")})</span>}{r.sign === -1 && <span className="text-muted"> ({tr("spending only")})</span>}</span>
                {b.canEdit && <IconButton title={tr("Delete")} onClick={() => del.mutate(r.id)}><Trash2 size={15} /></IconButton>}
              </li>
            );
          })}
        </ul>
      )}
      <ErrorBox error={add.error ?? del.error ?? apply.error} />
    </div>
  );
}

function RecurringTab({ b }: { b: Budget }) {
  const sugg = useQuery({ queryKey: ["budget-suggestions", b.id], queryFn: () => api.get<Omit<Recurring, "id">[]>(`/api/budget/${b.id}/suggestions`) });
  const [edit, setEdit] = useState<Partial<Recurring> | null>(null);
  const [amount, setAmount] = useState("");
  const body = (r: Partial<Recurring>, cents: number) => ({ label: r.label, amount: cents, category: r.category ?? "", account: r.account ?? "", every: r.every ?? "month", start: r.start, match: r.match ?? "" });
  const save = useAction(() => {
    const cents = -Math.abs(parseMoney(amount) ?? 0);
    return edit!.id ? api.put(`/api/budget/${b.id}/recurring/${edit!.id}`, body(edit!, cents)) : api.post(`/api/budget/${b.id}/recurring`, body(edit!, cents));
  }, { success: tr("Saved"), onDone: () => setEdit(null) });
  const accept = useAction((r: Omit<Recurring, "id">) => api.post(`/api/budget/${b.id}/recurring`, body(r, r.amount)), { success: tr("Recurring expense added") });
  const del = useAction((id: string) => api.del(`/api/budget/${b.id}/recurring/${id}`));
  const open = (r: Partial<Recurring>) => { setEdit(r); setAmount(r.amount ? moneyInput(Math.abs(r.amount)) : ""); };
  return (
    <div className="space-y-3">
      <p className="text-[12.5px] text-muted">{tr("Rent, loans, subscriptions: the month shows them as expected, then paid when a transaction of the statement matches.")}</p>
      {b.recurring.length > 0 && (
        <ul className="divide-y divide-line rounded-lg border border-line">
          {b.recurring.map((r) => (
            <li key={r.id} className="flex items-center gap-3 px-3 py-2 text-[13.5px]">
              <div className="min-w-0 flex-1"><div className="truncate font-medium">{r.label}</div><div className="text-[12px] text-muted">{everyName(r.every)} · {tr("from {0}", dayName(r.start))}</div></div>
              <span className="tabular-nums">{money(r.amount, b.currency)}</span>
              {b.canEdit && <IconButton title={tr("Edit")} onClick={() => open(r)}><Pencil size={15} /></IconButton>}
              {b.canEdit && <IconButton title={tr("Delete")} onClick={() => del.mutate(r.id)}><Trash2 size={15} /></IconButton>}
            </li>
          ))}
        </ul>
      )}
      {b.canEdit && !!sugg.data?.length && !edit && (
        <div className="rounded-lg border border-dashed border-line p-3">
          <div className="mb-2 text-[13px] font-medium">{tr("Found in your statements: they come back every month")}</div>
          <ul className="space-y-1.5">
            {sugg.data.map((s) => (
              <li key={s.match} className="flex items-center gap-3 text-[13px]">
                <span className="min-w-0 flex-1 truncate">{s.label}</span><span className="tabular-nums">{money(s.amount, b.currency)}</span>
                <Button size="sm" icon={<Plus size={14} />} loading={accept.isPending} onClick={() => accept.mutate(s)}>{tr("Add")}</Button>
              </li>
            ))}
          </ul>
        </div>
      )}
      {b.canEdit && !edit && <Button icon={<Plus size={15} />} onClick={() => open({ every: "month", start: today(), label: "" })}>{tr("Add a recurring expense")}</Button>}
      {edit && (
        <div className="grid gap-3 rounded-lg border border-line p-3 sm:grid-cols-2">
          <Field label={tr("Name")}><Input value={edit.label ?? ""} maxLength={60} onChange={(e) => setEdit({ ...edit, label: e.target.value })} autoFocus /></Field>
          <Field label={tr("Amount ({0})", b.currency)}><Input inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} /></Field>
          <Field label={tr("How often")}>
            <Select value={edit.every} onChange={(e) => setEdit({ ...edit, every: e.target.value as Every })}>{(["week", "month", "quarter", "year"] as const).map((x) => <option key={x} value={x}>{everyName(x)}</option>)}</Select>
          </Field>
          <Field label={tr("Next date")}><Input type="date" value={edit.start ?? ""} onChange={(e) => setEdit({ ...edit, start: e.target.value })} /></Field>
          <Field label={tr("Category")}><CategorySelect b={b} value={edit.category ?? ""} onChange={(v) => setEdit({ ...edit, category: v })} empty="—" /></Field>
          <Field label={tr("Recognised in the bank label by")} hint={tr("Empty: its name.")}><Input value={edit.match ?? ""} maxLength={60} onChange={(e) => setEdit({ ...edit, match: e.target.value })} /></Field>
          <div className="flex gap-2 sm:col-span-2">
            <Button onClick={() => setEdit(null)}>{tr("Cancel")}</Button>
            <Button variant="primary" loading={save.isPending} disabled={!edit.label?.trim() || !parseMoney(amount) || !edit.start} onClick={() => save.mutate()}>{tr("Save")}</Button>
          </div>
        </div>
      )}
      <ErrorBox error={save.error ?? accept.error ?? del.error} />
    </div>
  );
}

function ImportsTab({ b }: { b: Budget }) {
  const { confirm } = useUI();
  const undo = useAction((id: string) => api.del(`/api/budget/${b.id}/imports/${id}`), { success: tr("Import undone") });
  if (!b.imports.length) return <p className="text-[13px] text-muted">{tr("No statement imported yet.")}</p>;
  return (
    <div className="space-y-3">
      <ul className="divide-y divide-line rounded-lg border border-line">
        {b.imports.map((im) => (
          <li key={im.id} className="flex items-center gap-3 px-3 py-2 text-[13px]">
            <div className="min-w-0 flex-1">
              <div className="truncate font-medium">{im.name}</div>
              <div className="text-[12px] text-muted">{dateTime(im.at)} · {im.by} · {b.accountList.find((a) => a.id === im.account)?.name} · {trn(im.added, "{0} transaction added", "{0} transactions added", im.added)}</div>
            </div>
            {b.canEdit && <Button size="sm" icon={<Undo2 size={14} />} onClick={async () => {
              if (await confirm({ title: tr("Undo this import?"), text: trn(im.added, "The {0} transaction it added is removed (even if you classified it).", "The {0} transactions it added are removed (even if you classified them).", im.added), confirm: tr("Undo"), danger: true })) undo.mutate(im.id);
            }}>{tr("Undo")}</Button>}
          </li>
        ))}
      </ul>
      <ErrorBox error={undo.error} />
    </div>
  );
}

function ManageModal({ b, tab, onClose }: { b: Budget; tab: ManageTab; onClose: () => void }) {
  const [t, setT] = useState<ManageTab>(tab);
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{b.name}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <div className="mb-4 overflow-x-auto">
        <Tabs value={t} onChange={setT} tabs={[
          { id: "accounts", label: tr("Accounts") }, { id: "categories", label: tr("Categories") }, { id: "rules", label: tr("Rules") },
          { id: "recurring", label: tr("Recurring") }, { id: "imports", label: tr("Imports") },
        ]} />
      </div>
      {t === "accounts" && <AccountsTab b={b} />}
      {t === "categories" && <CategoriesTab b={b} />}
      {t === "rules" && <RulesTab b={b} />}
      {t === "recurring" && <RecurringTab b={b} />}
      {t === "imports" && <ImportsTab b={b} />}
    </Modal>
  );
}

function ShareModal({ b, onClose }: { b: Budget; onClose: () => void }) {
  const people = useQuery({ queryKey: ["budget-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/budget/people") });
  const [users, setUsers] = useState<string[]>(b.share.users);
  const [groups, setGroups] = useState<string[]>(b.share.groups);
  const [edit, setEdit] = useState(!!b.share.edit);
  const save = useAction(() => api.put(`/api/budget/${b.id}/share`, { users, groups, edit }), { success: tr("Sharing saved"), onDone: onClose });
  const toggle = (l: string[], set: (v: string[]) => void, x: string) => set(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", b.name)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Choose who in the family sees this budget. Only you can delete it or change who has it; administrators do not see it either.")}</p>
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
              <option value="read">{tr("See it only")}</option>
              <option value="edit">{tr("See it, import statements and classify")}</option>
            </Select>
          </Field>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function BudgetSettingsModal({ b, onClose, onDeleted }: { b: Budget; onClose: () => void; onDeleted: () => void }) {
  const { confirm } = useUI();
  const [name, setName] = useState(b.name);
  const [currency, setCurrency] = useState(b.currency);
  const save = useAction(() => api.put(`/api/budget/${b.id}`, { name, currency }), { success: tr("Saved"), onDone: onClose });
  const del = useAction(() => api.del(`/api/budget/${b.id}`), { success: tr("Budget deleted"), onDone: onDeleted });
  return (
    <Modal open onClose={onClose} title={tr("Budget settings")} footer={<>
      <Button variant="danger" className="mr-auto" loading={del.isPending} onClick={async () => {
        if (await confirm({ title: tr("Delete the budget \"{0}\"?", b.name), text: tr("Its accounts, categories and every transaction are deleted, for everyone it is shared with. This cannot be undone."), confirm: tr("Delete"), danger: true, typeToConfirm: b.name })) del.mutate();
      }}>{tr("Delete")}</Button>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!name.trim()} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <Field label={tr("Name")}><Input value={name} maxLength={60} onChange={(e) => setName(e.target.value)} /></Field>
        <Field label={tr("Currency")}>
          <Select value={currency} onChange={(e) => setCurrency(e.target.value)}>{[...new Set([b.currency, ...CURRENCIES])].map((c) => <option key={c} value={c}>{c}</option>)}</Select>
        </Field>
        <ErrorBox error={save.error ?? del.error} />
      </div>
    </Modal>
  );
}

function AppSettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["budget-settings"], queryFn: () => api.get<{ off: boolean; count: number }>("/api/budget/settings") });
  const [off, setOff] = useState<boolean | null>(null);
  useEffect(() => { if (s.data && off === null) setOff(s.data.off); }, [s.data, off]);
  const save = useAction(() => api.put("/api/budget/settings", { off }), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Budget app settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={off === null} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {off === null ? <Spinner /> : (
        <div className="space-y-4">
          <Switch checked={!off} onChange={(v) => setOff(!v)} label={tr("Budget app turned on")} hint={tr("Turned off, it leaves everyone's menus; the budgets are kept.")} />
          <p className="text-[12px] text-muted">{trn(s.data?.count ?? 0, "{0} budget on this NAS.", "{0} budgets on this NAS.", s.data?.count ?? 0)} {tr("Administrators cannot open the budgets of others. They are saved with the configuration backup when it includes the secrets (encrypted).")}</p>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Page ---------- */

function BudgetView({ b, me, budgets, onSelect, onNew }: { b: Budget; me: Me; budgets: BudgetSummary[]; onSelect: (id: string) => void; onNew: () => void }) {
  const [month, setMonth] = useState(thisMonth());
  const [account, setAccount] = useState("");
  const [catFilter, setCatFilter] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const [dialog, setDialog] = useState<null | { k: "import" } | { k: "tx"; tx?: Tx } | { k: "classify"; tx: Tx; cat: string } | { k: "manage"; tab: ManageTab } | { k: "share" } | { k: "settings" } | { k: "app" }>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const m = useQuery({
    queryKey: ["budget-month", b.id, month, account],
    queryFn: () => api.get<MonthAnswer>(`/api/budget/${b.id}/month?${new URLSearchParams({ m: month, account })}`),
    placeholderData: (p) => p,
  });
  useEffect(() => { if (account && !b.accountList.some((a) => a.id === account)) setAccount(""); }, [b.accountList, account]);
  const cat = (id?: string) => b.categories.find((c) => c.id === id);
  const view = m.data?.view;
  const txs = useMemo(() => {
    const q = search.trim().toLowerCase();
    return (view?.tx ?? []).filter((t) => (catFilter === null || (t.category ?? "") === catFilter) && (!q || t.label.toLowerCase().includes(q) || (t.note ?? "").toLowerCase().includes(q)));
  }, [view, catFilter, search]);
  const balance = b.accountList.filter((a) => !account || a.id === account).reduce((s, a) => s + a.balance, 0);
  const pickCat = (id: string) => { setCatFilter(id); listRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }); };
  const empty = b.tx === 0;
  const close = () => setDialog(null);

  return (
    <div>
      <PageHeader title={tr("Budget")} icon={<Wallet size={20} />} subtitle={tr("Plain tracking of the household's money: no bank connection, no advice.")} actions={<>
        {budgets.length > 1 || b.mine ? (
          <Select aria-label={tr("Budget")} value={b.id} onChange={(e) => (e.target.value === "+" ? onNew() : onSelect(e.target.value))}>
            {budgets.map((x) => <option key={x.id} value={x.id}>{x.name}{x.mine ? "" : ` (${x.owner})`}</option>)}
            <option value="+">{tr("New budget…")}</option>
          </Select>
        ) : null}
        {b.canEdit && <Button variant="primary" icon={<FileUp size={15} />} onClick={() => setDialog({ k: "import" })}>{tr("Import a statement")}</Button>}
        {b.canEdit && <Button icon={<Plus size={15} />} onClick={() => setDialog({ k: "tx" })}>{tr("Add")}</Button>}
        <IconButton title={tr("Accounts, categories and rules")} onClick={() => setDialog({ k: "manage", tab: "accounts" })}><Tags size={17} /></IconButton>
        {b.mine && <IconButton title={tr("Share")} onClick={() => setDialog({ k: "share" })}><Share2 size={17} /></IconButton>}
        {b.mine && <IconButton title={tr("Budget settings")} onClick={() => setDialog({ k: "settings" })}><Pencil size={17} /></IconButton>}
        {me.role === "admin" && <IconButton title={tr("Budget app settings")} onClick={() => setDialog({ k: "app" })}><Settings size={17} /></IconButton>}
      </>} />

      {!b.mine && <Notice>{b.canEdit ? tr("Budget of {0}, shared with you: you can import and classify.", b.owner) : tr("Budget of {0}, shared with you to see only.", b.owner)}</Notice>}

      {empty ? (
        <Empty icon={<PiggyBank />} title={tr("No transaction yet")} text={tr("Start by importing a statement downloaded from your bank's website (CSV, OFX or QIF), or type in an expense.")}
          action={b.canEdit ? <div className="flex flex-wrap justify-center gap-2"><Button variant="primary" icon={<FileUp size={15} />} onClick={() => setDialog({ k: "import" })}>{tr("Import a statement")}</Button><Button icon={<Plus size={15} />} onClick={() => setDialog({ k: "tx" })}>{tr("Add a transaction")}</Button></div> : undefined} />
      ) : (
        <div className="space-y-5">
          <div className="flex flex-wrap items-center gap-2">
            <div className="flex items-center gap-1">
              <IconButton title={tr("Previous month")} onClick={() => setMonth(addMonths(month, -1))}><ChevronLeft size={18} /></IconButton>
              <div className="min-w-[150px] text-center text-[15px] font-semibold capitalize">{monthName(month)}</div>
              <IconButton title={tr("Next month")} onClick={() => setMonth(addMonths(month, 1))}><ChevronRight size={18} /></IconButton>
            </div>
            {month !== thisMonth() && <Button size="sm" onClick={() => setMonth(thisMonth())}>{tr("This month")}</Button>}
            {b.accountList.length > 1 && (
              <Select aria-label={tr("Account")} value={account} onChange={(e) => setAccount(e.target.value)} className="ml-auto max-w-[220px]">
                <option value="">{tr("All accounts")}</option>
                {b.accountList.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
              </Select>
            )}
          </div>

          {m.error ? <ErrorBox error={m.error} /> : !view ? <Spinner /> : (
            <>
              <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <Stat label={tr("Money in")} value={money(view.income, b.currency)} icon={<ArrowDownLeft size={20} />} tone="ok" />
                <Stat label={tr("Money out")} value={money(view.expense, b.currency)} icon={<ArrowUpRight size={20} />} tone="danger" />
                <Stat label={tr("Difference")} value={money(view.income - view.expense, b.currency, true)} icon={<Wallet size={20} />} tone={view.income >= view.expense ? "ok" : "warn"} />
                <Stat label={tr("Balance today")} value={money(balance, b.currency)} icon={<PiggyBank size={20} />} sub={tr("All transactions kept here")} />
              </div>

              <div className="grid gap-5 lg:grid-cols-2">
                <Card title={tr("Spending by category")}><CategoryBars b={b} view={view} onPick={pickCat} /></Card>
                <Card title={tr("Twelve months")}>{m.data && <HistoryChart b={b} history={m.data.history} month={month} onPick={setMonth} />}</Card>
              </div>

              {view.due.length > 0 && (
                <Card title={<span className="flex items-center gap-2"><CalendarClock size={15} />{tr("Recurring expenses this month")}</span>} actions={<Button size="sm" icon={<Repeat size={14} />} onClick={() => setDialog({ k: "manage", tab: "recurring" })}>{tr("Manage")}</Button>}>
                  <ul className="grid gap-2 sm:grid-cols-2">
                    {view.due.map((d) => (
                      <li key={d.id + d.date} className="flex items-center gap-3 rounded-lg bg-panel-2 px-3 py-2 text-[13px]">
                        {d.paid ? <Check size={16} className="shrink-0 text-ok" /> : <CalendarClock size={16} className="shrink-0 text-muted" />}
                        <div className="min-w-0 flex-1"><div className="truncate">{d.label}</div><div className="text-[12px] text-muted">{d.paid ? tr("Paid") : tr("Expected on {0}", dayName(d.date))}</div></div>
                        <span className="tabular-nums">{money(d.amount, b.currency)}</span>
                      </li>
                    ))}
                  </ul>
                  {(() => {
                    const left = view.due.filter((d) => !d.paid).reduce((s, d) => s + d.amount, 0);
                    return left !== 0 ? <p className="mt-3 text-[12.5px] text-muted">{tr("Still expected this month: {0}", money(left, b.currency))}</p> : null;
                  })()}
                </Card>
              )}

              <div ref={listRef} className="scroll-mt-4">
                <Card pad={false} title={trn(view.tx.length, "{0} transaction", "{0} transactions", view.tx.length)} actions={<>
                  {view.toClassify > 0 && <Button size="sm" variant={catFilter === "" ? "primary" : "secondary"} icon={<ListFilter size={14} />} onClick={() => setCatFilter(catFilter === "" ? null : "")}>{trn(view.toClassify, "{0} to classify", "{0} to classify", view.toClassify)}</Button>}
                  {catFilter && <Button size="sm" onClick={() => setCatFilter(null)}>{cat(catFilter)?.name} ✕</Button>}
                  <div className="relative"><Search size={14} className="absolute left-2.5 top-2.5 text-muted" /><Input className="w-[180px] pl-8" value={search} onChange={(e) => setSearch(e.target.value)} placeholder={tr("Search")} /></div>
                </>}>
                  {txs.length === 0 ? <p className="px-5 py-6 text-center text-[13px] text-muted">{tr("No transaction here this month.")}</p> : (
                    <ul className="divide-y divide-line">
                      {txs.map((t) => {
                        const c = cat(t.category);
                        return (
                          <li key={t.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5 text-[13px] sm:flex-nowrap">
                            <span className="w-14 shrink-0 text-[12px] text-muted">{dayName(t.date)}</span>
                            <button type="button" className="min-w-0 flex-1 text-left" onClick={() => setDialog({ k: "tx", tx: t })}>
                              <div className="truncate">{t.label}</div>
                              {(t.note || (!account && b.accountList.length > 1)) && <div className="truncate text-[11.5px] text-muted">{[!account && b.accountList.length > 1 ? b.accountList.find((a) => a.id === t.account)?.name : "", t.note].filter(Boolean).join(" · ")}</div>}
                            </button>
                            <span className={cx("order-last w-full text-right tabular-nums sm:order-none sm:w-28", t.amount > 0 && "text-ok")}>{money(t.amount, b.currency)}</span>
                            <div className="w-full sm:w-52">
                              {b.canEdit ? (
                                <CategorySelect b={b} value={t.category ?? ""} onChange={(v) => setDialog({ k: "classify", tx: t, cat: v })} />
                              ) : <span className="text-muted">{c ? <><span style={{ color: c.color }}>●</span> {c.name}</> : tr("To classify")}</span>}
                            </div>
                          </li>
                        );
                      })}
                    </ul>
                  )}
                </Card>
              </div>
            </>
          )}
        </div>
      )}

      {dialog?.k === "import" && <ImportModal b={b} account={account} onClose={close} />}
      {dialog?.k === "tx" && <TxModal b={b} tx={dialog.tx} account={account} onClose={close} />}
      {dialog?.k === "classify" && <ClassifyModal b={b} tx={dialog.tx} category={dialog.cat} onClose={close} />}
      {dialog?.k === "manage" && <ManageModal b={b} tab={dialog.tab} onClose={close} />}
      {dialog?.k === "share" && <ShareModal b={b} onClose={close} />}
      {dialog?.k === "settings" && <BudgetSettingsModal b={b} onClose={close} onDeleted={() => { close(); onSelect(""); }} />}
      {dialog?.k === "app" && <AppSettingsModal onClose={close} />}
    </div>
  );
}

export default function BudgetPage({ me }: { me: Me }) {
  const [sel, setSel] = useState<string>(() => localStorage.getItem(LAST) ?? "");
  const [creating, setCreating] = useState(false);
  const [appSettings, setAppSettings] = useState(false);
  const list = useQuery({ queryKey: ["budgets"], queryFn: () => api.get<{ budgets: BudgetSummary[] }>("/api/budget") });
  const budgets = list.data?.budgets ?? [];
  const id = budgets.some((x) => x.id === sel) ? sel : budgets[0]?.id ?? "";
  const b = useQuery({ queryKey: ["budget", id], queryFn: () => api.get<Budget>(`/api/budget/${id}`), enabled: !!id });
  const select = (v: string) => { setSel(v); if (v) localStorage.setItem(LAST, v); else localStorage.removeItem(LAST); };

  let body;
  if (list.error) body = <ErrorBox error={list.error} />;
  else if (list.isLoading || (id && b.isLoading)) body = <Spinner />;
  else if (!id) {
    body = (
      <>
        <PageHeader title={tr("Budget")} icon={<Wallet size={20} />} subtitle={tr("Plain tracking of the household's money: no bank connection, no advice.")}
          actions={me.role === "admin" ? <IconButton title={tr("Budget app settings")} onClick={() => setAppSettings(true)}><Settings size={17} /></IconButton> : undefined} />
        <Empty icon={<PiggyBank />} title={tr("Follow the household's money")}
          text={tr("Import the statements of your bank accounts, see each month where the money goes, plan the recurring expenses and share the budget with your family. Your data stays on the NAS.")}
          action={<Button variant="primary" icon={<Plus size={15} />} onClick={() => setCreating(true)}>{tr("Create our budget")}</Button>} />
      </>
    );
  } else if (b.error) body = <ErrorBox error={b.error} />;
  else if (b.data) body = <BudgetView b={b.data} me={me} budgets={budgets} onSelect={select} onNew={() => setCreating(true)} />;

  return (
    <div>
      {body}
      {creating && <CreateModal onClose={() => setCreating(false)} onCreated={(nid) => { select(nid); setCreating(false); }} />}
      {appSettings && <AppSettingsModal onClose={() => setAppSettings(false)} />}
    </div>
  );
}
