// "My papers" (api/h_papers.go): the family's papers scanned on a phone or
// added as files, read on the NAS (OCR), filed by category, with the dates
// that matter (end of validity, payment) and reminders. Private by
// default; a paper or a whole category can be shared, read only.
import { useEffect, useRef, useState, type DragEvent, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Bell, CalendarClock, Download, FileStack, FileText, FolderPlus, Loader2, Lock, RefreshCcw, ScanLine, Search, Settings, Share2, Tags, Trash2, Upload, Users,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { bytes, cx, dateTime } from "../lib/format";
import { lang, locale, srv, tr, trn } from "../lib/i18n";
import { CATEGORIES, categoryName, dateText, dateTone, daysUntil } from "../lib/papers";
import { Badge, Button, Checkbox, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, useUI } from "../components/ui";
import { Scanner, thumbOf } from "./papers/Scanner";
import { drawPdf, pdfThumb } from "./papers/pdf";
import { useItemIntent } from "../lib/intent";

interface Share { users: string[]; groups: string[] }

interface Paper {
  id: string;
  title: string;
  category: string;
  categorySet: boolean;
  note: string;
  fileName: string;
  type: string;
  size: number;
  pages: number;
  thumb: boolean;
  scan: boolean;
  added: string;
  updated: string;
  expiry: string;
  due: string;
  issued: string;
  remindDays: number;
  ocr: "pending" | "done" | "none" | "failed";
  words: number;
  owner: string;
  mine: boolean;
  sharedVia: "" | "paper" | "category";
  shared: boolean;
  share: Share;
  snippet: string;
}

interface Reminder { id: string; title: string; kind: "expiry" | "due"; date: string; daysLeft: number; category: string }

interface PaperList {
  papers: Paper[];
  categories: { id: string; count: number; shared: boolean }[];
  reminders: Reminder[];
  pending: number;
  ocr: boolean;
  space: { used: number; limit: number };
}

interface CategorySettings { id: string; share: Share; keywords: string[] }

interface PapersSettings {
  off: boolean;
  quotaMb: number;
  fileMb: number;
  count: number;
  dir: string;
  onSystemDisk: boolean;
  ocr: boolean;
  backups: { id: string; name: string; covers: boolean; addable: boolean }[];
}

const fileURL = (id: string, download = false) => `/api/papers/${id}/file${download ? "?download=1" : ""}`;

/** The name shown for a paper (a scan left unnamed shows its kind and day). */
export function paperTitle(p: Pick<Paper, "title" | "category" | "added">): string {
  return p.title || `${categoryName(p.category)} · ${new Date(p.added).toLocaleDateString(locale)}`;
}

const day = (d: string) => (d ? new Date(d + "T12:00:00").toLocaleDateString(locale, { dateStyle: "medium" }) : "");

/** Sends a new paper (multipart: a file, or the pages of a scan). */
async function upload(form: FormData): Promise<Paper> {
  const res = await fetch("/api/papers", { method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang }, body: form });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as Paper;
}

const ACCEPT = "application/pdf,image/jpeg,image/png,.pdf,.jpg,.jpeg,.png";

/** The badge of the date that matters most for a paper. */
function DateBadge({ p }: { p: Pick<Paper, "expiry" | "due"> }) {
  const kind = p.due && (!p.expiry || daysUntil(p.due) >= 0) ? "due" : p.expiry ? "expiry" : null;
  if (!kind) return null;
  const left = daysUntil(kind === "due" ? p.due : p.expiry);
  if (kind === "due" && left < 0) return null;
  return <Badge tone={dateTone(left) === "neutral" ? "neutral" : dateTone(left)}><CalendarClock size={11} className="mr-1 inline" />{dateText(kind, left)}</Badge>;
}

function Thumb({ p, className }: { p: Paper; className?: string }) {
  const [broken, setBroken] = useState(false);
  if (p.thumb && !broken) return <img src={`/api/papers/${p.id}/thumb`} alt="" loading="lazy" onError={() => setBroken(true)} className={cx("bg-white object-cover object-top", className)} />;
  return <div className={cx("flex items-center justify-center bg-panel-2 text-muted", className)}><FileText size={28} /></div>;
}

