import { useEffect, useRef, useState, type ReactNode } from "react";
import { useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Bell, CalendarDays, Check, ChevronLeft, Eraser, Globe, ListChecks, ListTodo, Lock, Pencil, Plus, Repeat as RepeatIcon,
  Settings as Cog, Share2, ShoppingCart, Trash2, Tv, User, Users,
} from "lucide-react";
import { api } from "../lib/api";
import { cx } from "../lib/format";
import { srv, tr, trn } from "../lib/i18n";
import { dueLabel, isoDay, repeatLabel, shareLabel, sortItems, weekdayName, type ListItem, type ListShare, type ListSummary, type Repeat, type ShareMode, type TodayTask } from "../lib/lists";
import { errorDetail } from "../lib/api";
import type { Me } from "../lib/types";
import { BrowserPush } from "../components/BrowserPush";
import { Badge, Button, Empty, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Select, Spinner, Switch, useUI } from "../components/ui";
import { useItemIntent } from "../lib/intent";

// Lists & home tasks: shopping lists and household tasks shared with the
// family, checked off live (api/h_lists.go). On a phone the page shows one
// thing at a time (the lists, then the chosen list) with the add bar at the
// bottom, within reach of the thumb.

type ListDetail = { list: ListSummary; members: string[] };

/** Follows GET /api/lists/events: every change of a list reloads the lists
 * (others checking items off show up at once). Reconnects when the stream
 * ends; the lists are read every minute anyway. */
function useListsLive(enabled: boolean) {
  const qc = useQueryClient();
  useEffect(() => {
    if (!enabled) return;
    let stop = false;
    let ctrl: AbortController | null = null;
    let delay = 2000;
    let first = true;
    (async () => {
      while (!stop) {
        ctrl = new AbortController();
        try {
          const res = await fetch("/api/lists/events", { credentials: "same-origin", headers: { "X-Strata": "1" }, signal: ctrl.signal });
          if (!res.ok || !res.body) throw new Error(String(res.status));
          delay = 2000;
          // After a reconnection, changes made meanwhile are read again.
          if (!first) qc.invalidateQueries({ queryKey: ["lists"] });
          first = false;
          const reader = res.body.getReader();
          const dec = new TextDecoder();
          let buf = "";
          for (;;) {
            const { value, done } = await reader.read();
            if (done) break;
            buf += dec.decode(value, { stream: true });
            let i: number;
            let changed = false;
            while ((i = buf.indexOf("\n\n")) >= 0) {
              if (buf.slice(0, i).startsWith("data:")) changed = true;
              buf = buf.slice(i + 2);
            }
            if (changed) qc.invalidateQueries({ queryKey: ["lists"] });
          }
        } catch {
          // stream refused or cut: try again a little later
        }
        if (stop) break;
        await new Promise((r) => setTimeout(r, delay));
        delay = Math.min(delay * 2, 60_000);
      }
    })();
    return () => {
      stop = true;
      ctrl?.abort();
    };
  }, [enabled, qc]);
}

/** Calls the API, then reloads the lists; a refusal shows as a message. */
function useListCall() {
  const qc = useQueryClient();
  const { toast } = useUI();
  return useMutation({
    mutationFn: ({ method, path, body }: { method: "post" | "put" | "del"; path: string; body?: unknown }) =>
      method === "del" ? api.del(path) : api[method](path, body ?? {}),
    onSettled: () => qc.invalidateQueries({ queryKey: ["lists"] }),
    onError: (e: Error) => toast(srv(e.message), "error", errorDetail(e)),
  });
}

const kindIcon = (k: ListSummary["kind"], size = 18) => (k === "tasks" ? <ListTodo size={size} /> : <ShoppingCart size={size} />);
const shareIcon = (m: ShareMode, size = 13) => (m === "private" ? <Lock size={size} /> : m === "all" ? <Globe size={size} /> : m === "group" ? <Users size={size} /> : <User size={size} />);

