// The Notes app: family notes in Markdown (api/h_notesapp.go). A list with
// search, folders, tags and pins beside the open note; the note is shown
// formatted (checkboxes can be ticked) and edited with a toolbar. On a
// phone the list and the note take the whole screen in turn.
import { Fragment, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft, Bold, CheckSquare, Download, Eye, FileText, Folder, Hash, Heading, History, Image as ImageIcon, Italic, Link2, List, ListOrdered, NotebookPen,
  Paperclip, Pencil, Pin, PinOff, Plus, Printer, Quote, Search, Settings, Share2, Trash2, Users, X,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { ago, bytes, cx, dateTime } from "../lib/format";
import { lang, srv, tr, trn } from "../lib/i18n";
import { parse, toHTML, toggleTask, type Block, type Inline } from "../lib/notesMd";
import { Badge, Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Select, Spinner, Switch, useUI } from "../components/ui";
import { useItemIntent } from "../lib/intent";

interface NoteSummary {
  id: string;
  title: string;
  excerpt: string;
  folder: string;
  tags: string[];
  owner: string;
  mine: boolean;
  pinned: boolean;
  shared: boolean;
  canEdit: boolean;
  files: number;
  tasks: number;
  tasksDone: number;
  updated: string;
  updatedBy: string;
}

interface Attachment { id: string; name: string; type: string; size: number; added: string; by: string }

interface Note extends NoteSummary {
  body: string;
  rev: number;
  created: string;
  share: { users: string[]; groups: string[]; edit?: boolean };
  attachments: Attachment[];
}

interface NoteList { notes: NoteSummary[]; folders: string[]; tags: string[]; space: { used: number; limit: number } }
interface Version { rev: number; title: string; body: string; saved: string; by: string }
interface NotesSettings { off: boolean; versions: number; quotaMb: number; fileMb: number; count: number }

type Filter = { kind: "all" | "pinned" | "shared" | "mine" } | { kind: "folder" | "tag"; value: string };

const fileURL = (id: string, fid: string) => `/api/notes/${id}/files/${fid}`;

/** Sends a file to a note (raw body, like the file uploads). */
async function uploadFile(id: string, f: File): Promise<Attachment> {
  const res = await fetch(`/api/notes/${id}/files?name=${encodeURIComponent(f.name)}`, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as Attachment;
}

/* ---------- Formatted note ---------- */

function Inlines({ c }: { c: Inline[] }) {
  return <>{c.map((n, k) => {
    switch (n.t) {
      case "text": return <Fragment key={k}>{n.v}</Fragment>;
      case "br": return <br key={k} />;
      case "code": return <code key={k} className="rounded bg-panel-2 px-1 font-mono text-[12.5px]">{n.v}</code>;
      case "b": return <strong key={k}><Inlines c={n.c} /></strong>;
      case "i": return <em key={k}><Inlines c={n.c} /></em>;
      case "s": return <del key={k} className="text-muted"><Inlines c={n.c} /></del>;
      case "a": return <a key={k} href={n.href} target="_blank" rel="noopener noreferrer" className="text-accent underline"><Inlines c={n.c} /></a>;
      case "img": return <img key={k} src={n.src} alt={n.alt} loading="lazy" className="my-2 max-h-[420px] max-w-full rounded-lg" />;
    }
  })}</>;
}

function Blocks({ blocks, onTick }: { blocks: Block[]; onTick?: (line: number) => void }) {
  return <>{blocks.map((b, k) => {
    switch (b.t) {
      case "h": {
        const size = ["text-[22px]", "text-[18px]", "text-[16px]", "text-[15px]", "text-[14px]", "text-[13px]"][b.level - 1];
        return <div key={k} role="heading" aria-level={b.level} className={cx("mt-4 mb-2 font-semibold first:mt-0", size)}><Inlines c={b.c} /></div>;
      }
      case "p": return <p key={k} className="my-2"><Inlines c={b.c} /></p>;
      case "code": return <pre key={k} className="my-2 overflow-x-auto rounded-lg bg-panel-2 p-3 font-mono text-[12.5px]">{b.v}</pre>;
      case "hr": return <hr key={k} className="my-4 border-line" />;
      case "quote": return <blockquote key={k} className="my-2 border-l-[3px] border-line pl-3 text-muted"><Blocks blocks={b.c} onTick={onTick} /></blockquote>;
      case "list": {
        const L = b.ordered ? "ol" : "ul";
        const plain = b.items.every((it) => it.task);
        return (
          <L key={k} className={cx("my-2 space-y-1", plain ? "list-none pl-0" : b.ordered ? "list-decimal pl-6" : "list-disc pl-6")}>
            {b.items.map((it) => (
              <li key={it.line}>
                {it.task ? (
                  <label className={cx("inline-flex items-start gap-2", onTick ? "cursor-pointer" : "")}>
                    <input type="checkbox" className="mt-1 h-4 w-4 shrink-0 accent-[var(--accent)]" checked={!!it.done} disabled={!onTick} onChange={() => onTick?.(it.line)} />
                    <span className={it.done ? "text-muted line-through" : ""}><Inlines c={it.c} /></span>
                  </label>
                ) : <Inlines c={it.c} />}
                {it.sub.length > 0 && <div className="pl-5"><Blocks blocks={it.sub} onTick={onTick} /></div>}
              </li>
            ))}
          </L>
        );
      }
    }
  })}</>;
}

/** Prints the note (the browser saves it as PDF) from a hidden frame. */
function printNote(title: string, body: string) {
  const f = document.createElement("iframe");
  f.style.cssText = "position:fixed;width:0;height:0;border:0;right:0;bottom:0";
  const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;");
  f.srcdoc = `<!doctype html><html><head><meta charset="utf-8"><title>${esc(title || tr("Note"))}</title><style>
body{font:14px/1.6 system-ui,sans-serif;margin:2cm;color:#111}h1{font-size:22px}pre{background:#f3f3f3;padding:8px;white-space:pre-wrap}
blockquote{border-left:3px solid #ccc;margin:0;padding-left:10px;color:#555}img{max-width:100%}li.task{list-style:none}</style></head>
<body>${title ? `<h1>${esc(title)}</h1>` : ""}${toHTML(parse(body))}</body></html>`;
  f.onload = () => {
    const w = f.contentWindow;
    if (!w) return;
    // Wait for the images of the note.
    const imgs = Array.from(w.document.images);
    Promise.all(imgs.map((i) => (i.complete ? null : new Promise((r) => { i.onload = i.onerror = r; })))).then(() => {
      w.focus();
      w.print();
      setTimeout(() => f.remove(), 60_000);
    });
  };
  document.body.appendChild(f);
}

/* ---------- Editor ---------- */

type Draft = { title: string; body: string; folder: string; tags: string[] };

function Toolbar({ area, onChange, onFile, disabled }: { area: React.RefObject<HTMLTextAreaElement | null>; onChange: (v: string) => void; onFile: (image: boolean) => void; disabled?: boolean }) {
  const edit = (fn: (sel: string) => { text: string; cursor?: number }, linePrefix?: string) => {
    const ta = area.current;
    if (!ta) return;
    const { selectionStart: s, selectionEnd: e, value } = ta;
    let start = s, end = e, out: string;
    if (linePrefix !== undefined) {
      start = value.lastIndexOf("\n", s - 1) + 1;
      const nl = value.indexOf("\n", e);
      end = nl < 0 ? value.length : nl;
      const lines = value.slice(start, end).split("\n");
      const all = lines.every((l) => l.startsWith(linePrefix));
      out = lines.map((l, k) => (all ? l.slice(linePrefix.length) : (linePrefix === "1. " ? `${k + 1}. ` : linePrefix) + l)).join("\n");
    } else {
      out = fn(value.slice(s, e)).text;
    }
    const next = value.slice(0, start) + out + value.slice(end);
    onChange(next);
    requestAnimationFrame(() => {
      ta.focus();
      const c = linePrefix !== undefined ? start + out.length : s + (fn(value.slice(s, e)).cursor ?? out.length);
      ta.setSelectionRange(c, c);
    });
  };
  const wrap = (m: string, ph: string) => () => edit((sel) => ({ text: `${m}${sel || ph}${m}`, cursor: sel ? undefined : m.length + ph.length }));
  const btn = (title: string, icon: ReactNode, on: () => void) => <IconButton title={title} disabled={disabled} onClick={on} className="h-9 w-9">{icon}</IconButton>;
  return (
    <div className="flex flex-wrap items-center gap-0.5 border-b border-line px-1.5 py-1" role="toolbar" aria-label={tr("Formatting")}>
      {btn(tr("Bold"), <Bold size={16} />, wrap("**", tr("bold text")))}
      {btn(tr("Italic"), <Italic size={16} />, wrap("*", tr("text")))}
      {btn(tr("Heading"), <Heading size={16} />, () => edit((x) => ({ text: x }), "## "))}
      {btn(tr("Bulleted list"), <List size={16} />, () => edit((x) => ({ text: x }), "- "))}
      {btn(tr("Numbered list"), <ListOrdered size={16} />, () => edit((x) => ({ text: x }), "1. "))}
      {btn(tr("Checklist"), <CheckSquare size={16} />, () => edit((x) => ({ text: x }), "- [ ] "))}
      {btn(tr("Quote"), <Quote size={16} />, () => edit((x) => ({ text: x }), "> "))}
      {btn(tr("Link"), <Link2 size={16} />, () => edit((sel) => ({ text: `[${sel || tr("text")}](https://)`, cursor: (sel || tr("text")).length + 11 })))}
      <span className="mx-1 h-5 w-px bg-line" aria-hidden />
      {btn(tr("Add an image"), <ImageIcon size={16} />, () => onFile(true))}
      {btn(tr("Attach a file"), <Paperclip size={16} />, () => onFile(false))}
    </div>
  );
}

function NoteView({ id, me, folders, onBack, onDeleted, startEditing }: { id: string; me: Me; folders: string[]; onBack: () => void; onDeleted: () => void; startEditing: boolean }) {
  const qc = useQueryClient();
  const { toast, confirm } = useUI();
  const [editing, setEditing] = useState(startEditing);
  const editingRef = useRef(editing);
  editingRef.current = editing;
  // A shared note follows the others' changes while it is only read.
  const q = useQuery({ queryKey: ["note", id], queryFn: () => api.get<Note>(`/api/notes/${id}`), staleTime: 0, refetchInterval: (qq) => (editingRef.current ? false : qq.state.data?.shared || qq.state.data?.mine === false ? 15_000 : false) });
  const [draft, setDraft] = useState<Draft | null>(null);
  const [state, setState] = useState<"saved" | "saving" | "dirty" | "conflict" | "error">("saved");
  const rev = useRef(0);
  const dirty = useRef(false);
  const latest = useRef<Draft | null>(null);
  const area = useRef<HTMLTextAreaElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const [imageOnly, setImageOnly] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [modal, setModal] = useState<"share" | "versions" | "info" | null>(null);
  const [tagText, setTagText] = useState("");

  const note = q.data;
  // The draft follows the note while nothing is typed.
  useEffect(() => {
    if (!note || dirty.current) return;
    const d = { title: note.title, body: note.body, folder: note.folder, tags: note.tags };
    setDraft(d);
    latest.current = d;
    rev.current = note.rev;
  }, [note]);

  const save = async (force = false) => {
    const d = latest.current;
    if (!d || !dirty.current) return;
    dirty.current = false;
    setState("saving");
    try {
      const body: Record<string, unknown> = { rev: force ? 0 : rev.current, title: d.title, body: d.body };
      if (note?.mine) Object.assign(body, { folder: d.folder, tags: d.tags });
      const n = await api.put<Note>(`/api/notes/${id}`, body);
      rev.current = n.rev;
      qc.setQueryData(["note", id], n);
      void qc.invalidateQueries({ queryKey: ["notes"] });
      setState(dirty.current ? "dirty" : "saved");
    } catch (e) {
      dirty.current = true;
      if (e instanceof ApiError && e.status === 409) setState("conflict");
      else {
        setState("error");
        toast(srv((e as Error).message), "error");
      }
    }
  };
  const saveRef = useRef(save);
  saveRef.current = save;

  const change = (p: Partial<Draft>) => {
    setDraft((d) => {
      const n = { ...(d as Draft), ...p };
      latest.current = n;
      return n;
    });
    dirty.current = true;
    if (state !== "conflict") setState("dirty");
  };
  // Saved a moment after typing stops, and when leaving the note.
  useEffect(() => {
    if (state !== "dirty") return;
    const t = setTimeout(() => void saveRef.current(), 1200);
    return () => clearTimeout(t);
  }, [draft, state]);
  useEffect(() => () => { void saveRef.current(); }, []);
  useEffect(() => {
    const h = (e: BeforeUnloadEvent) => { if (dirty.current) e.preventDefault(); };
    window.addEventListener("beforeunload", h);
    return () => window.removeEventListener("beforeunload", h);
  }, []);

  const blocks = useMemo(() => parse(draft?.body ?? ""), [draft?.body]);

  const pin = useAction(() => api.put(`/api/notes/${id}/pin`, { pinned: !note?.pinned }));
  const remove = async () => {
    if (!note) return;
    const ok = await confirm({ title: tr("Delete this note?"), text: note.shared ? tr("\"{0}\" is shared: the people who have it will lose it too. Its earlier versions and attachments are deleted with it.", note.title || tr("Untitled")) : tr("\"{0}\", its earlier versions and attachments are deleted. This cannot be undone.", note.title || tr("Untitled")), confirm: tr("Delete"), danger: true });
    if (!ok) return;
    try {
      dirty.current = false;
      await api.del(`/api/notes/${id}`);
      toast(tr("Note deleted"));
      void qc.invalidateQueries({ queryKey: ["notes"] });
      onDeleted();
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
  };

  const addFiles = async (files: File[], image: boolean) => {
    if (!files.length) return;
    setUploading(true);
    try {
      for (const f of files) {
        const a = await uploadFile(id, f);
        const isImg = /^image\/(png|jpeg|gif|webp)$/.test(a.type);
        const md = isImg && image !== false ? `![${a.name.replace(/[[\]]/g, "")}](${fileURL(id, a.id)})` : `[${a.name.replace(/[[\]]/g, "")}](${fileURL(id, a.id)})`;
        const ta = area.current;
        const cur = latest.current?.body ?? "";
        const at = ta && editing ? ta.selectionEnd : cur.length;
        const sep = at > 0 && cur[at - 1] !== "\n" ? "\n" : "";
        change({ body: cur.slice(0, at) + sep + md + "\n" + cur.slice(at) });
      }
      void qc.invalidateQueries({ queryKey: ["note", id] });
    } catch (e) {
      toast(srv((e as Error).message), "error");
    } finally {
      setUploading(false);
    }
  };

  if (q.isLoading || !draft) return q.error ? <div className="p-5"><ErrorBox error={q.error} /><Button className="mt-3" icon={<ArrowLeft size={15} />} onClick={onBack}>{tr("Back")}</Button></div> : <Spinner />;
  if (!note) return null;
  const canEdit = note.canEdit;
  const status = { saved: tr("Saved"), saving: tr("Saving…"), dirty: tr("Not saved yet"), conflict: tr("Changed meanwhile"), error: tr("Not saved") }[state];

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex flex-wrap items-center gap-1 border-b border-line px-2 py-1.5">
        <IconButton title={tr("Back to the list")} className="lg:hidden" onClick={onBack}><ArrowLeft size={17} /></IconButton>
        {canEdit && (
          <Button size="sm" variant={editing ? "primary" : "secondary"} icon={editing ? <Eye size={15} /> : <Pencil size={15} />} onClick={() => { if (editing) void save(); setEditing(!editing); }}>
            {editing ? tr("Done") : tr("Edit")}
          </Button>
        )}
        <span className={cx("ml-1 text-[12px]", state === "conflict" || state === "error" ? "text-danger" : "text-muted")} aria-live="polite">{canEdit ? status : tr("Read only")}</span>
        <div className="ml-auto flex items-center gap-0.5">
          <IconButton title={note.pinned ? tr("Unpin") : tr("Pin to the top")} onClick={() => pin.mutate()}>{note.pinned ? <PinOff size={16} /> : <Pin size={16} />}</IconButton>
          {note.mine && <IconButton title={tr("Share")} onClick={() => setModal("share")}><Share2 size={16} /></IconButton>}
          <IconButton title={tr("Earlier versions")} onClick={() => setModal("versions")}><History size={16} /></IconButton>
          <a className="btn-icon inline-flex h-8 w-8 items-center justify-center rounded-lg text-muted hover:bg-panel-2 hover:text-fg" title={tr("Download as Markdown")} aria-label={tr("Download as Markdown")} href={`/api/notes/${id}/export.md`} download><Download size={16} /></a>
          <IconButton title={tr("Print or save as PDF")} onClick={() => printNote(draft.title, draft.body)}><Printer size={16} /></IconButton>
          <IconButton title={tr("Details")} onClick={() => setModal("info")}><FileText size={16} /></IconButton>
          {note.mine && <IconButton title={tr("Delete")} onClick={remove}><Trash2 size={16} /></IconButton>}
        </div>
      </div>

      {state === "conflict" && (
        <div className="flex flex-wrap items-center gap-2 border-b border-line bg-warn/10 px-4 py-2 text-[13px]">
          <span className="min-w-0 flex-1">{tr("This note was changed on another device or by someone else while you were typing.")}</span>
          <Button size="sm" onClick={() => { dirty.current = false; setState("saved"); void q.refetch(); }}>{tr("Load their version")}</Button>
          <Button size="sm" variant="primary" onClick={() => { dirty.current = true; void save(true); }}>{tr("Keep mine")}</Button>
        </div>
      )}

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-[820px] px-4 py-4 sm:px-6">
          {editing ? (
            <input aria-label={tr("Title")} className="w-full bg-transparent text-[22px] font-semibold outline-none placeholder:text-muted" placeholder={tr("Title")} value={draft.title} maxLength={200} onChange={(e) => change({ title: e.target.value })} />
          ) : (
            <h2 className="text-[22px] font-semibold">{draft.title || <span className="text-muted">{tr("Untitled")}</span>}</h2>
          )}
          <div className="mt-1 mb-3 flex flex-wrap items-center gap-1.5 text-[12px] text-muted">
            {!note.mine && <Badge tone="accent"><Users size={11} className="mr-1 inline" />{tr("Shared by {0}", note.owner)}</Badge>}
            {note.mine && note.shared && <Badge tone="accent"><Users size={11} className="mr-1 inline" />{tr("Shared")}</Badge>}
            <span>{tr("Changed {0} by {1}", ago(note.updated), note.updatedBy)}</span>
          </div>

          {editing && note.mine && (
            <div className="mb-3 grid gap-2 sm:grid-cols-2">
              <Field label={tr("Folder")}>
                <Input list="notes-folders" value={draft.folder} maxLength={60} placeholder={tr("No folder")} onChange={(e) => change({ folder: e.target.value })} />
              </Field>
              <datalist id="notes-folders">{folders.map((f) => <option key={f} value={f} />)}</datalist>
              <Field label={tr("Tags")}>
                <div className="input flex min-h-[38px] flex-wrap items-center gap-1 py-1">
                  {draft.tags.map((t) => (
                    <span key={t} className="inline-flex items-center gap-1 rounded-md bg-panel-2 px-1.5 text-[12px]">#{t}
                      <button type="button" aria-label={tr("Remove the tag {0}", t)} onClick={() => change({ tags: draft.tags.filter((x) => x !== t) })}><X size={11} /></button>
                    </span>
                  ))}
                  <input className="min-w-[80px] flex-1 bg-transparent outline-none" value={tagText} placeholder={draft.tags.length ? "" : tr("Add a tag")} aria-label={tr("Add a tag")}
                    onChange={(e) => setTagText(e.target.value)}
                    onKeyDown={(e) => {
                      if ((e.key === "Enter" || e.key === "," || e.key === " ") && tagText.trim()) {
                        e.preventDefault();
                        const t = tagText.trim().replace(/^#/, "");
                        if (t && !draft.tags.some((x) => x.toLowerCase() === t.toLowerCase())) change({ tags: [...draft.tags, t] });
                        setTagText("");
                      }
                    }} />
                </div>
              </Field>
            </div>
          )}
          {!editing && draft.tags.length > 0 && <div className="mb-3 flex flex-wrap gap-1">{draft.tags.map((t) => <span key={t} className="rounded-md bg-panel-2 px-1.5 text-[12px] text-muted">#{t}</span>)}</div>}

          {editing ? (
            <div className="card overflow-hidden">
              <Toolbar area={area} disabled={uploading} onChange={(v) => change({ body: v })} onFile={(img) => { setImageOnly(img); fileInput.current?.click(); }} />
              <textarea ref={area} aria-label={tr("Text of the note")} value={draft.body} placeholder={tr("Write here… Use the buttons above for bold text, lists and checkboxes.")}
                className="block min-h-[50vh] w-full resize-y bg-transparent p-3 font-mono text-[13.5px] leading-relaxed outline-none"
                onChange={(e) => change({ body: e.target.value })}
                onPaste={(e) => {
                  const files = Array.from(e.clipboardData.files).filter((f) => f.type.startsWith("image/"));
                  if (files.length) { e.preventDefault(); void addFiles(files, true); }
                }} />
              {uploading && <div className="border-t border-line px-3 py-1.5 text-[12px] text-muted">{tr("Sending the file…")}</div>}
            </div>
          ) : draft.body.trim() ? (
            <div className="text-[14.5px] leading-relaxed break-words">
              <Blocks blocks={blocks} onTick={canEdit ? (line) => { change({ body: toggleTask(latest.current?.body ?? "", line) }); } : undefined} />
            </div>
          ) : (
            <p className="text-muted">{canEdit ? tr("This note is empty: press Edit to write.") : tr("This note is empty.")}</p>
          )}
          <input ref={fileInput} type="file" hidden multiple accept={imageOnly ? "image/png,image/jpeg,image/gif,image/webp" : undefined} onChange={(e) => { const fs = Array.from(e.target.files ?? []); e.target.value = ""; void addFiles(fs, imageOnly); }} />

          {note.attachments.length > 0 && (
            <div className="mt-6 border-t border-line pt-3">
              <div className="mb-1.5 text-[12.5px] font-medium text-muted">{tr("Attachments")}</div>
              <ul className="space-y-1 text-[13px]">
                {note.attachments.map((a) => (
                  <li key={a.id} className="flex items-center gap-2">
                    <Paperclip size={13} className="shrink-0 text-muted" />
                    <a className="min-w-0 truncate text-accent hover:underline" href={`${fileURL(id, a.id)}?download=1`} download={a.name}>{a.name}</a>
                    <span className="text-muted text-[12px]">{bytes(a.size)}</span>
                    {canEdit && <button type="button" className="ml-auto text-muted hover:text-danger" aria-label={tr("Delete the attachment {0}", a.name)} onClick={async () => {
                      if (!(await confirm({ title: tr("Delete this attachment?"), text: a.name, confirm: tr("Delete"), danger: true }))) return;
                      try { await api.del(`/api/notes/${id}/files/${a.id}`); void q.refetch(); } catch (e) { toast(srv((e as Error).message), "error"); }
                    }}><Trash2 size={14} /></button>}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      </div>

      {modal === "share" && <ShareModal note={note} onClose={() => setModal(null)} />}
      {modal === "versions" && <VersionsModal note={note} onClose={() => setModal(null)} onRestored={() => { dirty.current = false; void q.refetch(); }} />}
      {modal === "info" && (
        <Modal open onClose={() => setModal(null)} title={tr("Details")}>
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-[13px]">
            <dt className="text-muted">{tr("Owner")}</dt><dd>{note.owner === me.username ? tr("You") : note.owner}</dd>
            <dt className="text-muted">{tr("Created")}</dt><dd>{dateTime(note.created)}</dd>
            <dt className="text-muted">{tr("Changed")}</dt><dd>{dateTime(note.updated)} · {note.updatedBy}</dd>
            <dt className="text-muted">{tr("Words")}</dt><dd>{(draft.body.match(/\S+/g) ?? []).length}</dd>
            {note.tasks > 0 && <><dt className="text-muted">{tr("Checkboxes")}</dt><dd>{tr("{0} of {1} ticked", note.tasksDone, note.tasks)}</dd></>}
          </dl>
        </Modal>
      )}
    </div>
  );
}

/* ---------- Sharing, versions, settings ---------- */

function ShareModal({ note, onClose }: { note: Note; onClose: () => void }) {
  const people = useQuery({ queryKey: ["notes-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/notes/people") });
  const [users, setUsers] = useState<string[]>(note.share.users);
  const [groups, setGroups] = useState<string[]>(note.share.groups);
  const [edit, setEdit] = useState(!!note.share.edit);
  const save = useAction(() => api.put(`/api/notes/${note.id}/share`, { users, groups, edit }), { success: tr("Sharing saved"), onDone: onClose });
  const toggle = (l: string[], set: (v: string[]) => void, x: string) => set(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", note.title || tr("Untitled"))}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Choose who can see this note. Only you can delete it or change who has it.")}</p>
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
              <option value="edit">{tr("Read and change the text")}</option>
            </Select>
          </Field>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function VersionsModal({ note, onClose, onRestored }: { note: Note; onClose: () => void; onRestored: () => void }) {
  const vs = useQuery({ queryKey: ["note-versions", note.id], queryFn: () => api.get<Version[]>(`/api/notes/${note.id}/versions`), staleTime: 0 });
  const [sel, setSel] = useState<Version | null>(null);
  const restore = useAction(() => api.post(`/api/notes/${note.id}/versions/${sel!.rev}/restore`), { success: tr("Version restored"), onDone: () => { onRestored(); onClose(); } });
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><History size={16} />{tr("Earlier versions")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Close")}</Button>
      {note.canEdit && <Button variant="primary" disabled={!sel} loading={restore.isPending} onClick={() => restore.mutate()}>{tr("Restore this version")}</Button>}
    </>}>
      {vs.isLoading ? <Spinner /> : !vs.data?.length ? (
        <Empty icon={<History />} title={tr("No earlier version yet")} text={tr("A version is kept when someone else changes the note, or when you change it again after a pause.")} />
      ) : (
        <div className="grid gap-3 sm:grid-cols-[220px_1fr]">
          <ul className="max-h-[50vh] space-y-1 overflow-y-auto">
            {vs.data.map((v) => (
              <li key={v.rev}>
                <button type="button" onClick={() => setSel(v)} className={cx("w-full rounded-lg px-3 py-2 text-left text-[13px]", sel?.rev === v.rev ? "bg-accent-soft text-accent" : "hover:bg-panel-2")}>
                  <div className="font-medium">{dateTime(v.saved)}</div>
                  <div className="text-muted text-[12px]">{v.by}</div>
                </button>
              </li>
            ))}
          </ul>
          <div className="max-h-[50vh] min-h-[160px] overflow-y-auto rounded-lg border border-line p-3 text-[13.5px]">
            {sel ? <><div className="mb-2 font-semibold">{sel.title}</div><Blocks blocks={parse(sel.body)} /></> : <p className="text-muted">{tr("Choose a version to see it.")}</p>}
          </div>
        </div>
      )}
      <ErrorBox error={restore.error} />
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["notes-settings"], queryFn: () => api.get<NotesSettings>("/api/notes/settings") });
  const [f, setF] = useState<NotesSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/notes/settings", f), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Notes settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("Notes app turned on")} hint={tr("Turned off, it leaves everyone's menus; the notes are kept.")} />
          <Field label={tr("Space for the notes of each account (MB)")} hint={tr("Text, earlier versions and attachments together.")}>
            <Input type="number" min={1} value={f.quotaMb} onChange={(e) => setF({ ...f, quotaMb: Number(e.target.value) })} />
          </Field>
          <Field label={tr("Largest attachment (MB)")}>
            <Input type="number" min={1} max={1024} value={f.fileMb} onChange={(e) => setF({ ...f, fileMb: Number(e.target.value) })} />
          </Field>
          <Field label={tr("Earlier versions kept per note")}>
            <Input type="number" min={1} max={200} value={f.versions} onChange={(e) => setF({ ...f, versions: Number(e.target.value) })} />
          </Field>
          <p className="text-[12px] text-muted">{trn(f.count, "{0} note on this NAS.", "{0} notes on this NAS.", f.count)} {tr("They are saved with the configuration backup when it includes the secrets (encrypted).")}</p>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Page ---------- */

export default function NotesPage({ me }: { me: Me }) {
  const qc = useQueryClient();
  const { toast } = useUI();
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<Filter>({ kind: "all" });
  const [open, setOpen] = useState<string | null>(() => new URLSearchParams(location.search).get("n"));
  // Opened from the global search.
  useItemIntent("notes", setOpen);
  const [fresh, setFresh] = useState<string | null>(null);
  const [settings, setSettings] = useState(false);
  const [debounced, setDebounced] = useState("");
  useEffect(() => { const t = setTimeout(() => setDebounced(search.trim()), 250); return () => clearTimeout(t); }, [search]);
  const folderQ = filter.kind === "folder" ? filter.value : "";
  const tagQ = filter.kind === "tag" ? filter.value : "";
  const list = useQuery({
    queryKey: ["notes", debounced, folderQ, tagQ],
    queryFn: () => api.get<NoteList>(`/api/notes?${new URLSearchParams({ q: debounced, folder: folderQ, tag: tagQ })}`),
    placeholderData: (p) => p,
    refetchInterval: 30_000,
  });
  const admin = me.role === "admin";

  // The open note is in the address (?n=), so a link or a reload opens it.
  useEffect(() => {
    const u = new URL(location.href);
    if (open) u.searchParams.set("n", open); else u.searchParams.delete("n");
    if (u.href !== location.href) history.replaceState(history.state, "", u);
  }, [open]);

  const create = async () => {
    try {
      const n = await api.post<Note>("/api/notes", { title: "", body: "", folder: filter.kind === "folder" ? filter.value : "", tags: filter.kind === "tag" ? [filter.value] : [] });
      qc.setQueryData(["note", n.id], n);
      void qc.invalidateQueries({ queryKey: ["notes"] });
      setFresh(n.id);
      setOpen(n.id);
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
  };

  if (list.error instanceof ApiError && list.error.status === 403) {
    return (
      <div>
        <PageHeader title={tr("Notes")} icon={<NotebookPen size={20} />} />
        <Empty icon={<NotebookPen />} title={tr("The Notes app is turned off")} text={admin ? tr("Turn it on to let everyone write and share notes.") : tr("An administrator turned it off.")}
          action={admin ? <Button variant="primary" onClick={async () => { await api.put("/api/notes/settings", { off: false }); void qc.invalidateQueries(); }}>{tr("Turn on")}</Button> : undefined} />
      </div>
    );
  }

  const data = list.data;
  const shown = (data?.notes ?? []).filter((n) => filter.kind === "pinned" ? n.pinned : filter.kind === "shared" ? !n.mine : filter.kind === "mine" ? n.mine : true);
  const nav = (label: ReactNode, f: Filter, icon: ReactNode, key: string) => {
    const on = filter.kind === f.kind && ("value" in f ? "value" in filter && filter.value === f.value : true);
    return <button key={key} type="button" onClick={() => setFilter(f)} className={cx("flex shrink-0 items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[13px] whitespace-nowrap", on ? "bg-accent-soft text-accent" : "text-muted hover:bg-panel-2 hover:text-fg")}>{icon}<span className="truncate">{label}</span></button>;
  };

  return (
    <div className="flex h-[calc(100dvh-11rem)] min-h-[480px] flex-col lg:h-[calc(100dvh-7rem)]">
      <div className={cx(open ? "hidden lg:block" : "")}>
        <PageHeader title={tr("Notes")} subtitle={tr("Write, tick and share notes with your family.")} icon={<NotebookPen size={20} />} actions={<>
          {admin && <IconButton title={tr("Notes settings")} onClick={() => setSettings(true)}><Settings size={17} /></IconButton>}
          <Button variant="primary" icon={<Plus size={16} />} onClick={create}>{tr("New note")}</Button>
        </>} />
      </div>
      <div className="card flex min-h-0 flex-1 overflow-hidden">
        {/* The list */}
        <div className={cx("flex min-h-0 w-full flex-col border-line lg:w-[340px] lg:shrink-0 lg:border-r", open ? "hidden lg:flex" : "flex")}>
          <div className="border-b border-line p-2">
            <label className="flex items-center gap-2 rounded-lg bg-panel-2 px-2.5">
              <Search size={15} className="text-muted" />
              <input className="h-9 min-w-0 flex-1 bg-transparent text-[13.5px] outline-none" type="search" placeholder={tr("Search the notes")} aria-label={tr("Search the notes")} value={search} onChange={(e) => setSearch(e.target.value)} />
            </label>
            <div className="mt-2 flex gap-1 overflow-x-auto pb-0.5">
              {nav(tr("All"), { kind: "all" }, <FileText size={14} />, "all")}
              {nav(tr("Pinned"), { kind: "pinned" }, <Pin size={14} />, "pinned")}
              {nav(tr("Mine"), { kind: "mine" }, <Pencil size={14} />, "mine")}
              {nav(tr("Shared with me"), { kind: "shared" }, <Users size={14} />, "shared")}
              {data?.folders.map((f) => nav(f, { kind: "folder", value: f }, <Folder size={14} />, "f:" + f))}
              {data?.tags.map((t) => nav(t, { kind: "tag", value: t }, <Hash size={14} />, "t:" + t))}
            </div>
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto">
            {list.isLoading ? <Spinner /> : shown.length === 0 ? (
              debounced || filter.kind !== "all" ? <Empty icon={<Search />} title={tr("No note found")} /> : (
                <Empty icon={<NotebookPen />} title={tr("No note yet")} text={tr("Shopping lists, recipes, ideas, codes for the holidays…: write them here and share them with your family.")} action={<Button variant="primary" icon={<Plus size={16} />} onClick={create}>{tr("New note")}</Button>} />
              )
            ) : (
              <ul>
                {shown.map((n) => (
                  <li key={n.id}>
                    <button type="button" onClick={() => setOpen(n.id)} className={cx("block w-full border-b border-line px-3.5 py-2.5 text-left", open === n.id ? "bg-accent-soft" : "hover:bg-panel-2")}>
                      <div className="flex items-center gap-1.5">
                        {n.pinned && <Pin size={12} className="shrink-0 text-accent" aria-label={tr("Pinned")} />}
                        <span className="min-w-0 flex-1 truncate text-[13.5px] font-medium">{n.title || <span className="text-muted">{tr("Untitled")}</span>}</span>
                        {(n.shared || !n.mine) && <Users size={12} className="shrink-0 text-muted" aria-label={tr("Shared")} />}
                        {n.files > 0 && <Paperclip size={12} className="shrink-0 text-muted" aria-label={tr("Attachments")} />}
                      </div>
                      {n.excerpt && <div className="mt-0.5 line-clamp-2 text-[12.5px] text-muted">{n.excerpt}</div>}
                      <div className="mt-1 flex flex-wrap items-center gap-x-2 text-[11.5px] text-muted">
                        <span>{ago(n.updated)}</span>
                        {!n.mine && <span>{tr("by {0}", n.owner)}</span>}
                        {n.tasks > 0 && <span className={n.tasksDone === n.tasks ? "text-ok" : ""}><CheckSquare size={11} className="mr-0.5 inline" />{n.tasksDone}/{n.tasks}</span>}
                        {n.folder && n.mine && <span><Folder size={11} className="mr-0.5 inline" />{n.folder}</span>}
                      </div>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
          {data && data.space.limit > 0 && (
            <div className="border-t border-line px-3 py-1.5 text-[11.5px] text-muted">{tr("{0} of {1} used", bytes(data.space.used), bytes(data.space.limit))}</div>
          )}
        </div>
        {/* The open note */}
        <div className={cx("min-h-0 min-w-0 flex-1", open ? "block" : "hidden lg:block")}>
          {open ? (
            <NoteView key={open} id={open} me={me} folders={data?.folders ?? []} startEditing={fresh === open} onBack={() => setOpen(null)} onDeleted={() => setOpen(null)} />
          ) : (
            <div className="flex h-full items-center justify-center p-6 text-center text-[13.5px] text-muted">{tr("Choose a note, or make a new one.")}</div>
          )}
        </div>
      </div>
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}
