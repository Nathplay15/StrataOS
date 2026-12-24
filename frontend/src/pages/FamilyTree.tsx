// The Family tree app ("Arbre généalogique", api/h_familytree.go): family
// trees of people and families, private or shared with people or groups
// (read only or with changes), with the photos of Photos and the memories of
// the Journal. The tree is shown around one person — grandparents, parents,
// partners, children, brothers and sisters — which reads well on a phone;
// a list finds anybody. GEDCOM files come in and go out. Names and notes are
// shown as text, never as HTML.
import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  ArrowLeft, BookHeart, Download, GitFork, Heart, Home, ImagePlus, Link2, List, Lock, MapPin, Network, Pencil, Plus, Search, Settings, Share2, Trash2, TreeDeciduous, Unlink, Upload, UserPlus, Users, X,
} from "lucide-react";
import { api, ApiError, q } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { cx } from "../lib/format";
import { lang, locale, tr, trn } from "../lib/i18n";
import { formatDay, photoURL as journalPhotoURL, type JournalEntry } from "../lib/journal";
import {
  emptyInput, formatDate, fullName, generationsAbove, indexTree, initials, inputOf, isDeceased, lifeSpan, nameOfFile, photoURL, relativesOf, searchPeople,
  type FTDate, type FTEvent, type FTMemory, type FTPerson, type FTSummary, type FTTree, type ImportReport, type PersonInput, type Qualifier, type Relation, type TreeIndex,
} from "../lib/familytree";
import { ChartView } from "./familytree/FamilyChart";
import { Badge, Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";

const MAX_IMPORT = 16 << 20;
const myPhotoURL = (path: string) => `/api/photos/thumb?${new URLSearchParams({ path, size: "s" })}`;
const words = () => ({ about: tr("about"), before: tr("before"), after: tr("after") });
const dateText = (d?: FTDate) => formatDate(d, locale, words());

/** "Born 12 March 1850 in Lyon" */
function eventLine(kind: "birth" | "death" | "married", e: FTEvent | undefined): string {
  const d = dateText(e?.date), p = e?.place ?? "";
  if (!d && !p) return "";
  const lines = {
    birth: [tr("Born {0} in {1}", d, p), tr("Born {0}", d), tr("Born in {0}", p)],
    death: [tr("Died {0} in {1}", d, p), tr("Died {0}", d), tr("Died in {0}", p)],
    married: [tr("Married {0} in {1}", d, p), tr("Married {0}", d), tr("Married in {0}", p)],
  }[kind];
  return d && p ? lines[0] : d ? lines[1] : lines[2];
}

export default function FamilyTreePage({ me }: { me: Me }) {
  const admin = me.role === "admin";
  const [open, setOpen] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [importing, setImporting] = useState(false);
  const [settings, setSettings] = useState(false);
  const auto = useRef(false);
  const list = useQuery({
    queryKey: ["familytree"],
    queryFn: () => api.get<{ trees: FTSummary[] }>("/api/familytree/trees"),
    retry: (n, e) => !(e instanceof ApiError && e.status === 403) && n < 2,
  });
  const off = list.error instanceof ApiError && list.error.status === 403;
  // Only one tree: it opens straight away.
  useEffect(() => {
    if (!auto.current && list.data) {
      auto.current = true;
      if (list.data.trees.length === 1) setOpen(list.data.trees[0].id);
    }
  }, [list.data]);

  if (open) return <TreeView id={open} me={me} onBack={() => setOpen(null)} />;

  const header = (
    <PageHeader title={tr("Family tree")} subtitle={tr("Your family's tree, with its photos and memories, for you or the whole family")} icon={<TreeDeciduous size={20} />}
      actions={!off && <>
        <Button icon={<Upload size={15} />} onClick={() => setImporting(true)}>{tr("Import (GEDCOM)")}</Button>
        {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={17} /></IconButton>}
        <Button variant="primary" icon={<Plus size={15} />} onClick={() => setCreating(true)}>{tr("New tree")}</Button>
      </>} />
  );

  if (off) {
    return (
      <div>
        {header}
        <Empty icon={<TreeDeciduous size={28} />} title={tr("The Family tree is turned off")} text={admin ? tr("Turn it on to let the accounts of the NAS build their family tree.") : tr("An administrator turned the Family tree off on this NAS.")}
          action={admin ? <Button variant="primary" onClick={() => setSettings(true)}>{tr("Settings")}</Button> : undefined} />
        {settings && <SettingsModal onClose={() => setSettings(false)} />}
      </div>
    );
  }

  const trees = list.data?.trees ?? [];
  return (
    <div>
      {header}
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !trees.length ? (
        <Empty icon={<TreeDeciduous size={28} />} title={tr("No family tree yet")} text={tr("Start a tree with yourself, then add your parents, grandparents and children. A tree made in another program can be imported as a GEDCOM file.")}
          action={<div className="flex flex-wrap justify-center gap-2">
            <Button variant="primary" icon={<Plus size={15} />} onClick={() => setCreating(true)}>{tr("Start a tree")}</Button>
            <Button icon={<Upload size={15} />} onClick={() => setImporting(true)}>{tr("Import (GEDCOM)")}</Button>
          </div>} />
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {trees.map((t) => (
            <button key={t.id} onClick={() => setOpen(t.id)} className="card block p-4 text-left transition hover:border-accent/50">
              <div className="flex items-center gap-2">
                <TreeDeciduous size={18} className="shrink-0 text-accent" />
                <span className="min-w-0 truncate text-[15px] font-semibold">{t.name}</span>
              </div>
              <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12.5px] text-muted">
                <span>{trn(t.people, "1 person", "{0} people", t.people)}</span>
                {!t.mine && <Badge tone="accent">{tr("By {0}", t.owner)}</Badge>}
                {!t.mine && !t.canEdit && <span className="inline-flex items-center gap-1"><Lock size={12} />{tr("Read only")}</span>}
                {t.mine && t.shared && <span className="inline-flex items-center gap-1"><Users size={12} />{tr("Shared")}</span>}
              </div>
              {t.rootName && <div className="mt-1 truncate text-[12.5px] text-muted">{tr("Opens on {0}", t.rootName)}</div>}
            </button>
          ))}
        </div>
      )}
      {creating && <NewTreeModal onClose={() => setCreating(false)} onDone={(id) => { setCreating(false); setOpen(id); }} />}
      {importing && <ImportModal onClose={() => setImporting(false)} onDone={(id) => { setImporting(false); setOpen(id); }} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}

/* ---------- Trees ---------- */

function NewTreeModal({ onClose, onDone }: { onClose: () => void; onDone: (id: string) => void }) {
  const [name, setName] = useState("");
  const create = useAction(() => api.post<FTTree>("/api/familytree/trees", { name }), { success: tr("Tree created"), onDone: (t) => onDone(t.id) });
  return (
    <Modal open onClose={onClose} title={tr("New tree")}
      footer={<>
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!name.trim()} loading={create.isPending} onClick={() => create.mutate()}>{tr("Create")}</Button>
      </>}>
      <Field label={tr("Name of the tree")} hint={tr("Only you can see it until you share it.")}>
        <Input autoFocus value={name} maxLength={200} placeholder={tr("e.g. The Martin family")} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && name.trim() && create.mutate()} />
      </Field>
    </Modal>
  );
}