export default function Lists({ me }: { me: Me }) {
  const admin = me.role === "admin";
  const [params, setParams] = useSearchParams();
  const selected = params.get("list");
  const select = (id: string | null) => setParams(id ? { list: id } : {}, { replace: false });
  // Opened from the global search.
  useItemIntent("lists", select);
  const [creating, setCreating] = useState<ListSummary["kind"] | null>(null);
  const [settings, setSettings] = useState(false);

  const status = useQuery({ queryKey: ["lists", "settings"], queryFn: () => api.get<{ enabled: boolean }>("/api/lists/settings") });
  const enabled = status.data?.enabled ?? true;
  const lists = useQuery({ queryKey: ["lists", "all"], queryFn: () => api.get<ListSummary[]>("/api/lists"), enabled: enabled, refetchInterval: 60_000 });
  useListsLive(enabled && status.isSuccess);

  const header = (
    <PageHeader
      title={tr("Lists")}
      subtitle={tr("Shopping lists and household tasks, shared with the family.")}
      icon={<ListChecks size={20} />}
      actions={<>
        {admin && <Button icon={<Cog size={15} />} onClick={() => setSettings(true)}>{tr("Settings")}</Button>}
      </>}
    />
  );

  if (status.isLoading) return <Spinner />;
  if (!enabled) {
    return (
      <div>
        {header}
        <Empty icon={<ListChecks size={30} />} title={tr("The Lists app is turned off")} text={admin ? tr("Turn it on to let every account make shopping lists and household tasks.") : tr("An administrator turned it off on this NAS.")}
          action={admin ? <Button variant="primary" onClick={() => setSettings(true)}>{tr("Turn on")}</Button> : undefined} />
        {settings && <SettingsModal enabled={enabled} onClose={() => setSettings(false)} />}
      </div>
    );
  }

  const all = lists.data ?? [];
  const current = selected ? all.find((l) => l.id === selected) : undefined;
  return (
    <div className="lists-page">
      <div className={cx(selected && "hidden lg:block")}>{header}</div>
      <ErrorBox error={lists.error} />
      {lists.isLoading ? <Spinner /> : all.length === 0 ? (
        <FirstLists onCreate={setCreating} />
      ) : (
        <div className="grid gap-5 lg:grid-cols-[300px_minmax(0,1fr)]">
          <div className={cx("space-y-5", selected && "hidden lg:block")}>
            <Today onOpen={select} />
            <nav aria-label={tr("Lists")} className="space-y-2">
              {all.map((l) => <ListButton key={l.id} l={l} active={l.id === selected} onClick={() => select(l.id)} />)}
              <div className="grid grid-cols-2 gap-2 pt-1">
                <Button icon={<ShoppingCart size={15} />} onClick={() => setCreating("shopping")}>{tr("Shopping list")}</Button>
                <Button icon={<ListTodo size={15} />} onClick={() => setCreating("tasks")}>{tr("Task list")}</Button>
              </div>
            </nav>
          </div>
          <div className={cx(!selected && "hidden lg:block")}>
            {selected && current ? <ListView id={selected} me={me} onBack={() => select(null)} />
              : selected && !lists.isFetching ? <Empty icon={<ListChecks size={28} />} title={tr("This list is no longer shared with you")} action={<Button onClick={() => select(null)}>{tr("Back to the lists")}</Button>} />
              : <div className="hidden lg:block"><Empty icon={<ListChecks size={28} />} title={tr("Choose a list")} text={tr("Everyone who has a list sees the changes at once.")} /></div>}
          </div>
        </div>
      )}
      {creating && <NewListModal kind={creating} onClose={() => setCreating(null)} onCreated={(id) => { setCreating(null); select(id); }} />}
      {settings && <SettingsModal enabled={enabled} onClose={() => setSettings(false)} />}
    </div>
  );
}

function FirstLists({ onCreate }: { onCreate: (k: ListSummary["kind"]) => void }) {
  const big = (k: ListSummary["kind"], title: string, text: string) => (
    <button onClick={() => onCreate(k)} className="card flex items-start gap-4 p-5 text-left transition hover:border-accent">
      <span className="flex h-12 w-12 shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent">{kindIcon(k, 24)}</span>
      <span><span className="block text-[15px] font-semibold">{title}</span><span className="mt-1 block text-[13px] text-muted">{text}</span></span>
    </button>
  );
  return (
    <div className="mx-auto max-w-2xl space-y-4">
      <p className="text-[14px] text-muted">{tr("Start with one of these; you can share it with your family right after.")}</p>
      <div className="grid gap-4 sm:grid-cols-2">
        {big("shopping", tr("A shopping list"), tr("What to buy, with quantities. Check items off in the shop: the others see it at once."))}
        {big("tasks", tr("Household tasks"), tr("Who does what and when, like \"take the bins out every Tuesday\", with a reminder."))}
      </div>
    </div>
  );
}

