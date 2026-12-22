import { useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Cake, Download, Mail, Phone, Plus, Search, Trash2, Upload, UserRound, X } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { locale, tr, trn } from "../../lib/i18n";
import { daysToBirthday, initials, parseBirthday, type Contact, type ContactItem, type ContactValue } from "../../lib/agenda";
import { Button, Card, Checkbox, Empty, ErrorBox, Field, Input, Modal, Select, Spinner, useUI } from "../../components/ui";
import { readFileText } from "./files";

const hue = (s: string) => [...s].reduce((h, c) => (h * 31 + c.charCodeAt(0)) % 360, 7);

function Avatar({ name }: { name: string }) {
  return <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full text-[12.5px] font-semibold text-white" style={{ background: `hsl(${hue(name)} 55% 48%)` }}>{initials(name)}</span>;
}

function birthdayText(b?: string): string {
  const p = parseBirthday(b);
  if (!p) return "";
  const d = new Date(p.year ?? 2000, p.month - 1, p.day);
  return new Intl.DateTimeFormat(locale, p.year ? { day: "numeric", month: "long", year: "numeric" } : { day: "numeric", month: "long" }).format(d);
}

/** The account's address book (the same one as on its phones). */
export function ContactsPane() {
  const [search, setSearch] = useState("");
  const [edit, setEdit] = useState<ContactItem | "new" | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const list = useQuery({ queryKey: ["agenda-contacts"], queryFn: () => api.get<ContactItem[]>("/api/agenda/contacts") });
  const imp = useAction(async (f: File) => api.post<{ imported: number }>("/api/agenda/contacts/import", { data: await readFileText(f) }), {
    success: (r) => trn(r.imported, "{0} contact imported", "{0} contacts imported"),
  });
  const items = useMemo(() => {
    const s = search.trim().toLowerCase();
    return (list.data ?? []).filter((c) => !s || [c.contact.name, c.contact.org, ...(c.contact.phones ?? []).map((p) => p.value), ...(c.contact.emails ?? []).map((e) => e.value)].some((v) => v?.toLowerCase().includes(s)));
  }, [list.data, search]);
  const soon = useMemo(() => {
    const today = new Date();
    return (list.data ?? [])
      .map((c) => ({ c, d: daysToBirthday(c.contact.birthday, today) }))
      .filter((x): x is { c: ContactItem; d: number } => x.d !== null && x.d <= 30)
      .sort((a, b) => a.d - b.d)
      .slice(0, 5);
  }, [list.data]);

  return (
    <div className="grid gap-5 lg:grid-cols-[1fr_280px]">
      <div className="min-w-0 space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-[200px] flex-1">
            <Search size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
            <Input className="w-full pl-9" value={search} onChange={(e) => setSearch(e.target.value)} placeholder={tr("Search a name, a number…")} aria-label={tr("Search")} />
          </div>
          <Button variant="primary" icon={<Plus size={15} />} onClick={() => setEdit("new")}>{tr("New contact")}</Button>
          <Button icon={<Upload size={15} />} loading={imp.isPending} onClick={() => fileRef.current?.click()}>{tr("Import")}</Button>
          <a className="btn inline-flex items-center gap-1.5 rounded-lg border border-line px-3 py-1.5 text-[13px] hover:bg-panel-2" href="/api/agenda/contacts/export"><Download size={15} />{tr("Export")}</a>
          <input ref={fileRef} type="file" accept=".vcf,text/vcard" className="hidden" onChange={(e) => { const f = e.target.files?.[0]; if (f) imp.mutate(f); e.target.value = ""; }} />
        </div>
        <ErrorBox error={list.error ?? imp.error} />
        {list.isLoading ? <Spinner /> : !items.length ? (
          <Empty icon={<UserRound size={22} />} title={search ? tr("No contact found") : tr("No contact yet")} text={search ? undefined : tr("Add your contacts here, import a .vcf file, or sync the contacts of your phone.")} />
        ) : (
          <div className="card divide-y divide-line">
            {items.map((c) => (
              <button key={c.id} type="button" onClick={() => setEdit(c)} className="flex w-full items-center gap-3 px-4 py-2.5 text-left hover:bg-panel-2/50">
                <Avatar name={c.contact.name} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-[13.5px] font-medium">{c.contact.name}</span>
                  <span className="block truncate text-[12px] text-muted">{[c.contact.phones?.[0]?.value, c.contact.emails?.[0]?.value, c.contact.org].filter(Boolean).join(" · ")}</span>
                </span>
                {c.contact.birthday && <Cake size={14} className="shrink-0 text-muted" aria-label={tr("Birthday")} />}
              </button>
            ))}
          </div>
        )}
      </div>
      <aside>
        <Card title={<span className="flex items-center gap-2"><Cake size={15} className="text-accent" />{tr("Upcoming birthdays")}</span>}>
          {!soon.length ? <p className="text-[12.5px] text-muted">{tr("No birthday in the next 30 days. Birthdays of your contacts also show in the agenda.")}</p> : (
            <ul className="space-y-2 text-[13px]">
              {soon.map(({ c, d }) => (
                <li key={c.id} className="flex items-center gap-2">
                  <Avatar name={c.contact.name} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-medium">{c.contact.name}</span>
                    <span className="block text-[11.5px] text-muted">{d === 0 ? tr("Today") : d === 1 ? tr("Tomorrow") : tr("In {0} days", d)}</span>
                  </span>
                </li>
              ))}
            </ul>
          )}
        </Card>
      </aside>
      {edit && <ContactModal item={edit === "new" ? null : edit} onClose={() => setEdit(null)} />}
    </div>
  );
}