/** Sends a GEDCOM file (raw body). */
async function uploadGedcom(f: File, name: string): Promise<{ tree: { id: string; name: string }; report: ImportReport }> {
  const res = await fetch(`/api/familytree/import${q({ name })}`, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as { tree: { id: string; name: string }; report: ImportReport };
}

function ImportModal({ onClose, onDone }: { onClose: () => void; onDone: (id: string) => void }) {
  const [file, setFile] = useState<File | null>(null);
  const [name, setName] = useState("");
  const [done, setDone] = useState<{ id: string; report: ImportReport } | null>(null);
  const send = useAction(() => uploadGedcom(file!, name.trim()), { onDone: (r) => setDone({ id: r.tree.id, report: r.report }) });
  const tooBig = !!file && file.size > MAX_IMPORT;
  if (done) {
    const r = done.report;
    return (
      <Modal open onClose={() => onDone(done.id)} title={tr("Tree imported")} footer={<Button variant="primary" onClick={() => onDone(done.id)}>{tr("Open the tree")}</Button>}>
        <p className="text-[14px]">{trn(r.people, "1 person", "{0} people", r.people)} · {trn(r.families, "1 family", "{0} families", r.families)}</p>
        {r.media > 0 && <p className="mt-2 text-[12.5px] text-muted">{trn(r.media, "1 photo or document of the file was left out: add the photos from Photos.", "{0} photos or documents of the file were left out: add the photos from Photos.", r.media)}</p>}
        {r.skipped > 0 && <p className="mt-2 text-[12.5px] text-muted">{trn(r.skipped, "1 detail the app does not keep (a source, an event other than birth, death and marriage…) was left out.", "{0} details the app does not keep (sources, events other than birth, death and marriage…) were left out.", r.skipped)}</p>}
        <p className="mt-2 text-[12.5px] text-muted">{tr("The new tree is private: share it when you are ready.")}</p>
      </Modal>
    );
  }
  return (
    <Modal open onClose={onClose} title={tr("Import a tree (GEDCOM)")}
      footer={<>
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!file || tooBig || !name.trim()} loading={send.isPending} onClick={() => send.mutate()}>{tr("Import")}</Button>
      </>}>
      <div className="space-y-4">
        <p className="text-[13px] text-muted">{tr("Every genealogy program and website (Geneanet, Heredis, Ancestry, MyHeritage, Gramps…) can save a tree as a GEDCOM file (.ged). It becomes a new tree here: people, dates, places, notes and families.")}</p>
        <Field label={tr("File")}>
          <input type="file" accept=".ged,.gedcom,text/plain" className="input w-full" onChange={(e) => {
            const f = e.target.files?.[0] ?? null;
            setFile(f);
            if (f && !name) setName(nameOfFile(f.name));
          }} />
        </Field>
        {tooBig && <p className="text-[12.5px] text-danger">{tr("This file is too big (16 MB at most).")}</p>}
        <Field label={tr("Name of the tree")}><Input value={name} maxLength={200} onChange={(e) => setName(e.target.value)} /></Field>
      </div>
    </Modal>
  );
}

/* ---------- A tree ---------- */

/** What the person editor is doing: a new person (linked to "to" as "as"), or a change. */
interface Editing { person?: FTPerson; to?: string; as?: Relation; family?: string; title: string }