function ListButton({ l, active, onClick }: { l: ListSummary; active: boolean; onClick: () => void }) {
  return (
    <button onClick={onClick} aria-current={active ? "page" : undefined}
      className={cx("card flex w-full items-center gap-3 px-4 py-3 text-left transition hover:border-accent", active && "border-accent ring-1 ring-accent")}>
      <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent">{kindIcon(l.kind)}</span>
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[14.5px] font-medium">{l.name}</span>
        <span className="flex items-center gap-1.5 text-[12px] text-muted">
          {shareIcon(l.share.mode, 12)}
          <span className="truncate">{l.mine ? shareLabel(l.share) : tr("From {0}", l.owner)}</span>
        </span>
      </span>
      <span className="flex flex-col items-end gap-1">
        <Badge tone={l.open ? "accent" : "neutral"}>{l.kind === "tasks" ? trn(l.open, "{0} to do", "{0} to do", l.open) : trn(l.open, "{0} to buy", "{0} to buy", l.open)}</Badge>
        {l.late > 0 && <Badge tone="warn">{trn(l.late, "{0} late", "{0} late", l.late)}</Badge>}
      </span>
    </button>
  );
}

/** My tasks of today and the late ones (assigned to me or to nobody). */
function Today({ onOpen }: { onOpen: (id: string) => void }) {
  const q = useQuery({ queryKey: ["lists", "today"], queryFn: () => api.get<TodayTask[]>("/api/lists/today"), refetchInterval: 60_000 });
  const call = useListCall();
  const tasks = q.data ?? [];
  if (!tasks.length) return null;
  return (
    <section className="card p-4" aria-label={tr("To do today")}>
      <h2 className="mb-2 flex items-center gap-2 text-[14px] font-semibold"><CalendarDays size={16} className="text-accent" />{tr("To do today")}</h2>
      <ul className="space-y-1">
        {tasks.map((t) => (
          <li key={t.list + t.item.id} className="flex items-center gap-3">
            <CheckButton done={false} label={t.item.text} onClick={() => call.mutate({ method: "put", path: `/api/lists/${t.list}/items/${t.item.id}`, body: { done: true } })} />
            <button className="min-w-0 flex-1 py-1.5 text-left" onClick={() => onOpen(t.list)}>
              <span className="block truncate text-[14px]">{t.item.text}</span>
              <span className={cx("block text-[12px]", t.late ? "text-warn" : "text-muted")}>{t.late ? tr("Late: {0}", dueLabel(t.item.due!)) : t.item.time || dueLabel(t.item.due!)} · {t.listName}</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}

function CheckButton({ done, label, onClick }: { done: boolean; label: string; onClick: () => void }) {
  return (
    <button type="button" role="checkbox" aria-checked={done} aria-label={label} onClick={onClick}
      className={cx("flex h-8 w-8 shrink-0 items-center justify-center rounded-full border-2 transition", done ? "border-ok bg-ok text-white" : "border-line hover:border-accent")}>
      {done && <Check size={17} strokeWidth={3} />}
    </button>
  );
}

function ListView({ id, me, onBack }: { id: string; me: Me; onBack: () => void }) {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const q = useQuery({ queryKey: ["lists", "one", id], queryFn: () => api.get<ListDetail>(`/api/lists/${id}`) });
  const call = useListCall();
  const [editing, setEditing] = useState<ListItem | "new" | null>(null);
  const [sharing, setSharing] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [reminders, setReminders] = useState(false);
  if (q.isLoading) return <Spinner />;
  if (!q.data) return <ErrorBox error={q.error} />;
  const { list: l, members } = q.data;
  const { open, done } = sortItems(l.items ?? [], l.kind);

  // Checking off shows at once; the answer (and the others) follow.
  const toggle = (it: ListItem) => {
    if (!(l.kind === "tasks" && it.repeat && !it.done)) {
      qc.setQueryData<ListDetail>(["lists", "one", id], (d) => d && { ...d, list: { ...d.list, items: d.list.items?.map((x) => (x.id === it.id ? { ...x, done: !x.done, doneBy: me.username, doneAt: new Date().toISOString() } : x)) } });
    }
    call.mutate({ method: "put", path: `/api/lists/${id}/items/${it.id}`, body: { done: !it.done } });
  };
  const remove = async () => {
    if (await confirm({ title: tr("Delete the list"), text: tr("The list \"{0}\" and its items are deleted for everyone who has it.", l.name), confirm: tr("Delete"), danger: true })) {
      call.mutate({ method: "del", path: `/api/lists/${id}` }, { onSuccess: onBack });
    }
  };

  return (
    <div className="flex min-h-[60vh] flex-col">
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <IconButton title={tr("Back to the lists")} className="lg:hidden" onClick={onBack}><ChevronLeft size={20} /></IconButton>
        <span className="hidden h-10 w-10 items-center justify-center rounded-xl bg-accent-soft text-accent sm:flex">{kindIcon(l.kind, 20)}</span>
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-[19px] font-semibold tracking-tight">{l.name}</h2>
          <p className="flex items-center gap-1.5 text-[12.5px] text-muted">{shareIcon(l.share.mode)}{l.mine ? shareLabel(l.share) : tr("List of {0}", l.owner)}{l.tv && <span className="flex items-center gap-1">· <Tv size={12} />{tr("On the TV")}</span>}</p>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {l.mine && <Button size="sm" icon={<Share2 size={14} />} onClick={() => setSharing(true)}>{tr("Share")}</Button>}
          {l.kind === "tasks" && <IconButton title={tr("Reminders")} onClick={() => setReminders(true)}><Bell size={16} /></IconButton>}
          {l.mine && <IconButton title={tr("Rename")} onClick={() => setRenaming(true)}><Pencil size={16} /></IconButton>}
          {l.mine && <IconButton title={tr("Delete the list")} onClick={remove}><Trash2 size={16} /></IconButton>}
        </div>
      </div>

      <div className="card flex-1 overflow-hidden">
        {open.length === 0 && done.length === 0 ? (
          <p className="p-6 text-center text-[13.5px] text-muted">{l.kind === "tasks" ? tr("No task yet: add the first one below.") : tr("The list is empty: add what you need below.")}</p>
        ) : (
          <ul>
            {open.map((it) => <ItemRow key={it.id} it={it} kind={l.kind} onToggle={() => toggle(it)} onEdit={() => setEditing(it)} />)}
          </ul>
        )}
        {done.length > 0 && (
          <div className="border-t border-line bg-panel-2/40">
            <div className="flex items-center justify-between px-4 py-2">
              <span className="text-[12.5px] font-medium text-muted">{l.kind === "tasks" ? trn(done.length, "{0} done", "{0} done", done.length) : trn(done.length, "{0} in the basket", "{0} in the basket", done.length)}</span>
              <Button size="sm" variant="ghost" icon={<Eraser size={14} />} onClick={() => call.mutate({ method: "post", path: `/api/lists/${id}/clear` })}>{tr("Remove checked items")}</Button>
            </div>
            <ul>{done.map((it) => <ItemRow key={it.id} it={it} kind={l.kind} onToggle={() => toggle(it)} onEdit={() => setEditing(it)} />)}</ul>
          </div>
        )}
      </div>

      <AddBar list={l} onDetails={() => setEditing("new")} />

      {editing && <ItemModal list={l} members={members} item={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
      {sharing && <ShareModal list={l} onClose={() => setSharing(false)} />}
      {renaming && <RenameModal list={l} onClose={() => setRenaming(false)} />}
      {reminders && (
        <Modal open onClose={() => setReminders(false)} title={tr("Reminders")} footer={<Button onClick={() => setReminders(false)}>{tr("Close")}</Button>}>
          <p className="mb-4 text-[13.5px]">{tr("A task with a reminder sends a notification on its day (at its time, or at 8:00) to the person who does it, or to everyone who has the list. It reaches the browsers and phones where notifications are on.")}</p>
          <BrowserPush />
        </Modal>
      )}
    </div>
  );
}

function ItemRow({ it, kind, onToggle, onEdit }: { it: ListItem; kind: ListSummary["kind"]; onToggle: () => void; onEdit: () => void }) {
  const today = isoDay(new Date());
  const late = !it.done && !!it.due && it.due < today;
  const meta: ReactNode[] = [];
  if (kind === "tasks") {
    if (it.due) meta.push(<span key="d" className={cx(late && "font-medium text-warn")}>{late ? tr("Late: {0}", dueLabel(it.due)) : dueLabel(it.due)}{it.time ? ` · ${it.time}` : ""}</span>);
    if (it.repeat) meta.push(<span key="r" className="inline-flex items-center gap-1"><RepeatIcon size={11} />{repeatLabel(it.repeat)}</span>);
    if (it.assignee) meta.push(<span key="a" className="inline-flex items-center gap-1"><User size={11} />{it.assignee}</span>);
    if (it.remind) meta.push(<Bell key="b" size={11} aria-label={tr("Reminder")} />);
  }
  if (it.done && it.doneBy) meta.push(<span key="by">{tr("Checked by {0}", it.doneBy)}</span>);
  else if (it.lastDoneBy) meta.push(<span key="last">{tr("Last done by {0}", it.lastDoneBy)}</span>);
  if (it.note) meta.push(<span key="n" className="truncate">{it.note}</span>);
  return (
    <li className="flex min-h-[56px] items-center gap-3 border-b border-line px-3 last:border-b-0 sm:px-4">
      <CheckButton done={it.done} label={it.text} onClick={onToggle} />
      <button type="button" onClick={onToggle} className="min-w-0 flex-1 py-2.5 text-left">
        <span className={cx("block text-[15px] leading-snug break-words", it.done && "text-muted line-through")}>{it.text}</span>
        {meta.length > 0 && <span className="mt-0.5 flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[12px] text-muted">{meta}</span>}
      </button>
      {it.qty && <span className="shrink-0 rounded-full bg-panel-2 px-2.5 py-0.5 text-[13px] font-medium">{it.qty}</span>}
      <IconButton title={tr("Change")} onClick={onEdit}><Pencil size={15} /></IconButton>
    </li>
  );
}

/** The add bar, at the bottom (sticky on a phone): the text, a quantity
 * for a product, and the products bought before as one-tap chips. */
function AddBar({ list, onDetails }: { list: ListSummary; onDetails: () => void }) {
  const [text, setText] = useState("");
  const [qty, setQty] = useState("");
  const call = useListCall();
  const input = useRef<HTMLInputElement>(null);
  const shopping = list.kind === "shopping";
  const add = (t = text, q = qty) => {
    if (!t.trim()) return;
    call.mutate({ method: "post", path: `/api/lists/${list.id}/items`, body: shopping ? { text: t, qty: q } : { text: t } });
    setText("");
    setQty("");
    input.current?.focus();
  };
  const typed = text.trim().toLowerCase();
  const chips = shopping ? (list.recent ?? []).filter((r) => !typed || r.toLowerCase().includes(typed)).slice(0, 12) : [];
  return (
    <div className="lists-addbar sticky z-10 -mx-1 mt-3 rounded-t-xl bg-bg/95 px-1 pb-2 pt-2 backdrop-blur">
      {chips.length > 0 && (
        <div className="mb-2 flex gap-1.5 overflow-x-auto pb-1" aria-label={tr("Bought before")}>
          {chips.map((c) => (
            <button key={c} type="button" onClick={() => add(c, "")} className="shrink-0 rounded-full border border-line bg-panel px-3 py-1.5 text-[13px] hover:border-accent">
              <Plus size={12} className="mr-1 inline" />{c}
            </button>
          ))}
        </div>
      )}
      <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); add(); }}>
        <input ref={input} value={text} onChange={(e) => setText(e.target.value)} maxLength={200} enterKeyHint="done"
          placeholder={shopping ? tr("Add a product…") : tr("Add a task…")} aria-label={shopping ? tr("Add a product…") : tr("Add a task…")} className="input h-12 min-w-0 flex-1 text-[15px]" />
        {shopping && <Input value={qty} onChange={(e) => setQty(e.target.value)} maxLength={30} placeholder={tr("Qty")} aria-label={tr("Quantity")} className="h-12 w-20 text-[15px]" />}
        {!shopping && <IconButton title={tr("Add with a day, a repetition…")} className="h-12 w-12" onClick={onDetails}><CalendarDays size={18} /></IconButton>}
        <Button variant="primary" type="submit" className="h-12 px-4" icon={<Plus size={18} />} disabled={!text.trim()} aria-label={tr("Add")}><span className="hidden sm:inline">{tr("Add")}</span></Button>
      </form>
    </div>
  );
}

const DAYS = [1, 2, 3, 4, 5, 6, 0];

function ItemModal({ list, members, item, onClose }: { list: ListSummary; members: string[]; item: ListItem | null; onClose: () => void }) {
  const { confirm } = useUI();
  const tasks = list.kind === "tasks";
  const [text, setText] = useState(item?.text ?? "");
  const [qty, setQty] = useState(item?.qty ?? "");
  const [note, setNote] = useState(item?.note ?? "");
  const [due, setDue] = useState(item?.due ?? (item ? "" : isoDay(new Date())));
  const [time, setTime] = useState(item?.time ?? "");
  const [repeat, setRepeat] = useState<Repeat | null>(item?.repeat ?? null);
  const [assignee, setAssignee] = useState(item?.assignee ?? "");
  const [remind, setRemind] = useState(item?.remind ?? false);
  const call = useListCall();
  const body: Record<string, unknown> = { text, note };
  if (!tasks) body.qty = qty;
  else Object.assign(body, { due, time: due ? time : "", assignee, remind: !!due && remind, ...(due && repeat ? { repeat } : { noRepeat: true }) });
  const save = () => call.mutate(item ? { method: "put", path: `/api/lists/${list.id}/items/${item.id}`, body } : { method: "post", path: `/api/lists/${list.id}/items`, body }, { onSuccess: onClose });
  const remove = async () => {
    if (item && await confirm({ title: tr("Delete"), text: tr("Delete \"{0}\"?", item.text), confirm: tr("Delete"), danger: true })) {
      call.mutate({ method: "del", path: `/api/lists/${list.id}/items/${item.id}` }, { onSuccess: onClose });
    }
  };
  const dueDay = due ? new Date(Number(due.slice(0, 4)), Number(due.slice(5, 7)) - 1, Number(due.slice(8, 10))) : new Date();
  const setUnit = (u: string) => setRepeat(u === "" ? null : { unit: u as Repeat["unit"], every: repeat?.every ?? 1, days: u === "week" ? (repeat?.days?.length ? repeat.days : [dueDay.getDay()]) : undefined, monthDay: u === "month" ? dueDay.getDate() : undefined });
  return (
    <Modal open onClose={onClose} title={item ? tr("Change") : tasks ? tr("New task") : tr("Add a product…")}
      footer={<>
        {item && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} onClick={remove}>{tr("Delete")}</Button>}
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!text.trim()} loading={call.isPending} onClick={save}>{tr("Save")}</Button>
      </>}>
      <div className="space-y-4">
        <div className={cx("grid gap-3", !tasks && "grid-cols-[1fr_110px]")}>
          <Field label={tasks ? tr("Task") : tr("Product")}><Input autoFocus value={text} maxLength={200} onChange={(e) => setText(e.target.value)} /></Field>
          {!tasks && <Field label={tr("Quantity")}><Input value={qty} maxLength={30} placeholder="2, 500 g…" onChange={(e) => setQty(e.target.value)} /></Field>}
        </div>
        {tasks && (
          <>
            <div className="grid grid-cols-2 gap-3">
              <Field label={tr("Day")} hint={tr("Empty: no particular day")}><Input type="date" value={due} onChange={(e) => setDue(e.target.value)} /></Field>
              <Field label={tr("Time (optional)")}><Input type="time" value={time} disabled={!due} onChange={(e) => setTime(e.target.value)} /></Field>
            </div>
            <Field label={tr("Repeat")}>
              <Select value={repeat?.unit ?? ""} disabled={!due} onChange={(e) => setUnit(e.target.value)}>
                <option value="">{tr("Only once")}</option>
                <option value="day">{tr("Every day")}</option>
                <option value="week">{tr("Every week")}</option>
                <option value="month">{tr("Every month")}</option>
              </Select>
            </Field>
            {repeat && due && (
              <div className="space-y-3 rounded-xl border border-line p-3">
                {repeat.unit === "week" && (
                  <div className="flex flex-wrap gap-1.5" role="group" aria-label={tr("Days of the week")}>
                    {DAYS.map((d) => {
                      const on = repeat.days?.includes(d);
                      return <button key={d} type="button" aria-pressed={!!on} onClick={() => setRepeat({ ...repeat, days: on ? repeat.days!.filter((x) => x !== d) : [...(repeat.days ?? []), d] })}
                        className={cx("h-9 min-w-11 rounded-lg border px-2 text-[13px]", on ? "border-accent bg-accent text-white" : "border-line hover:border-accent")}>{weekdayName(d, "short")}</button>;
                    })}
                  </div>
                )}
                <Field label={repeat.unit === "day" ? tr("Every how many days") : repeat.unit === "week" ? tr("Every how many weeks") : tr("Every how many months")}>
                  <Input type="number" min={1} max={365} value={repeat.every} onChange={(e) => setRepeat({ ...repeat, every: Math.max(1, Number(e.target.value) || 1) })} className="w-24" />
                </Field>
                <p className="text-[12.5px] text-muted">{repeatLabel(repeat)}. {tr("When it is done, it moves to its next day by itself.")}</p>
              </div>
            )}
            <Field label={tr("Who does it")}>
              <Select value={assignee} onChange={(e) => setAssignee(e.target.value)}>
                <option value="">{tr("Anyone")}</option>
                {members.map((m) => <option key={m} value={m}>{m}</option>)}
              </Select>
            </Field>
            <Switch checked={remind && !!due} disabled={!due} onChange={setRemind} label={tr("Send a reminder")} hint={tr("On its day, at its time (or at 8:00), to the person who does it, or to everyone who has the list.")} />
          </>
        )}
        <Field label={tr("Note (optional)")}><textarea className="input h-20 w-full" maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} /></Field>
      </div>
    </Modal>
  );
}