function ValueList({ label, icon, values, onChange, type }: { label: string; icon: React.ReactNode; values: ContactValue[]; onChange: (v: ContactValue[]) => void; type: "tel" | "email" }) {
  const kinds: [string, string][] = type === "tel" ? [["cell", tr("Mobile")], ["home", tr("Home")], ["work", tr("Work")], ["", tr("Other")]] : [["home", tr("Personal")], ["work", tr("Work")], ["", tr("Other")]];
  return (
    <Field label={label}>
      <div className="space-y-2">
        {values.map((v, i) => (
          <div key={i} className="flex items-center gap-2">
            <span className="text-muted">{icon}</span>
            <Select className="w-32 shrink-0" value={v.type ?? ""} onChange={(e) => onChange(values.map((x, j) => (j === i ? { ...x, type: e.target.value } : x)))} aria-label={tr("Kind")}>
              {kinds.map(([k, l]) => <option key={k} value={k}>{l}</option>)}
            </Select>
            <Input className="min-w-0 flex-1" type={type} value={v.value} onChange={(e) => onChange(values.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)))} aria-label={label} />
            <Button size="sm" variant="ghost" icon={<X size={14} />} aria-label={tr("Remove")} onClick={() => onChange(values.filter((_, j) => j !== i))} />
          </div>
        ))}
        <Button size="sm" variant="ghost" icon={<Plus size={14} />} onClick={() => onChange([...values, { type: type === "tel" ? "cell" : "home", value: "" }])}>{type === "tel" ? tr("Add a number") : tr("Add an address")}</Button>
      </div>
    </Field>
  );
}

function ContactModal({ item, onClose }: { item: ContactItem | null; onClose: () => void }) {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const c0 = item?.contact;
  const b0 = parseBirthday(c0?.birthday);
  const [f, setF] = useState<Contact>(() => ({ name: c0?.name ?? "", first: c0?.first ?? "", last: c0?.last ?? "", phones: c0?.phones ?? [], emails: c0?.emails ?? [], address: c0?.address ?? "", org: c0?.org ?? "", notes: c0?.notes ?? "" }));
  const [bday, setBday] = useState(b0 ? `${b0.year ?? 2000}-${String(b0.month).padStart(2, "0")}-${String(b0.day).padStart(2, "0")}` : "");
  const [noYear, setNoYear] = useState(!!b0 && !b0.year);
  const set = (p: Partial<Contact>) => setF((x) => ({ ...x, ...p }));
  const done = () => {
    qc.invalidateQueries({ queryKey: ["agenda-contacts"] });
    qc.invalidateQueries({ queryKey: ["agenda-events"] });
    onClose();
  };
  const contact = (): Contact => {
    const name = [f.first, f.last].filter((x) => x?.trim()).join(" ") || f.name;
    return {
      ...f, name,
      phones: f.phones?.filter((p) => p.value.trim()), emails: f.emails?.filter((e) => e.value.trim()),
      birthday: bday ? (noYear ? `--${bday.slice(5)}` : bday) : "",
    };
  };
  const save = useAction(() => (item ? api.put(`/api/agenda/contacts/${encodeURIComponent(item.id)}`, { contact: contact(), etag: item.etag }) : api.post("/api/agenda/contacts", { contact: contact() })), { success: tr("Saved"), onDone: done });
  const del = useAction(() => api.del(`/api/agenda/contacts/${encodeURIComponent(item!.id)}${q({ etag: item!.etag })}`), { success: tr("Deleted"), onDone: done });
  const remove = async () => {
    if (await confirm({ title: tr("Delete {0}?", item!.contact.name), text: tr("The contact is also removed from the phones that sync this address book."), confirm: tr("Delete"), danger: true })) del.mutate();
  };
  const canSave = !!(f.first?.trim() || f.last?.trim() || f.name.trim());
  return (
    <Modal open wide onClose={onClose} title={item ? item.contact.name : tr("New contact")} footer={<>
      {item && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={remove}>{tr("Delete")}</Button>}
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!canSave} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("First name")}><Input autoFocus value={f.first} maxLength={100} onChange={(e) => set({ first: e.target.value })} /></Field>
          <Field label={tr("Last name")}><Input value={f.last} maxLength={100} onChange={(e) => set({ last: e.target.value })} /></Field>
        </div>
        <ValueList label={tr("Phone")} icon={<Phone size={14} />} type="tel" values={f.phones ?? []} onChange={(phones) => set({ phones })} />
        <ValueList label={tr("E-mail")} icon={<Mail size={14} />} type="email" values={f.emails ?? []} onChange={(emails) => set({ emails })} />
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("Birthday")} hint={bday ? birthdayText(noYear ? `--${bday.slice(5)}` : bday) : tr("Shown in the agenda every year.")}>
            <div className="flex items-center gap-3">
              <Input type="date" value={bday} onChange={(e) => setBday(e.target.value)} />
              {bday && <Checkbox checked={noYear} onChange={setNoYear} label={tr("Year unknown")} />}
            </div>
          </Field>
          <Field label={tr("Company (optional)")}><Input value={f.org} maxLength={200} onChange={(e) => set({ org: e.target.value })} /></Field>
        </div>
        <Field label={tr("Address (optional)")}><Input value={f.address} maxLength={400} onChange={(e) => set({ address: e.target.value })} /></Field>
        <Field label={tr("Notes (optional)")}><textarea className="input h-20 w-full" maxLength={8000} value={f.notes} onChange={(e) => set({ notes: e.target.value })} /></Field>
        <ErrorBox error={save.error ?? del.error} />
      </div>
    </Modal>
  );
}