function TreeView({ id, me, onBack }: { id: string; me: Me; onBack: () => void }) {
  const admin = me.role === "admin";
  const { confirm } = useUI();
  const t = useQuery({ queryKey: ["familytree-tree", id], queryFn: () => api.get<FTTree>(`/api/familytree/trees/${id}`) });
  const [view, setView] = useState<"tree" | "chart" | "people">("tree");
  const [focus, setFocus] = useState("");
  const [sheet, setSheet] = useState<string | null>(null);
  const [editing, setEditing] = useState<Editing | null>(null);
  const [linking, setLinking] = useState<{ pid: string; as: Relation } | null>(null);
  const [sharing, setSharing] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [settings, setSettings] = useState(false);
  const tree = t.data;
  const ix = useMemo(() => (tree ? indexTree(tree) : null), [tree]);
  const base = `/api/familytree/trees/${id}`;
  const del = useAction(() => api.del(base), { success: tr("Tree deleted"), onDone: onBack });

  if (t.isLoading) return <Spinner />;
  if (t.error || !tree || !ix) return <div><BackBar onBack={onBack} /><ErrorBox error={t.error} /></div>;

  const current = ix.people.get(focus) ?? ix.people.get(tree.root) ?? tree.people[0];
  const add = (to?: string, as?: Relation, family?: string) => {
    const who = to ? fullName(ix.people.get(to)!) : "";
    const title = !as ? tr("Add a person") : as === "parent" ? tr("Add a parent of {0}", who) : as === "child" ? tr("Add a child of {0}", who) : tr("Add a partner of {0}", who);
    setEditing({ to, as, family, title });
  };
  const remove = async () => {
    if (await confirm({ title: tr("Delete this tree?"), text: tr("\"{0}\" and all its people are deleted for everyone it is shared with. Photos stay in Photos and memories in the Journal. This cannot be undone.", tree.name), confirm: tr("Delete"), danger: true })) del.mutate();
  };

  return (
    <div>
      <BackBar onBack={onBack} />
      <PageHeader title={tree.name}
        subtitle={[trn(tree.people.length, "1 person", "{0} people", tree.people.length), !tree.mine ? tr("By {0}", tree.owner) : "", !tree.canEdit ? tr("Read only") : ""].filter(Boolean).join(" · ")}
        icon={<TreeDeciduous size={20} />}
        actions={<>
          <Button icon={<Download size={15} />} onClick={() => setExporting(true)}>{tr("Export")}</Button>
          {tree.mine && <Button icon={<Share2 size={15} />} onClick={() => setSharing(true)}>{tree.shared ? tr("Shared") : tr("Share")}</Button>}
          {tree.canEdit && <IconButton title={tr("Rename")} onClick={() => setRenaming(true)}><Pencil size={16} /></IconButton>}
          {tree.mine && <IconButton title={tr("Delete the tree")} onClick={remove}><Trash2 size={16} /></IconButton>}
          {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={17} /></IconButton>}
          {tree.canEdit && <Button variant="primary" icon={<UserPlus size={15} />} onClick={() => add()}>{tr("Add a person")}</Button>}
        </>} />
      {!current ? (
        <Empty icon={<TreeDeciduous size={28} />} title={tr("This tree is empty")} text={tree.canEdit ? tr("Start with yourself (or the youngest person you know), then add the parents one generation after another.") : tr("Nobody has been added yet.")}
          action={tree.canEdit ? <Button variant="primary" icon={<UserPlus size={15} />} onClick={() => add()}>{tr("Add the first person")}</Button> : undefined} />
      ) : <>
        <Tabs value={view} onChange={setView} tabs={[
          { id: "tree", label: <span className="inline-flex items-center gap-1.5"><Network size={14} />{tr("Tree")}</span> },
          { id: "chart", label: <span className="inline-flex items-center gap-1.5"><GitFork size={14} />{tr("Generations")}</span> },
          { id: "people", label: <span className="inline-flex items-center gap-1.5"><List size={14} />{tr("Everyone")}</span> },
        ]} />
        {view === "tree" && <FocusView tree={tree} ix={ix} person={current} onFocus={setFocus} onOpen={setSheet} onAdd={add} />}
        {view === "chart" && <ChartView tree={tree} root={current.id} onOpen={setSheet} onFocus={setFocus} />}
        {view === "people" && <PeopleList tree={tree} ix={ix} onOpen={setSheet} />}
      </>}

      {sheet && ix.people.get(sheet) && (
        <PersonSheet tree={tree} ix={ix} person={ix.people.get(sheet)!} onClose={() => setSheet(null)}
          onFocus={(p) => { setFocus(p); setSheet(null); if (view === "people") setView("tree"); }} onOpen={setSheet}
          onEdit={(p) => setEditing({ person: p, title: tr("Edit {0}", fullName(p)) })} onAdd={add} onLink={(pid, as) => setLinking({ pid, as })} />
      )}
      {editing && <PersonEditor tree={tree} editing={editing} onClose={() => setEditing(null)} onSaved={(pid) => { const linked = !!editing.to; setEditing(null); if (pid && !linked) setFocus(pid); }} />}
      {linking && <LinkModal tree={tree} ix={ix} pid={linking.pid} as={linking.as} onClose={() => setLinking(null)} />}
      {sharing && tree.mine && <ShareModal tree={tree} onClose={() => setSharing(false)} />}
      {renaming && <RenameModal tree={tree} onClose={() => setRenaming(false)} />}
      {exporting && <ExportModal tree={tree} onClose={() => setExporting(false)} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}

function BackBar({ onBack }: { onBack: () => void }) {
  return <button onClick={onBack} className="mb-2 inline-flex items-center gap-1.5 text-[13px] text-muted hover:text-fg"><ArrowLeft size={15} />{tr("All the trees")}</button>;
}

/* ---------- The tree around one person ---------- */

function Avatar({ tree, p, size }: { tree: FTTree; p: FTPerson; size: number }) {
  const tone = p.sex === "M" ? "bg-sky-500/15 text-sky-600 dark:text-sky-300" : p.sex === "F" ? "bg-rose-500/15 text-rose-600 dark:text-rose-300" : "bg-panel-2 text-muted";
  return p.photos.length ? (
    <img src={photoURL(tree.id, p.id, p.photos[0])} alt="" loading="lazy" className="shrink-0 rounded-full bg-panel-2 object-cover" style={{ width: size, height: size }} />
  ) : (
    <span className={cx("flex shrink-0 items-center justify-center rounded-full font-semibold", tone)} style={{ width: size, height: size, fontSize: size * 0.36 }}>{initials(p)}</span>
  );
}

function PersonCard({ tree, p, onClick, big, note }: { tree: FTTree; p: FTPerson; onClick: () => void; big?: boolean; note?: string }) {
  return (
    <button onClick={onClick} className={cx("card flex items-center gap-2.5 text-left transition hover:border-accent/50", big ? "w-full max-w-sm p-3 ring-2 ring-accent/40" : "w-full p-2 sm:w-52")}>
      <Avatar tree={tree} p={p} size={big ? 56 : 38} />
      <span className="min-w-0">
        <span className={cx("block truncate font-semibold", big ? "text-[16px]" : "text-[13.5px]")}>{fullName(p)}</span>
        <span className="block truncate text-[12px] text-muted">{[lifeSpan(p), note].filter(Boolean).join(" · ") || " "}</span>
      </span>
    </button>
  );
}

function AddCard({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button onClick={onClick} className="flex w-full items-center justify-center gap-1.5 rounded-xl border border-dashed border-line p-2 text-[12.5px] text-muted transition hover:border-accent hover:text-accent sm:w-52" style={{ minHeight: 56 }}>
      <Plus size={14} />{label}
    </button>
  );
}

const Row = ({ label, children }: { label?: string; children: React.ReactNode }) => (
  <div className="flex flex-col items-center">
    {label && <div className="mb-1.5 text-[11.5px] font-medium tracking-wide text-muted uppercase">{label}</div>}
    <div className="flex w-full flex-wrap justify-center gap-2">{children}</div>
  </div>
);
const Connector = () => <div className="mx-auto my-2 h-5 w-px bg-line" aria-hidden />;

function FocusView({ tree, ix, person, onFocus, onOpen, onAdd }: {
  tree: FTTree; ix: TreeIndex; person: FTPerson; onFocus: (id: string) => void; onOpen: (id: string) => void; onAdd: (to: string, as: Relation, family?: string) => void;
}) {
  const r = relativesOf(ix, person.id);
  const edit = tree.canEdit;
  const gps = r.grandparents.some((g) => g.length);
  return (
    <div className="pb-6">
      {gps && <>
        <Row label={tr("Grandparents")}>
          {r.grandparents.map((g, i) => g.length > 0 && (
            <div key={i} className="flex w-full flex-wrap justify-center gap-2 rounded-xl bg-panel-2/50 p-1.5 sm:w-auto">
              {g.map((p) => <PersonCard key={p.id} tree={tree} p={p} onClick={() => onFocus(p.id)} />)}
            </div>
          ))}
        </Row>
        <Connector />
      </>}
      {(r.parents.length > 0 || edit) && <>
        <Row label={tr("Parents")}>
          {r.parents.map((p) => <PersonCard key={p.id} tree={tree} p={p} onClick={() => onFocus(p.id)} />)}
          {edit && r.parents.length < 2 && <AddCard label={tr("Add a parent")} onClick={() => onAdd(person.id, "parent")} />}
        </Row>
        <Connector />
      </>}
      <div className="flex flex-col items-center gap-2">
        <PersonCard tree={tree} p={person} big onClick={() => onOpen(person.id)} />
        <button onClick={() => onOpen(person.id)} className="text-[12.5px] text-accent hover:underline">{tr("See the details")}</button>
      </div>
      {(r.unions.length > 0 || edit) && <Connector />}
      <div className="space-y-4">
        {r.unions.map((u) => (
          <div key={u.family.id} className="rounded-xl border border-line p-3">
            <Row label={u.partner ? (u.family.divorced ? tr("Former partner") : tr("Partner")) : tr("Other parent unknown")}>
              {u.partner && <PersonCard tree={tree} p={u.partner} note={dateText(u.family.married?.date) ? `⚭ ${dateText(u.family.married?.date)}` : undefined} onClick={() => onFocus(u.partner!.id)} />}
            </Row>
            {(u.children.length > 0 || edit) && <div className="mt-3">
              <Row label={tr("Children")}>
                {u.children.map((c) => <PersonCard key={c.id} tree={tree} p={c} onClick={() => onFocus(c.id)} />)}
                {edit && <AddCard label={tr("Add a child")} onClick={() => onAdd(person.id, "child", u.family.id)} />}
              </Row>
            </div>}
          </div>
        ))}
        {edit && (
          <div className="flex flex-wrap justify-center gap-2">
            <AddCard label={tr("Add a partner")} onClick={() => onAdd(person.id, "partner")} />
            {r.unions.length === 0 && <AddCard label={tr("Add a child")} onClick={() => onAdd(person.id, "child")} />}
          </div>
        )}
      </div>
      {r.siblings.length > 0 && <div className="mt-6">
        <Row label={tr("Brothers and sisters")}>
          {r.siblings.map((s) => <PersonCard key={s.person.id} tree={tree} p={s.person} note={s.half ? tr("half") : undefined} onClick={() => onFocus(s.person.id)} />)}
        </Row>
      </div>}
      {tree.root !== person.id && (
        <div className="mt-6 text-center">
          <button className="inline-flex items-center gap-1.5 text-[12.5px] text-muted hover:text-fg" onClick={() => onFocus(tree.root)}><Home size={14} />{tr("Back to {0}", fullName(ix.people.get(tree.root) ?? person))}</button>
        </div>
      )}
    </div>
  );
}

function PeopleList({ tree, ix, onOpen }: { tree: FTTree; ix: TreeIndex; onOpen: (id: string) => void }) {
  const [search, setSearch] = useState("");
  const [limit, setLimit] = useState(200);
  const found = useMemo(() => searchPeople(tree.people, search), [tree.people, search]);
  const gens = useMemo(() => (tree.root ? generationsAbove(ix, tree.root) + 1 : 0), [ix, tree.root]);
  return (
    <div>
      <div className="mb-3 flex flex-wrap items-center gap-3">
        <div className="relative min-w-[200px] flex-1">
          <Search size={15} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
          <Input className="pl-9" placeholder={tr("Search a name, a place, a year")} aria-label={tr("Search the tree")} value={search} onChange={(e) => { setSearch(e.target.value); setLimit(200); }} />
        </div>
        {gens > 1 && <span className="text-[12.5px] text-muted">{trn(gens, "1 generation", "{0} generations", gens)}</span>}
      </div>
      {!found.length ? <Empty icon={<Search size={24} />} title={tr("Nobody found")} /> : (
        <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
          {found.slice(0, limit).map((p) => (
            <button key={p.id} onClick={() => onOpen(p.id)} className="card flex items-center gap-2.5 p-2 text-left transition hover:border-accent/50">
              <Avatar tree={tree} p={p} size={36} />
              <span className="min-w-0">
                <span className="block truncate text-[13.5px] font-semibold">{p.surname ? <><span className="uppercase">{p.surname}</span> {p.given}</> : p.given || "?"}</span>
                <span className="block truncate text-[12px] text-muted">{[lifeSpan(p), p.birth?.place].filter(Boolean).join(" · ") || " "}</span>
              </span>
            </button>
          ))}
        </div>
      )}
      {found.length > limit && <div className="mt-3 text-center"><Button onClick={() => setLimit((l) => l + 400)}>{tr("Show more")}</Button></div>}
    </div>
  );
}

/* ---------- One person ---------- */

function PersonSheet({ tree, ix, person: p, onClose, onFocus, onOpen, onEdit, onAdd, onLink }: {
  tree: FTTree; ix: TreeIndex; person: FTPerson; onClose: () => void; onFocus: (id: string) => void; onOpen: (id: string) => void;
  onEdit: (p: FTPerson) => void; onAdd: (to: string, as: Relation, family?: string) => void; onLink: (pid: string, as: Relation) => void;
}) {
  const { confirm } = useUI();
  const [photo, setPhoto] = useState<string | null>(null);
  const [memory, setMemory] = useState<string | null>(null);
  const r = relativesOf(ix, p.id);
  const base = `/api/familytree/trees/${tree.id}`;
  const edit = tree.canEdit;
  const del = useAction(() => api.del(`${base}/people/${p.id}`), { success: tr("Person removed"), onDone: onClose });
  const unlink = useAction((x: { as: Relation; other: string }) => api.del(`${base}/people/${p.id}/links${q({ as: x.as, other: x.other })}`), { success: tr("Link removed") });
  const setRoot = useAction(() => api.put(base, { name: tree.name, root: p.id }), { success: tr("The tree now opens on {0}", fullName(p)) });
  const remove = async () => {
    if (await confirm({ title: tr("Remove {0} from the tree?", fullName(p)), text: tr("Their links to the family go too. Photos stay in Photos and memories in the Journal."), confirm: tr("Remove"), danger: true })) del.mutate();
  };
  const unlinkAsk = async (as: Relation, other: FTPerson) => {
    if (await confirm({ title: tr("Remove this link?"), text: tr("{0} and {1} stay in the tree, without this link.", fullName(p), fullName(other)), confirm: tr("Remove the link") })) unlink.mutate({ as, other: other.id });
  };
  const relative = (x: FTPerson, as: Relation, note?: string) => (
    <div key={x.id + as} className="flex items-center gap-1">
      <button onClick={() => onOpen(x.id)} className="flex min-w-0 flex-1 items-center gap-2 rounded-lg p-1 text-left hover:bg-panel-2">
        <Avatar tree={tree} p={x} size={28} />
        <span className="min-w-0 truncate text-[13px]">{fullName(x)} <span className="text-muted">{[lifeSpan(x), note].filter(Boolean).join(" · ")}</span></span>
      </button>
      {edit && <IconButton title={tr("Remove the link")} onClick={() => unlinkAsk(as, x)}><Unlink size={14} /></IconButton>}
    </div>
  );
  const birth = eventLine("birth", p.birth), death = eventLine("death", p.death);
  return (
    <Modal open onClose={onClose} wide title={fullName(p)}
      footer={<>
        <Button icon={<Network size={15} />} onClick={() => onFocus(p.id)}>{tr("Show in the tree")}</Button>
        {edit && <Button variant="primary" icon={<Pencil size={15} />} onClick={() => onEdit(p)}>{tr("Edit")}</Button>}
      </>}>
      <div className="flex flex-wrap items-center gap-4">
        <Avatar tree={tree} p={p} size={72} />
        <div className="min-w-0 space-y-0.5 text-[13.5px]">
          {p.sex && <div className="text-muted">{p.sex === "M" ? tr("Man") : tr("Woman")}</div>}
          {birth && <div>{birth}</div>}
          {death ? <div>{death}</div> : isDeceased(p) && <div>{tr("Deceased")}</div>}
          {!birth && !death && !isDeceased(p) && <div className="text-muted">{tr("No dates yet")}</div>}
        </div>
      </div>
      {p.notes && <div className="mt-4 rounded-lg bg-panel-2 p-3 text-[13.5px] leading-relaxed break-words whitespace-pre-wrap">{p.notes}</div>}

      {p.photos.length > 0 && <div className="mt-4">
        <div className="mb-1.5 text-[12.5px] font-medium text-muted">{tr("Photos")}</div>
        <div className="grid grid-cols-[repeat(auto-fill,minmax(96px,1fr))] gap-2">
          {p.photos.map((ph) => (
            <button key={ph} onClick={() => setPhoto(ph)} className="aspect-square overflow-hidden rounded-lg bg-panel-2" aria-label={tr("Open the photo")}>
              <img src={photoURL(tree.id, p.id, ph)} alt="" loading="lazy" className="h-full w-full object-cover" />
            </button>
          ))}
        </div>
      </div>}
      {!!p.missing && <p className="mt-2 text-[12px] text-muted">{trn(p.missing, "1 photo can no longer be opened (moved, deleted or its folder closed).", "{0} photos can no longer be opened (moved, deleted or their folder closed).", p.missing)}</p>}

      {p.memories.length > 0 && <div className="mt-4">
        <div className="mb-1.5 text-[12.5px] font-medium text-muted">{tr("Memories in the Journal")}</div>
        <div className="space-y-1">
          {p.memories.map((m) => (
            <button key={m.id} onClick={() => setMemory(m.id)} className="flex w-full items-center gap-2 rounded-lg p-1.5 text-left text-[13px] hover:bg-panel-2">
              <BookHeart size={15} className="shrink-0 text-accent" />
              <span className="min-w-0 truncate">{m.title || tr("A memory")}</span>
              <span className="ml-auto shrink-0 text-[12px] text-muted">{formatDay(m.day, locale, false)}</span>
            </button>
          ))}
        </div>
      </div>}

      <div className="mt-4 grid gap-4 sm:grid-cols-2">
        <div>
          <div className="mb-1 text-[12.5px] font-medium text-muted">{tr("Parents")}</div>
          {r.parents.map((x) => relative(x, "parent"))}
          {edit && r.parents.length < 2 && <div className="flex flex-wrap gap-1.5 pt-1">
            <Button size="sm" icon={<Plus size={13} />} onClick={() => onAdd(p.id, "parent")}>{tr("New")}</Button>
            <Button size="sm" icon={<Link2 size={13} />} onClick={() => onLink(p.id, "parent")}>{tr("Already in the tree")}</Button>
          </div>}
          {!edit && !r.parents.length && <div className="text-[12.5px] text-muted">{tr("Unknown")}</div>}
        </div>
        <div>
          <div className="mb-1 text-[12.5px] font-medium text-muted">{tr("Partners")}</div>
          {r.unions.filter((u) => u.partner).map((u) => relative(u.partner!, "partner", u.family.married?.date ? `⚭ ${dateText(u.family.married.date)}` : undefined))}
          {edit && <div className="flex flex-wrap gap-1.5 pt-1">
            <Button size="sm" icon={<Plus size={13} />} onClick={() => onAdd(p.id, "partner")}>{tr("New")}</Button>
            <Button size="sm" icon={<Link2 size={13} />} onClick={() => onLink(p.id, "partner")}>{tr("Already in the tree")}</Button>
          </div>}
          {edit && r.unions.some((u) => u.partner) && <MarriageEditor tree={tree} unions={r.unions.filter((u) => u.partner)} />}
        </div>
        <div className="sm:col-span-2">
          <div className="mb-1 text-[12.5px] font-medium text-muted">{tr("Children")}</div>
          {r.unions.flatMap((u) => u.children.map((c) => relative(c, "child")))}
          {edit && <div className="flex flex-wrap gap-1.5 pt-1">
            <Button size="sm" icon={<Plus size={13} />} onClick={() => onAdd(p.id, "child", r.unions.length === 1 ? r.unions[0].family.id : undefined)}>{tr("New")}</Button>
            <Button size="sm" icon={<Link2 size={13} />} onClick={() => onLink(p.id, "child")}>{tr("Already in the tree")}</Button>
          </div>}
        </div>
      </div>

      {edit && <div className="mt-5 flex flex-wrap gap-2 border-t border-line pt-3">
        {tree.root !== p.id && <Button size="sm" icon={<Home size={13} />} loading={setRoot.isPending} onClick={() => setRoot.mutate()}>{tr("Open the tree on this person")}</Button>}
        <Button size="sm" variant="danger" icon={<Trash2 size={13} />} loading={del.isPending} onClick={remove}>{tr("Remove from the tree")}</Button>
      </div>}

      {photo && (
        <div className="fixed inset-0 z-[9600] flex items-center justify-center bg-black/90" onClick={() => setPhoto(null)}>
          <img src={photoURL(tree.id, p.id, photo, "l")} alt="" className="max-h-[92vh] max-w-[94vw] object-contain" />
          <button className="absolute top-3 right-3 rounded-full bg-black/50 p-2 text-white" aria-label={tr("Close")} onClick={() => setPhoto(null)}><X size={20} /></button>
        </div>
      )}
      {memory && <MemoryModal id={memory} onClose={() => setMemory(null)} />}
    </Modal>
  );
}

/** The marriage date and place of the couples of a person, and divorce. */
function MarriageEditor({ tree, unions }: { tree: FTTree; unions: { family: { id: string; married?: FTEvent; divorced?: boolean; children: string[] }; partner?: FTPerson }[] }) {
  const [open, setOpen] = useState<string | null>(null);
  const u = unions.find((x) => x.family.id === open);
  const [ev, setEv] = useState<FTEvent>({});
  const [div, setDiv] = useState(false);
  const save = useAction(() => api.put(`/api/familytree/trees/${tree.id}/families/${open}`, { married: ev, divorced: div, children: u?.family.children }), { success: tr("Saved"), onDone: () => setOpen(null) });
  return <>
    <div className="pt-1">
      {unions.map((x) => (
        <button key={x.family.id} className="mr-3 text-[12px] text-accent hover:underline" onClick={() => { setEv({ date: { ...x.family.married?.date }, place: x.family.married?.place ?? "" }); setDiv(!!x.family.divorced); setOpen(x.family.id); }}>
          <Heart size={11} className="mr-1 inline" />{tr("Marriage with {0}", fullName(x.partner!))}
        </button>
      ))}
    </div>
    {u && (
      <Modal open onClose={() => setOpen(null)} title={tr("Marriage with {0}", fullName(u.partner!))}
        footer={<>
          <Button onClick={() => setOpen(null)}>{tr("Cancel")}</Button>
          <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
        </>}>
        <div className="space-y-4">
          <EventFields label={tr("Marriage")} value={ev} onChange={setEv} />
          <Checkbox checked={div} onChange={setDiv} label={tr("Divorced or separated")} />
        </div>
      </Modal>
    )}
  </>;
}

/** A memory of the Journal, read through the Journal (its own access rules). */
function MemoryModal({ id, onClose }: { id: string; onClose: () => void }) {
  const e = useQuery({ queryKey: ["journal-entry", id], queryFn: () => api.get<JournalEntry>(`/api/journal/entries/${id}`) });
  const d = e.data;
  return (
    <Modal open onClose={onClose} wide title={d ? (d.title || formatDay(d.day, locale)) : tr("A memory")}>
      {e.isLoading ? <Spinner /> : e.error ? <ErrorBox error={e.error} /> : d && <>
        <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12.5px] text-muted">
          <span className="font-medium text-fg">{formatDay(d.day, locale)}</span>
          {d.place.name && <span className="inline-flex items-center gap-1"><MapPin size={13} />{d.place.name}</span>}
          {!d.mine && <span>{tr("By {0}", d.owner)}</span>}
        </div>
        {d.text && <div className="text-[14px] leading-relaxed break-words whitespace-pre-wrap">{d.text}</div>}
        {d.photos.length > 0 && (
          <div className="mt-4 grid grid-cols-[repeat(auto-fill,minmax(110px,1fr))] gap-2">
            {d.photos.map((p) => <img key={p.path} src={journalPhotoURL(d.id, p.path)} alt="" loading="lazy" className="aspect-square w-full rounded-lg bg-panel-2 object-cover" />)}
          </div>
        )}
      </>}
    </Modal>
  );
}

/* ---------- Editor ---------- */

const MONTHS = () => Array.from({ length: 12 }, (_, i) => new Intl.DateTimeFormat(locale, { month: "long", timeZone: "UTC" }).format(new Date(Date.UTC(2000, i, 1, 12))));

function DateFields({ value, onChange }: { value: FTDate; onChange: (d: FTDate) => void }) {
  const num = (s: string) => (s === "" ? undefined : Math.max(0, Math.min(9999, Math.trunc(Number(s)) || 0)) || undefined);
  const months = useMemo(MONTHS, []);
  return (
    <div className="space-y-1.5">
      <div className="flex flex-wrap gap-1.5">
        <Select aria-label={tr("Precision")} className="w-auto" value={value.q ?? ""} onChange={(e) => onChange({ ...value, q: e.target.value as Qualifier })}>
          <option value="">{tr("On")}</option>
          <option value="about">{tr("About")}</option>
          <option value="before">{tr("Before")}</option>
          <option value="after">{tr("After")}</option>
        </Select>
        <Input aria-label={tr("Day")} className="w-16" inputMode="numeric" placeholder={tr("Day")} value={value.d ?? ""} onChange={(e) => onChange({ ...value, d: num(e.target.value) })} />
        <Select aria-label={tr("Month")} className="w-auto" value={value.m ?? 0} onChange={(e) => onChange({ ...value, m: Number(e.target.value) || undefined })}>
          <option value={0}>{tr("Month")}</option>
          {months.map((m, i) => <option key={i} value={i + 1}>{m}</option>)}
        </Select>
        <Input aria-label={tr("Year")} className="w-20" inputMode="numeric" placeholder={tr("Year")} value={value.y ?? ""} onChange={(e) => onChange({ ...value, y: num(e.target.value), text: undefined })} />
      </div>
      {!value.y && !!value.text && <p className="text-[12px] text-muted">{tr("Written as: {0}", value.text)}</p>}
    </div>
  );
}

function EventFields({ label, value, onChange, children }: { label: string; value: FTEvent; onChange: (e: FTEvent) => void; children?: React.ReactNode }) {
  return (
    <fieldset className="rounded-lg border border-line p-3">
      <legend className="px-1 text-[12.5px] font-medium text-muted">{label}</legend>
      {children}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("Date")}><DateFields value={value.date ?? {}} onChange={(date) => onChange({ ...value, date })} /></Field>
        <Field label={tr("Place")}>
          <div className="relative">
            <MapPin size={15} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
            <Input className="pl-9" value={value.place ?? ""} maxLength={200} placeholder={tr("e.g. Lyon, France")} onChange={(e) => onChange({ ...value, place: e.target.value })} />
          </div>
        </Field>
      </div>
    </fieldset>
  );
}