function NewListModal({ kind, onClose, onCreated }: { kind: ListSummary["kind"]; onClose: () => void; onCreated: (id: string) => void }) {
  const [name, setName] = useState(kind === "tasks" ? tr("Home tasks") : tr("Shopping"));
  const [share, setShare] = useState<ListShare>({ mode: "private" });
  const qc = useQueryClient();
  const create = useMutation({
    mutationFn: () => api.post<{ id: string }>("/api/lists", { name, kind, share }),
    onSuccess: (r) => { qc.invalidateQueries({ queryKey: ["lists"] }); onCreated(r.id); },
  });
  return (
    <Modal open onClose={onClose} title={kind === "tasks" ? tr("New task list") : tr("New shopping list")}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" disabled={!name.trim()} loading={create.isPending} onClick={() => create.mutate()}>{tr("Create")}</Button></>}>
      <div className="space-y-4">
        <Field label={tr("Name")}><Input autoFocus value={name} maxLength={80} onChange={(e) => setName(e.target.value)} /></Field>
        <ShareChoice value={share} onChange={setShare} />
        <ErrorBox error={create.error} />
      </div>
    </Modal>
  );
}

function RenameModal({ list, onClose }: { list: ListSummary; onClose: () => void }) {
  const [name, setName] = useState(list.name);
  const [tv, setTv] = useState(list.tv);
  const call = useListCall();
  return (
    <Modal open onClose={onClose} title={tr("Rename")}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" disabled={!name.trim()} loading={call.isPending} onClick={() => call.mutate({ method: "put", path: `/api/lists/${list.id}`, body: { name, tv } }, { onSuccess: onClose })}>{tr("Save")}</Button></>}>
      <div className="space-y-4">
        <Field label={tr("Name")}><Input autoFocus value={name} maxLength={80} onChange={(e) => setName(e.target.value)} /></Field>
        <Switch checked={tv} onChange={setTv} label={tr("Show on the TV")} hint={tr("The list appears, read-only, on the TV plugged into the NAS: anyone in front of the TV sees it.")} />
      </div>
    </Modal>
  );
}