export default function PapersPage({ me }: { me: Me }) {
  const qc = useQueryClient();
  const { toast } = useUI();
  const [q, setQ] = useState("");
  const [query, setQuery] = useState("");
  const [cat, setCat] = useState("");
  const [open, setOpen] = useState<string | null>(null);
  // Opened from the global search.
  useItemIntent("papers", setOpen);
  const [modal, setModal] = useState<null | "scan" | "categories" | "settings">(null);
  const [drag, setDrag] = useState(false);
  const [sending, setSending] = useState(0);
  const fileInput = useRef<HTMLInputElement>(null);
  const admin = me.role === "admin";

  // Search as one types, a moment after the last key.
  useEffect(() => {
    const t = setTimeout(() => setQuery(q.trim()), 300);
    return () => clearTimeout(t);
  }, [q]);

  const list = useQuery({
    queryKey: ["papers", query, cat],
    queryFn: () => api.get<PaperList>(`/api/papers?q=${encodeURIComponent(query)}&category=${encodeURIComponent(cat)}`),
    // While papers are being read, look again now and then.
    refetchInterval: (x) => ((x.state.data?.pending ?? 0) > 0 ? 5000 : false),
  });

  // An opened link (/papers#<id> from a reminder, /papers?doc=<id> from
  // another app such as the health record) opens the paper.
  useEffect(() => {
    const id = new URLSearchParams(location.search).get("doc") || location.hash.slice(1);
    if (/^[a-z0-9]{16}$/.test(id)) setOpen(id);
  }, []);

  const send = async (files: File[]) => {
    setSending((n) => n + files.length);
    for (const f of files) {
      try {
        const form = new FormData();
        form.append("file", f, f.name);
        const thumb = f.type === "application/pdf" || /\.pdf$/i.test(f.name) ? await pdfThumb(f) : await thumbOf(f);
        if (thumb) form.append("thumb", thumb, "thumb.jpg");
        await upload(form);
      } catch (e) {
        toast(tr("{0} was not added: {1}", f.name, srv((e as Error).message)), "error");
      } finally {
        setSending((n) => n - 1);
      }
    }
    void qc.invalidateQueries({ queryKey: ["papers"] });
  };

  const scan = useAction(async ({ title, pages, thumb }: { title: string; pages: Blob[]; thumb: Blob | null }) => {
    const form = new FormData();
    form.append("title", title);
    pages.forEach((b, i) => form.append("page", b, `page-${i + 1}.jpg`));
    if (thumb) form.append("thumb", thumb, "thumb.jpg");
    return upload(form);
  }, { success: tr("Paper saved. Its text is being read."), onDone: () => setModal(null) });

  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    setDrag(false);
    const files = Array.from(e.dataTransfer.files);
    if (files.length) void send(files);
  };

  const data = list.data;
  const counts = Object.fromEntries((data?.categories ?? []).map((c) => [c.id, c]));
  const total = (data?.categories ?? []).reduce((n, c) => n + c.count, 0);

  return (
    <div onDragOver={(e) => { if (e.dataTransfer.types.includes("Files")) { e.preventDefault(); setDrag(true); } }} onDragLeave={(e) => { if (e.currentTarget === e.target) setDrag(false); }} onDrop={onDrop}
      className={cx("min-h-full rounded-xl", drag && "outline-dashed outline-2 outline-accent")}>
      <PageHeader title={tr("My papers")} subtitle={tr("Bills, taxes, identity papers and more: scanned, filed and found again in a second.")} icon={<FileStack size={20} />} actions={<>
        <Button variant="primary" icon={<ScanLine size={15} />} onClick={() => setModal("scan")}>{tr("Scan")}</Button>
        <Button icon={<Upload size={15} />} loading={sending > 0} onClick={() => fileInput.current?.click()}>{tr("Add files")}</Button>
        <IconButton title={tr("Categories and sharing")} onClick={() => setModal("categories")}><Tags size={17} /></IconButton>
        {admin && <IconButton title={tr("My papers settings")} onClick={() => setModal("settings")}><Settings size={17} /></IconButton>}
      </>} />
      <input ref={fileInput} type="file" multiple accept={ACCEPT} className="hidden" onChange={(e) => { if (e.target.files?.length) void send(Array.from(e.target.files)); e.target.value = ""; }} />

      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : data && (
        <div className="space-y-4">
          {data.reminders.length > 0 && (
            <div className="card p-4">
              <div className="mb-2 flex items-center gap-2 font-semibold"><Bell size={16} className="text-warn" />{tr("Coming up")}</div>
              <ul className="divide-y divide-line">
                {data.reminders.slice(0, 6).map((r) => (
                  <li key={r.id + r.kind}>
                    <button type="button" onClick={() => setOpen(r.id)} className="flex w-full flex-wrap items-center justify-between gap-2 py-2 text-left text-[13.5px] hover:text-accent">
                      <span className="font-medium">{r.title || categoryName(r.category)}</span>
                      <span className="flex items-center gap-2">
                        <span className="text-muted text-[12.5px]">{day(r.date)}</span>
                        <Badge tone={dateTone(r.daysLeft) === "neutral" ? "neutral" : dateTone(r.daysLeft)}>{dateText(r.kind, r.daysLeft)}</Badge>
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {!data.ocr && total > 0 && (
            <Notice tone="info">{admin
              ? tr("Text recognition is not installed: scans cannot be searched or filed by their text yet. Install \"Text recognition (OCR)\" in the App Center, under StrataOS apps.")
              : tr("Text recognition is not installed on this NAS: scans cannot be searched by their text yet. An administrator can install it.")}</Notice>
          )}

          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-[200px] flex-1">
              <Search size={15} className="text-muted pointer-events-none absolute top-1/2 left-3 -translate-y-1/2" />
              <Input className="pl-9" type="search" value={q} placeholder={tr("Search in the text of your papers…")} aria-label={tr("Search")} onChange={(e) => setQ(e.target.value)} />
            </div>
            {data.pending > 0 && <span className="text-muted flex items-center gap-1 text-[12.5px]"><Loader2 size={13} className="animate-spin" />{trn(data.pending, "{0} paper being read", "{0} papers being read")}</span>}
          </div>

          <div className="flex flex-wrap gap-1.5" role="tablist" aria-label={tr("Categories")}>
            <Chip active={cat === ""} onClick={() => setCat("")}>{tr("All")} <span className="text-muted">{total}</span></Chip>
            {CATEGORIES.filter((c) => counts[c]?.count || cat === c).map((c) => (
              <Chip key={c} active={cat === c} onClick={() => setCat(cat === c ? "" : c)}>
                {categoryName(c)} <span className="text-muted">{counts[c]?.count ?? 0}</span>
                {counts[c]?.shared && <Users size={11} className="text-muted" aria-label={tr("Shared")} />}
              </Chip>
            ))}
          </div>

          {data.papers.length === 0 ? (
            total === 0 ? (
              <Empty icon={<FileStack />} title={tr("No paper yet")} text={tr("Scan a paper with your phone's camera, or drop PDF files and pictures here. Each paper stays private until you share it.")}
                action={<Button variant="primary" icon={<ScanLine size={15} />} onClick={() => setModal("scan")}>{tr("Scan a paper")}</Button>} />
            ) : <Empty icon={<Search />} title={tr("Nothing found")} text={tr("No paper holds these words. Try another word, or another category.")} />
          ) : (
            <ul className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
              {data.papers.map((p) => (
                <li key={p.id}>
                  <button type="button" onClick={() => setOpen(p.id)} className="card group flex h-full w-full flex-col overflow-hidden text-left transition hover:border-accent/50">
                    <Thumb p={p} className="h-32 w-full border-b border-line" />
                    <div className="flex flex-1 flex-col gap-1 p-2.5">
                      <div className="line-clamp-2 text-[13.5px] font-medium">{paperTitle(p)}</div>
                      <div className="text-muted flex flex-wrap items-center gap-1 text-[11.5px]">
                        <span>{categoryName(p.category)}</span>
                        {!p.mine && <span className="flex items-center gap-0.5"><Users size={11} />{p.owner}</span>}
                        {p.mine && p.shared && <Share2 size={11} aria-label={tr("Shared")} />}
                        {p.ocr === "pending" && <Loader2 size={11} className="animate-spin" aria-label={tr("Being read")} />}
                      </div>
                      {p.snippet && <div className="text-muted line-clamp-3 text-[11.5px] italic">{p.snippet}</div>}
                      <div className="mt-auto pt-1"><DateBadge p={p} /></div>
                    </div>
                  </button>
                </li>
              ))}
            </ul>
          )}

          <div className="text-muted flex flex-wrap items-center justify-between gap-2 text-[12px]">
            <span className="flex items-center gap-1"><Lock size={12} />{tr("Your papers are private: only you see them, unless you share them.")}</span>
            <span>{tr("{0} used of {1}", bytes(data.space.used), bytes(data.space.limit))}</span>
          </div>
        </div>
      )}

      {modal === "scan" && <Scanner onClose={() => setModal(null)} saving={scan.isPending} onSave={(title, pages, thumb) => scan.mutate({ title, pages, thumb })} />}
      {modal === "categories" && <CategoriesModal onClose={() => setModal(null)} />}
      {modal === "settings" && <SettingsModal onClose={() => setModal(null)} />}
      {open && <PaperModal id={open} onClose={() => { setOpen(null); if (location.hash || location.search.includes("doc=")) history.replaceState(null, "", location.pathname); }} />}
    </div>
  );
}

function Chip({ active, onClick, children }: { active: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" role="tab" aria-selected={active} onClick={onClick}
      className={cx("flex items-center gap-1.5 rounded-full border px-3 py-1 text-[12.5px]", active ? "border-accent bg-accent-soft text-accent" : "border-line hover:border-accent/50")}>
      {children}
    </button>
  );
}

const REMIND = [0, 7, 30, 90, 180, -1];
const remindName = (d: number) => (d === 0 ? tr("Default") : d === -1 ? tr("Never") : d === 7 ? tr("1 week before") : d === 30 ? tr("1 month before") : d === 90 ? tr("3 months before") : d === 180 ? tr("6 months before") : trn(d, "{0} day before", "{0} days before"));

function Preview({ p }: { p: Paper }) {
  const box = useRef<HTMLDivElement>(null);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    if (p.type !== "application/pdf" || !box.current) return;
    setError(null);
    return drawPdf(fileURL(p.id), box.current, setError);
  }, [p.id, p.type, p.updated]);
  if (p.type !== "application/pdf") return <img src={fileURL(p.id)} alt={paperTitle(p)} className="w-full rounded bg-white" />;
  return (
    <div>
      {error ? <p className="text-muted text-[13px]">{tr("The preview could not be shown: download the paper to see it.")}</p> : null}
      <div ref={box} className="min-h-[200px]" />
    </div>
  );
}

function PaperModal({ id, onClose }: { id: string; onClose: () => void }) {
  const { confirm } = useUI();
  const qc = useQueryClient();
  const paper = useQuery({ queryKey: ["paper", id], queryFn: () => api.get<Paper>(`/api/papers/${id}`), refetchInterval: (x) => (x.state.data?.ocr === "pending" ? 4000 : false) });
  const text = useQuery({ queryKey: ["paper-text", id, paper.data?.ocr], queryFn: () => api.get<{ text: string }>(`/api/papers/${id}/text`), enabled: !!paper.data && paper.data.ocr !== "pending" });
  const [f, setF] = useState<Paper | null>(null);
  const [sharing, setSharing] = useState(false);
  useEffect(() => { if (paper.data && (!f || f.id !== paper.data.id || f.ocr !== paper.data.ocr)) setF(paper.data); }, [paper.data, f]);
  const done = () => { void qc.invalidateQueries({ queryKey: ["papers"] }); void qc.invalidateQueries({ queryKey: ["paper", id] }); };
  const save = useAction(() => api.put<Paper>(`/api/papers/${id}`, { title: f!.title, category: f!.category, note: f!.note, expiry: f!.expiry, due: f!.due, issued: f!.issued, remindDays: f!.remindDays }),
    { success: tr("Saved"), onDone: done });
  const reread = useAction(() => api.post<Paper>(`/api/papers/${id}/read`), { success: tr("The text will be read again."), onDone: done });
  const del = useAction(() => api.del(`/api/papers/${id}`), { success: tr("Paper deleted"), onDone: () => { done(); onClose(); } });
  const p = paper.data;
  const set = (patch: Partial<Paper>) => setF((x) => (x ? { ...x, ...patch } : x));

  return (
    <Modal open wide="xl" onClose={onClose} title={<span className="flex items-center gap-2"><FileText size={16} />{p ? paperTitle(p) : tr("Paper")}</span>} footer={p && <>
      <Button icon={<Download size={15} />} onClick={() => window.open(fileURL(p.id, true), "_blank", "noopener")}>{tr("Download")}</Button>
      {p.mine && <Button variant="danger" icon={<Trash2 size={15} />} loading={del.isPending} onClick={async () => {
        if (await confirm({ title: tr("Delete this paper?"), text: tr("\"{0}\" is deleted from the NAS for good, with its text.", paperTitle(p)), confirm: tr("Delete"), danger: true })) del.mutate();
      }}>{tr("Delete")}</Button>}
      {p.mine && <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>}
    </>}>
      {paper.isLoading ? <Spinner /> : paper.error ? <ErrorBox error={paper.error} /> : p && f && (
        <div className="grid gap-5 md:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)]">
          <div className="max-h-[70vh] overflow-y-auto rounded-lg border border-line bg-panel-2 p-2"><Preview p={p} /></div>
          <div className="space-y-4 text-[13.5px]">
            {!p.mine && (
              <Notice tone="info">{p.sharedVia === "category"
                ? tr("{0} shares the category \"{1}\" with you (read only).", p.owner, categoryName(p.category))
                : tr("{0} shares this paper with you (read only).", p.owner)}</Notice>
            )}
            {p.mine ? (
              <>
                <Field label={tr("Name")}><Input value={f.title} maxLength={200} placeholder={paperTitle({ ...p, title: "" })} onChange={(e) => set({ title: e.target.value })} /></Field>
                <Field label={tr("Category")} hint={!p.categorySet && p.ocr === "done" ? tr("Chosen from the text of the paper: change it if it is wrong.") : undefined}>
                  <Select value={f.category} onChange={(e) => set({ category: e.target.value })}>
                    {CATEGORIES.map((c) => <option key={c} value={c}>{categoryName(c)}</option>)}
                  </Select>
                </Field>
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={tr("End of validity")} hint={tr("Passport, ID card, insurance…")}><Input type="date" value={f.expiry} onChange={(e) => set({ expiry: e.target.value })} /></Field>
                  <Field label={tr("Remind me")}>
                    <Select value={String(f.remindDays)} disabled={!f.expiry} onChange={(e) => set({ remindDays: Number(e.target.value) })}>
                      {(REMIND.includes(f.remindDays) ? REMIND : [...REMIND, f.remindDays]).map((d) => <option key={d} value={d}>{remindName(d)}</option>)}
                    </Select>
                  </Field>
                  <Field label={tr("To pay or answer by")}><Input type="date" value={f.due} onChange={(e) => set({ due: e.target.value })} /></Field>
                  <Field label={tr("Date of the paper")}><Input type="date" value={f.issued} onChange={(e) => set({ issued: e.target.value })} /></Field>
                </div>
                <Field label={tr("Note")}><textarea className="input min-h-[70px] w-full" maxLength={4000} value={f.note} onChange={(e) => set({ note: e.target.value })} /></Field>
                <div className="flex flex-wrap items-center gap-2">
                  <Button size="sm" icon={<Share2 size={14} />} onClick={() => setSharing(true)}>{tr("Share")}</Button>
                  <span className="text-muted text-[12.5px]">{p.shared ? tr("Shared (read only)") : tr("Private")}</span>
                </div>
              </>
            ) : (
              <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5">
                <dt className="text-muted">{tr("Category")}</dt><dd>{categoryName(p.category)}</dd>
                {p.expiry && <><dt className="text-muted">{tr("End of validity")}</dt><dd>{day(p.expiry)}</dd></>}
                {p.due && <><dt className="text-muted">{tr("To pay or answer by")}</dt><dd>{day(p.due)}</dd></>}
                {p.issued && <><dt className="text-muted">{tr("Date of the paper")}</dt><dd>{day(p.issued)}</dd></>}
                {p.note && <><dt className="text-muted">{tr("Note")}</dt><dd className="whitespace-pre-wrap">{p.note}</dd></>}
              </dl>
            )}
            <div className="text-muted text-[12px]">
              {tr("Added {0}", dateTime(p.added))} · {bytes(p.size)}{p.pages > 0 && <> · {trn(p.pages, "{0} page", "{0} pages")}</>}
            </div>
            <div>
              {p.ocr === "pending" ? (
                <p className="text-muted flex items-center gap-1.5 text-[12.5px]"><Loader2 size={13} className="animate-spin" />{tr("Reading the text of the paper…")}</p>
              ) : p.ocr === "done" ? (
                <Details label={trn(p.words, "Text found ({0} word)", "Text found ({0} words)")}>
                  <pre className="max-h-64 overflow-y-auto whitespace-pre-wrap rounded bg-panel-2 p-2 font-sans text-[12.5px]">{text.data?.text}</pre>
                </Details>
              ) : (
                <div className="flex flex-wrap items-center gap-2 text-[12.5px]">
                  <span className="text-muted">{p.ocr === "failed" ? tr("The text of this paper could not be read.") : tr("No text found in this paper.")}</span>
                  {p.mine && <Button size="sm" icon={<RefreshCcw size={13} />} loading={reread.isPending} onClick={() => reread.mutate()}>{tr("Read again")}</Button>}
                </div>
              )}
            </div>
            <ErrorBox error={save.error || del.error} />
          </div>
        </div>
      )}
      {sharing && p && <ShareModal title={tr("Share \"{0}\"", paperTitle(p))} share={p.share} text={tr("Choose who can see this paper. They can read and download it; only you can change or delete it.")}
        onClose={() => setSharing(false)} onSave={(share) => api.put(`/api/papers/${id}/share`, share).then(done)} />}
    </Modal>
  );
}

function People({ share, onChange }: { share: Share; onChange: (s: Share) => void }) {
  const people = useQuery({ queryKey: ["papers-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/papers/people") });
  const toggle = (l: string[], x: string) => (l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  if (people.isLoading) return <Spinner />;
  return (
    <div className="space-y-3">
      <Field label={tr("People")}>
        {people.data?.users.length ? (
          <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data.users.map((u) => <Checkbox key={u} checked={share.users.includes(u)} onChange={() => onChange({ ...share, users: toggle(share.users, u) })} label={u} />)}</div>
        ) : <p className="text-muted text-[12.5px]">{tr("No other account on this NAS yet.")}</p>}
      </Field>
      {(people.data?.groups.length ?? 0) > 0 && (
        <Field label={tr("Groups")}>
          <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data!.groups.map((g) => <Checkbox key={g} checked={share.groups.includes(g)} onChange={() => onChange({ ...share, groups: toggle(share.groups, g) })} label={<span><Users size={12} className="mr-1 inline" />{g}</span>} />)}</div>
        </Field>
      )}
    </div>
  );
}