/** Dates are sent whole (an empty one clears it). */
const cleanEvent = (e: FTEvent): FTEvent => ({ place: e.place ?? "", date: { q: e.date?.q ?? "", y: e.date?.y ?? 0, m: e.date?.m ?? 0, d: e.date?.d ?? 0, text: e.date?.text ?? "" } });

function PersonEditor({ tree, editing, onClose, onSaved }: { tree: FTTree; editing: Editing; onClose: () => void; onSaved: (pid?: string) => void }) {
  const [f, setF] = useState<PersonInput>(() => (editing.person ? inputOf(editing.person) : { ...emptyInput(), surname: editing.as === "child" || editing.as === "parent" ? surnameHint(tree, editing) : "" }));
  const [picking, setPicking] = useState(false);
  const [memories, setMemories] = useState<FTMemory[]>(editing.person?.memories ?? []);
  const [pickMem, setPickMem] = useState(false);
  const known = useMemo(() => new Set(editing.person?.photos ?? []), [editing.person]);
  const base = `/api/familytree/trees/${tree.id}`;
  const body = () => ({ ...f, birth: cleanEvent(f.birth), death: cleanEvent(f.death), journal: memories.map((m) => m.id) });
  const save = useAction(
    () => (editing.person
      ? api.put(`${base}/people/${editing.person.id}`, body()).then(() => undefined)
      : api.post<{ person: string }>(`${base}/people`, { ...body(), to: editing.to, as: editing.as, family: editing.family }).then((r) => r.person)),
    { success: editing.person ? tr("Saved") : tr("Person added"), onDone: (pid) => onSaved(pid ?? undefined) },
  );
  const thumb = (p: string) => (known.has(p) && editing.person ? photoURL(tree.id, editing.person.id, p) : myPhotoURL(p));

  if (picking) return <PhotoPicker selected={f.photos} onCancel={() => setPicking(false)} onDone={(photos) => { setF({ ...f, photos }); setPicking(false); }} />;
  if (pickMem) return <MemoryPicker selected={memories} onCancel={() => setPickMem(false)} onDone={(m) => { setMemories(m); setPickMem(false); }} />;

  return (
    <Modal open onClose={onClose} wide title={editing.title}
      footer={<>
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!f.given.trim() && !f.surname.trim()} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
      </>}>
      <div className="space-y-4">
        <div className="grid gap-3 sm:grid-cols-[1fr_1fr_150px]">
          <Field label={tr("First names")}><Input autoFocus value={f.given} maxLength={120} onChange={(e) => setF({ ...f, given: e.target.value })} /></Field>
          <Field label={tr("Surname")} hint={tr("The birth name.")}><Input value={f.surname} maxLength={120} onChange={(e) => setF({ ...f, surname: e.target.value })} /></Field>
          <Field label={tr("Sex")}>
            <Select value={f.sex} onChange={(e) => setF({ ...f, sex: e.target.value as PersonInput["sex"] })}>
              <option value="">{tr("Not given")}</option>
              <option value="F">{tr("Woman")}</option>
              <option value="M">{tr("Man")}</option>
            </Select>
          </Field>
        </div>
        <EventFields label={tr("Birth")} value={f.birth} onChange={(birth) => setF({ ...f, birth })} />
        <EventFields label={tr("Death")} value={f.death} onChange={(death) => setF({ ...f, death })}>
          <div className="mb-2"><Checkbox checked={f.dead || !!f.death.date?.y || !!f.death.place} onChange={(dead) => setF({ ...f, dead })} label={tr("Deceased")} /></div>
        </EventFields>
        <Field label={tr("Notes")} hint={tr("A job, a story, where they lived… Shown as plain text.")}>
          <textarea className="input min-h-[100px] w-full" value={f.notes} maxLength={20000} onChange={(e) => setF({ ...f, notes: e.target.value })} />
        </Field>
        <div>
          <div className="mb-1.5 flex items-center justify-between gap-2">
            <span className="text-[12.5px] font-medium text-muted">{trn(f.photos.length, "1 photo", "{0} photos", f.photos.length)}</span>
            <Button size="sm" icon={<ImagePlus size={14} />} onClick={() => setPicking(true)}>{tr("Choose in Photos")}</Button>
          </div>
          {f.photos.length > 0 && (
            <div className="flex flex-wrap gap-2">
              {f.photos.map((p, i) => (
                <div key={p} className="relative h-20 w-20 overflow-hidden rounded-lg bg-panel-2">
                  <img src={thumb(p)} alt="" loading="lazy" className="h-full w-full object-cover" />
                  {i === 0 && <span className="absolute right-0 bottom-0 left-0 bg-black/55 px-1 text-center text-[10.5px] text-white">{tr("Portrait")}</span>}
                  <button className="absolute top-1 right-1 rounded-full bg-black/60 p-0.5 text-white" aria-label={tr("Remove")} onClick={() => setF({ ...f, photos: f.photos.filter((x) => x !== p) })}><X size={13} /></button>
                </div>
              ))}
            </div>
          )}
          {!!editing.person?.missing && <p className="mt-2 text-[12px] text-muted">{trn(editing.person.missing, "1 photo can no longer be opened: it will be taken out when you save.", "{0} photos can no longer be opened: they will be taken out when you save.", editing.person.missing)}</p>}
        </div>
        <div>
          <div className="mb-1.5 flex items-center justify-between gap-2">
            <span className="text-[12.5px] font-medium text-muted">{tr("Memories in the Journal")}</span>
            <Button size="sm" icon={<BookHeart size={14} />} onClick={() => setPickMem(true)}>{tr("Link memories")}</Button>
          </div>
          {memories.map((m) => (
            <div key={m.id} className="flex items-center gap-2 py-0.5 text-[13px]">
              <BookHeart size={14} className="shrink-0 text-accent" />
              <span className="min-w-0 truncate">{m.title || tr("A memory")}</span>
              <span className="text-[12px] text-muted">{formatDay(m.day, locale, false)}</span>
              <IconButton title={tr("Remove")} onClick={() => setMemories(memories.filter((x) => x.id !== m.id))}><X size={13} /></IconButton>
            </div>
          ))}
        </div>
      </div>
    </Modal>
  );
}