function ShareModal({ list, onClose }: { list: ListSummary; onClose: () => void }) {
  const [share, setShare] = useState<ListShare>(list.share);
  const call = useListCall();
  return (
    <Modal open onClose={onClose} title={tr("Share \"{0}\"", list.name)}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={call.isPending} onClick={() => call.mutate({ method: "put", path: `/api/lists/${list.id}`, body: { share } }, { onSuccess: onClose })}>{tr("Save")}</Button></>}>
      <ShareChoice value={share} onChange={setShare} />
    </Modal>
  );
}

/** Who has the list: only me, some people, a group of mine, or every account. */
function ShareChoice({ value, onChange }: { value: ListShare; onChange: (s: ListShare) => void }) {
  const people = useQuery({ queryKey: ["lists", "people"], queryFn: () => api.get<{ people: { name: string; fullName?: string }[]; groups: string[] }>("/api/lists/people") });
  const [typed, setTyped] = useState("");
  const users = value.users ?? [];
  const known = people.data?.people ?? [];
  const extra = users.filter((u) => !known.some((p) => p.name === u));
  const toggle = (n: string) => onChange({ mode: "people", users: users.includes(n) ? users.filter((u) => u !== n) : [...users, n] });
  const opt = (mode: ShareMode, label: string, hint: string, disabled = false) => (
    <label className={cx("flex cursor-pointer items-start gap-3 rounded-xl border p-3", value.mode === mode ? "border-accent bg-accent-soft/40" : "border-line", disabled && "cursor-not-allowed opacity-50")}>
      <input type="radio" name="share" className="mt-1 accent-[var(--accent)]" disabled={disabled} checked={value.mode === mode}
        onChange={() => onChange(mode === "group" ? { mode, group: value.group || people.data?.groups[0] } : mode === "people" ? { mode, users } : { mode })} />
      <span><span className="flex items-center gap-1.5 text-[13.5px] font-medium">{shareIcon(mode)}{label}</span><span className="block text-[12px] text-muted">{hint}</span></span>
    </label>
  );
  return (
    <div className="space-y-2" role="radiogroup" aria-label={tr("Who has the list")}>
      <p className="text-[12.5px] font-medium text-muted">{tr("Who has the list")}</p>
      {opt("private", tr("Only me"), tr("Nobody else sees it, not even an administrator."))}
      {opt("people", tr("Some people"), tr("They see the list, add items and check them off."))}
      {value.mode === "people" && (
        <div className="ml-7 space-y-2">
          {[...known.map((p) => p.name), ...extra].map((n) => (
            <label key={n} className="flex items-center gap-2 text-[13.5px]"><input type="checkbox" className="h-4 w-4 accent-[var(--accent)]" checked={users.includes(n)} onChange={() => toggle(n)} />{n}{known.find((p) => p.name === n)?.fullName && <span className="text-muted">({known.find((p) => p.name === n)?.fullName})</span>}</label>
          ))}
          <div className="flex gap-2">
            <Input value={typed} onChange={(e) => setTyped(e.target.value)} placeholder={tr("Another account name")} aria-label={tr("Another account name")}
              onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); if (typed.trim() && !users.includes(typed.trim())) toggle(typed.trim()); setTyped(""); } }} />
            <Button onClick={() => { if (typed.trim() && !users.includes(typed.trim())) toggle(typed.trim()); setTyped(""); }}>{tr("Add")}</Button>
          </div>
        </div>
      )}
      {opt("group", tr("A group"), (people.data?.groups.length ?? 0) > 0 ? tr("Every member of the group, now and later.") : tr("You are not a member of any group."), (people.data?.groups.length ?? 0) === 0)}
      {value.mode === "group" && (people.data?.groups.length ?? 0) > 0 && (
        <div className="ml-7"><Select value={value.group ?? ""} aria-label={tr("Group")} onChange={(e) => onChange({ mode: "group", group: e.target.value })}>{people.data!.groups.map((g) => <option key={g} value={g}>{g}</option>)}</Select></div>
      )}
      {opt("all", tr("Everyone on this NAS"), tr("Every account of the NAS, now and later."))}
    </div>
  );
}

function SettingsModal({ enabled, onClose }: { enabled: boolean; onClose: () => void }) {
  const [on, setOn] = useState(enabled);
  const qc = useQueryClient();
  const save = useMutation({
    mutationFn: () => api.put("/api/lists/settings", { enabled: on }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["lists"] }); qc.invalidateQueries({ queryKey: ["ui"] }); onClose(); },
  });
  return (
    <Modal open onClose={onClose} title={tr("Lists settings")}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button></>}>
      <div className="space-y-3">
        <Switch checked={on} onChange={setOn} label={tr("Lists app turned on")} hint={tr("Off: the app disappears from the menus of the users and nobody can open their lists (nothing is deleted).")} />
        <p className="text-[12.5px] text-muted">{tr("The lists are kept on the NAS system disk and are part of its system backup. Private lists stay private, administrators included.")}</p>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}