function ShareModal({ title, text, share, onClose, onSave }: { title: string; text: string; share: Share; onClose: () => void; onSave: (s: Share) => Promise<unknown> }) {
  const [s, setS] = useState<Share>(share);
  const save = useAction(() => onSave(s), { success: tr("Sharing saved"), onDone: onClose });
  const none = s.users.length + s.groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{title}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      <div className="space-y-4 text-[13.5px]">
        <p className="text-muted">{text}</p>
        <People share={s} onChange={setS} />
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function CategoriesModal({ onClose }: { onClose: () => void }) {
  const cats = useQuery({ queryKey: ["papers-categories"], queryFn: () => api.get<CategorySettings[]>("/api/papers/categories") });
  const [sel, setSel] = useState<string>("bills");
  const [f, setF] = useState<{ share: Share; words: string } | null>(null);
  useEffect(() => {
    const c = cats.data?.find((x) => x.id === sel);
    if (c) setF({ share: c.share, words: c.keywords.join(", ") });
  }, [cats.data, sel]);
  const save = useAction(() => api.put("/api/papers/categories", { id: sel, share: f!.share, keywords: f!.words.split(",").map((w) => w.trim()).filter(Boolean) }), { success: tr("Saved") });
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><Tags size={16} />{tr("Categories and sharing")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Close")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {cats.isLoading ? <Spinner /> : (
        <div className="grid gap-4 sm:grid-cols-[200px_1fr]">
          <ul className="space-y-0.5">
            {CATEGORIES.map((c) => {
              const x = cats.data?.find((y) => y.id === c);
              const shared = !!x && x.share.users.length + x.share.groups.length > 0;
              return (
                <li key={c}>
                  <button type="button" onClick={() => setSel(c)} className={cx("flex w-full items-center justify-between rounded-lg px-3 py-1.5 text-left text-[13px]", sel === c ? "bg-accent-soft text-accent" : "hover:bg-panel-2")}>
                    {categoryName(c)}{shared && <Users size={12} />}
                  </button>
                </li>
              );
            })}
          </ul>
          {f && (
            <div className="space-y-4 text-[13.5px]">
              <p className="text-muted">{tr("Share every paper of \"{0}\" at once, with the people and groups you choose (read only): the papers you add to it later are shared too.", categoryName(sel))}</p>
              <People share={f.share} onChange={(share) => setF({ ...f, share })} />
              <Field label={tr("Your own words for this category")} hint={tr("Separated by commas. A paper whose text holds one of them is filed here, for example the name of your insurer or of a school.")}>
                <Input value={f.words} maxLength={2000} onChange={(e) => setF({ ...f, words: e.target.value })} />
              </Field>
              <ErrorBox error={save.error} />
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["papers-settings"], queryFn: () => api.get<PapersSettings>("/api/papers/settings") });
  const [f, setF] = useState<PapersSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/papers/settings", { off: f!.off, quotaMb: f!.quotaMb, fileMb: f!.fileMb }), { success: tr("Saved"), onDone: onClose });
  const backup = useAction((task: string) => api.post("/api/papers/backup", { task }), { success: tr("The papers are now in this backup.") });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("My papers settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f || !s.data ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(on) => setF({ ...f, off: !on })} label={tr("My papers is on")} hint={tr("Turned off, the app leaves the menus of every account; the papers stay on the NAS.")} />
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Space per account (MB)")}><Input type="number" min={1} value={f.quotaMb} onChange={(e) => setF({ ...f, quotaMb: Number(e.target.value) })} /></Field>
            <Field label={tr("Largest paper (MB)")}><Input type="number" min={1} max={2048} value={f.fileMb} onChange={(e) => setF({ ...f, fileMb: Number(e.target.value) })} /></Field>
          </div>
          <p className="text-muted">{trn(s.data.count, "{0} paper on the NAS.", "{0} papers on the NAS.")}</p>
          {!s.data.ocr && <Notice tone="warn">{tr("Text recognition is not installed: scans cannot be searched or filed by their text. Install \"Text recognition (OCR)\" in the App Center, under StrataOS apps.")}</Notice>}
          <Details label={tr("Where the papers are kept")}>
            <p className="font-mono text-[12px] break-all">{s.data.dir}</p>
            {s.data.onSystemDisk && <p className="text-warn mt-1">{tr("They are on the system disk because there was no storage volume yet.")}</p>}
          </Details>
          <Field label={tr("Backup")}>
            {s.data.backups.some((b) => b.covers) ? (
              <p className="flex items-center gap-1.5"><Badge tone="ok" dot>{tr("Backed up")}</Badge>{s.data.backups.filter((b) => b.covers).map((b) => b.name).join(", ")}</p>
            ) : s.data.backups.length ? (
              <div className="space-y-2">
                <p className="text-warn">{tr("The papers are not in any backup yet.")}</p>
                {s.data.backups.filter((b) => b.addable).map((b) => (
                  <Button key={b.id} size="sm" icon={<FolderPlus size={14} />} loading={backup.isPending} onClick={() => backup.mutate(b.id, { onSuccess: () => void s.refetch() })}>{tr("Add to the backup \"{0}\"", b.name)}</Button>
                ))}
              </div>
            ) : <p className="text-warn">{tr("No backup of folders yet: create one in Backup, then add the papers to it here.")}</p>}
          </Field>
          <ErrorBox error={save.error || backup.error} />
        </div>
      )}
    </Modal>
  );
}