/** A child or a parent usually shares the surname of the person it is added to. */
function surnameHint(tree: FTTree, e: Editing): string {
  const to = tree.people.find((p) => p.id === e.to);
  if (!to) return "";
  if (e.as === "child") return to.sex === "F" ? "" : to.surname;
  return "";
}

/** Photos of the caller's Photos. */
function PhotoPicker({ selected, onDone, onCancel }: { selected: string[]; onDone: (paths: string[]) => void; onCancel: () => void }) {
  const [sel, setSel] = useState<string[]>(selected);
  const [search, setSearch] = useState("");
  const [limit, setLimit] = useState(120);
  const list = useQuery({
    queryKey: ["familytree-pick", search, limit],
    queryFn: () => api.get<{ total: number; items: { path: string; video?: boolean; date?: number }[] }>(`/api/photos${q({ q: search.trim(), limit })}`),
    placeholderData: (prev) => prev,
  });
  const toggle = (p: string) => setSel((s) => (s.includes(p) ? s.filter((x) => x !== p) : s.length >= 50 ? s : [...s, p]));
  const items = (list.data?.items ?? []).filter((i) => !i.video);
  return (
    <Modal open onClose={onCancel} wide="xl" title={tr("Choose photos")}
      footer={<>
        <Button onClick={onCancel}>{tr("Back")}</Button>
        <Button variant="primary" onClick={() => onDone(sel)}>{trn(sel.length, "Keep 1 photo", "Keep {0} photos", sel.length)}</Button>
      </>}>
      <div className="relative mb-3">
        <Search size={15} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
        <Input className="pl-9" placeholder={tr("Search by folder or file name (e.g. 2025, Holidays)")} aria-label={tr("Search the photos")} value={search} onChange={(e) => { setSearch(e.target.value); setLimit(120); }} />
      </div>
      <p className="mb-2 text-[12px] text-muted">{tr("The first photo is the portrait. Everyone who reads the tree will see the photos you choose.")}</p>
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !items.length ? (
        <Empty icon={<ImagePlus size={26} />} title={tr("No photos")} text={tr("Only the photos of the folders you can open are shown.")} />
      ) : <>
        <div className="grid grid-cols-[repeat(auto-fill,minmax(100px,1fr))] gap-1.5">
          {items.map((p) => {
            const on = sel.includes(p.path);
            return (
              <button key={p.path} onClick={() => toggle(p.path)} aria-pressed={on} className={cx("relative aspect-square overflow-hidden rounded-lg bg-panel-2 outline-offset-2", on && "outline-3 outline-accent")}>
                <img src={myPhotoURL(p.path)} alt="" loading="lazy" className={cx("h-full w-full object-cover", on && "opacity-80")} />
                {on && <span className="absolute top-1 right-1 flex h-5 w-5 items-center justify-center rounded-full bg-accent text-[11px] font-bold text-white">{sel.indexOf(p.path) + 1}</span>}
              </button>
            );
          })}
        </div>
        {(list.data?.total ?? 0) > (list.data?.items.length ?? 0) && <div className="mt-3 text-center"><Button loading={list.isFetching} onClick={() => setLimit((l) => Math.min(l + 240, 1000))} disabled={limit >= 1000}>{tr("Show more")}</Button></div>}
      </>}
    </Modal>
  );
}

/** Memories of the Journal the caller may read. */
function MemoryPicker({ selected, onDone, onCancel }: { selected: FTMemory[]; onDone: (m: FTMemory[]) => void; onCancel: () => void }) {
  const [sel, setSel] = useState<FTMemory[]>(selected);
  const [search, setSearch] = useState("");
  const list = useQuery({
    queryKey: ["familytree-memories", search],
    queryFn: () => api.get<{ journal: boolean; memories: FTMemory[] }>(`/api/familytree/memories${q({ q: search.trim() })}`),
    placeholderData: (prev) => prev,
  });
  const toggle = (m: FTMemory) => setSel((s) => (s.some((x) => x.id === m.id) ? s.filter((x) => x.id !== m.id) : s.length >= 50 ? s : [...s, m]));
  return (
    <Modal open onClose={onCancel} title={tr("Link memories")}
      footer={<>
        <Button onClick={onCancel}>{tr("Back")}</Button>
        <Button variant="primary" onClick={() => onDone(sel)}>{tr("Done")}</Button>
      </>}>
      {list.data && !list.data.journal ? <Empty icon={<BookHeart size={26} />} title={tr("The Journal is turned off")} /> : <>
        <div className="relative mb-3">
          <Search size={15} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
          <Input className="pl-9" placeholder={tr("Search the memories")} aria-label={tr("Search the memories")} value={search} onChange={(e) => setSearch(e.target.value)} />
        </div>
        <p className="mb-2 text-[12px] text-muted">{tr("Each reader of the tree sees a memory only if the Journal lets them read it.")}</p>
        {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !list.data?.memories.length ? (
          <Empty icon={<BookHeart size={26} />} title={tr("No memories")} text={tr("Write memories in the Journal, then link them here.")} />
        ) : (
          <div className="max-h-[50vh] space-y-0.5 overflow-y-auto">
            {list.data.memories.map((m) => (
              <Checkbox key={m.id} checked={sel.some((x) => x.id === m.id)} onChange={() => toggle(m)} label={<span>{m.title || tr("A memory")} <span className="text-muted">· {formatDay(m.day, locale, false)}</span></span>} />
            ))}
          </div>
        )}
      </>}
    </Modal>
  );
}

/** Links someone already in the tree as a parent, a child or a partner. */
function LinkModal({ tree, ix, pid, as, onClose }: { tree: FTTree; ix: TreeIndex; pid: string; as: Relation; onClose: () => void }) {
  const [search, setSearch] = useState("");
  const [family, setFamily] = useState("");
  const me = ix.people.get(pid)!;
  const unions = ix.partnerIn.get(pid) ?? [];
  const found = useMemo(() => searchPeople(tree.people.filter((p) => p.id !== pid), search).slice(0, 50), [tree.people, pid, search]);
  const link = useAction((other: string) => api.post(`/api/familytree/trees/${tree.id}/people/${pid}/links`, { as, other, family: family || undefined }), { success: tr("Linked"), onDone: onClose });
  const title = as === "parent" ? tr("A parent of {0}", fullName(me)) : as === "child" ? tr("A child of {0}", fullName(me)) : tr("A partner of {0}", fullName(me));
  return (
    <Modal open onClose={onClose} title={title}>
      {as === "child" && unions.length > 1 && (
        <Field label={tr("Other parent")}>
          <Select value={family} onChange={(e) => setFamily(e.target.value)}>
            <option value="">{tr("Choose")}</option>
            {unions.map((u) => {
              const o = u.partners.find((x) => x !== pid);
              return <option key={u.id} value={u.id}>{o ? fullName(ix.people.get(o)!) : tr("Unknown")}</option>;
            })}
          </Select>
        </Field>
      )}
      <div className="relative my-3">
        <Search size={15} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
        <Input autoFocus className="pl-9" placeholder={tr("Search a name, a place, a year")} aria-label={tr("Search the tree")} value={search} onChange={(e) => setSearch(e.target.value)} />
      </div>
      <div className="max-h-[50vh] space-y-1 overflow-y-auto">
        {found.map((p) => (
          <button key={p.id} disabled={link.isPending || (as === "child" && unions.length > 1 && !family)} onClick={() => link.mutate(p.id)} className="flex w-full items-center gap-2 rounded-lg p-1.5 text-left hover:bg-panel-2 disabled:opacity-50">
            <Avatar tree={tree} p={p} size={30} />
            <span className="min-w-0 truncate text-[13px]">{fullName(p)} <span className="text-muted">{lifeSpan(p)}</span></span>
          </button>
        ))}
      </div>
    </Modal>
  );
}

/* ---------- Sharing, name, export, settings ---------- */

function ShareModal({ tree, onClose }: { tree: FTTree; onClose: () => void }) {
  const [v, setV] = useState({ users: [...(tree.share?.users ?? [])], groups: [...(tree.share?.groups ?? [])], edit: !!tree.share?.edit });
  const people = useQuery({ queryKey: ["familytree-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/familytree/people") });
  const save = useAction(() => api.put(`/api/familytree/trees/${tree.id}/share`, v), { success: tr("Saved"), onDone: onClose });
  const toggle = (k: "users" | "groups", n: string, on: boolean) => setV({ ...v, [k]: on ? [...v[k], n] : v[k].filter((x) => x !== n) });
  const nobody = people.data && !people.data.users.length && !people.data.groups.length;
  const shared = v.users.length + v.groups.length > 0;
  return (
    <Modal open onClose={onClose} title={tr("Share the tree")}
      footer={<>
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
      </>}>
      <p className="mb-3 text-[13px] text-muted">{shared ? tr("The people and groups ticked see the tree, its photos and the memories the Journal lets them read.") : tr("Private: only you can see this tree.")}</p>
      {people.isLoading ? <Spinner /> : nobody ? <p className="text-[12.5px] text-muted">{tr("There is no other account on this NAS yet.")}</p> : (
        <div className="grid gap-3 sm:grid-cols-2">
          {!!people.data?.groups.length && <div>
            <div className="mb-1 text-[12px] font-medium text-muted">{tr("Groups")}</div>
            {people.data.groups.map((g) => <Checkbox key={g} checked={v.groups.includes(g)} onChange={(on) => toggle("groups", g, on)} label={g === "users" ? tr("Everyone (all accounts)") : g} />)}
          </div>}
          {!!people.data?.users.length && <div>
            <div className="mb-1 text-[12px] font-medium text-muted">{tr("People")}</div>
            {people.data.users.map((u) => <Checkbox key={u} checked={v.users.includes(u)} onChange={(on) => toggle("users", u, on)} label={u} />)}
          </div>}
        </div>
      )}
      {shared && <div className="mt-4 rounded-lg border border-line p-3">
        <Switch checked={v.edit} onChange={(edit) => setV({ ...v, edit })} label={tr("They can add and change people")}
          hint={v.edit ? tr("Only you can share or delete the tree.") : tr("Read only: they look, you change.")} />
      </div>}
    </Modal>
  );
}

function RenameModal({ tree, onClose }: { tree: FTTree; onClose: () => void }) {
  const [name, setName] = useState(tree.name);
  const save = useAction(() => api.put(`/api/familytree/trees/${tree.id}`, { name, root: tree.root }), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Rename the tree")}
      footer={<>
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!name.trim()} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
      </>}>
      <Field label={tr("Name of the tree")}><Input autoFocus value={name} maxLength={200} onChange={(e) => setName(e.target.value)} /></Field>
    </Modal>
  );
}

function ExportModal({ tree, onClose }: { tree: FTTree; onClose: () => void }) {
  const url = `/api/familytree/trees/${tree.id}/export`;
  return (
    <Modal open onClose={onClose} title={tr("Export the tree (GEDCOM)")}>
      <p className="mb-3 text-[13px] text-muted">{tr("A GEDCOM file (.ged) opens in every genealogy program and website. Photos and memories stay on the NAS.")}</p>
      <div className="space-y-2">
        <a href={`${url}?living=hide`} download className="card flex items-start gap-3 p-3 hover:border-accent/50" onClick={onClose}>
          <Lock size={18} className="mt-0.5 shrink-0 text-accent" />
          <span><span className="block text-[13.5px] font-semibold">{tr("To share (recommended)")}</span><span className="block text-[12.5px] text-muted">{tr("People who may still be alive keep only their surname: no first name, dates, places or notes.")}</span></span>
        </a>
        <a href={url} download className="card flex items-start gap-3 p-3 hover:border-accent/50" onClick={onClose}>
          <Download size={18} className="mt-0.5 shrink-0 text-accent" />
          <span><span className="block text-[13.5px] font-semibold">{tr("The whole tree")}</span><span className="block text-[12.5px] text-muted">{tr("Everything, for you: a copy, or to move to another program.")}</span></span>
        </a>
      </div>
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["familytree-settings"], queryFn: () => api.get<{ off: boolean; trees: number; people: number }>("/api/familytree/settings") });
  const put = useAction((off: boolean) => api.put("/api/familytree/settings", { off }), { success: tr("Saved") });
  return (
    <Modal open onClose={onClose} title={tr("Family tree settings")}>
      {s.isLoading ? <Spinner /> : s.error ? <ErrorBox error={s.error} /> : (
        <div className="space-y-3">
          <Switch checked={!s.data!.off} disabled={put.isPending} onChange={(v) => put.mutate(!v)} label={tr("Family tree turned on")}
            hint={tr("Off: the Family tree leaves the menus of every account and its trees cannot be opened (they are kept).")} />
          <p className="text-[12.5px] text-muted">{trn(s.data!.trees, "1 tree on this NAS", "{0} trees on this NAS", s.data!.trees)} · {trn(s.data!.people, "1 person", "{0} people", s.data!.people)}. {tr("The trees are part of the configuration backup when it is encrypted.")}</p>
        </div>
      )}
    </Modal>
  );
}
