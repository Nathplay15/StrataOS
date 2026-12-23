// The News app: the news feeds each person follows (api/h_news.go). On a
// computer, three columns: the feeds (in folders), the articles, the article
// being read. On a phone, one at a time. The NAS fetches the feeds in the
// background; the text of an article is sanitized by the NAS and checked
// again here (lib/news.ts cleanArticle), its pictures come through the NAS
// or not at all.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useInfiniteQuery, useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import {
  ArrowLeft, Check, CheckCheck, ChevronDown, ChevronRight, Download, ExternalLink, Folder, ImageOff, Inbox, MoreVertical, Newspaper, Pencil, Plus, RefreshCw,
  Rss, Search, Settings, Share2, Star, Trash2, TriangleAlert, Type, Upload, Users,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { ago, cx, dateTime } from "../lib/format";
import { lang, srv, tr, trn } from "../lib/i18n";
import {
  cleanArticle, feedAddress, groupFeeds, itemsQuery, neighbour, safeLink, totalUnread,
  type NewsFeed, type NewsHome, type NewsItem, type NewsPrefs, type NewsSettings, type NewsView,
} from "../lib/news";
import { Badge, Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Popover, Spinner, Switch, useUI } from "../components/ui";

const PAGE = 50;
type ItemsPage = { items: NewsItem[]; total: number };

/* ---------- Dialogs ---------- */

function AddFeedModal({ folders, onClose, onAdded }: { folders: string[]; onClose: () => void; onAdded: (f: NewsFeed) => void }) {
  const [url, setUrl] = useState("");
  const [folder, setFolder] = useState("");
  const add = useAction(() => api.post<NewsFeed>("/api/news/feeds", { url: feedAddress(url), folder }), { success: tr("Feed added"), onDone: onAdded });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Rss size={16} />{tr("Follow a news feed")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!url.trim()} loading={add.isPending} onClick={() => add.mutate()}>{tr("Follow")}</Button>
    </>}>
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); if (url.trim()) add.mutate(); }}>
        <Field label={tr("Address of the site or of its feed")} hint={tr("The address of a newspaper, a blog or a podcast is enough: the NAS finds its news feed (RSS or Atom).")}>
          <Input autoFocus type="url" inputMode="url" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://…" />
        </Field>
        <Field label={tr("Folder (optional)")} hint={tr("To sort your feeds: News, Cooking, Sport…")}>
          <Input list="news-folders" value={folder} onChange={(e) => setFolder(e.target.value)} maxLength={60} />
          <datalist id="news-folders">{folders.map((f) => <option key={f} value={f} />)}</datalist>
        </Field>
        <ErrorBox error={add.error} />
      </form>
    </Modal>
  );
}

function ShareModal({ feed, onClose }: { feed: NewsFeed; onClose: () => void }) {
  const people = useQuery({ queryKey: ["news-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/news/people") });
  const [users, setUsers] = useState<string[]>(feed.share.users);
  const [groups, setGroups] = useState<string[]>(feed.share.groups);
  const save = useAction(() => api.put(`/api/news/feeds/${feed.id}/share`, { users, groups }), { success: tr("Sharing saved"), onDone: onClose });
  const toggle = (l: string[], setL: (v: string[]) => void, x: string) => setL(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", feed.title)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("The people you choose see this feed in their News app and read its articles. Each one keeps their own read and starred articles. Only you can rename or remove it.")}</p>
          <Field label={tr("People")}>
            {people.data?.users.length ? (
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data.users.map((u) => <Checkbox key={u} checked={users.includes(u)} onChange={() => toggle(users, setUsers, u)} label={u} />)}</div>
            ) : <p className="text-[12.5px] text-muted">{tr("No other account on this NAS yet.")}</p>}
          </Field>
          {(people.data?.groups.length ?? 0) > 0 && (
            <Field label={tr("Groups")}>
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data!.groups.map((g) => <Checkbox key={g} checked={groups.includes(g)} onChange={() => toggle(groups, setGroups, g)} label={<span><Users size={12} className="mr-1 inline" />{g}</span>} />)}</div>
            </Field>
          )}
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function FeedModal({ feed, folders, onClose, onShare, onRemoved }: { feed: NewsFeed; folders: string[]; onClose: () => void; onShare: () => void; onRemoved: () => void }) {
  const { confirm } = useUI();
  const [title, setTitle] = useState(feed.title);
  const [folder, setFolder] = useState(feed.folder);
  const save = useAction(() => api.put(`/api/news/feeds/${feed.id}`, { title, folder }), { success: tr("Saved"), onDone: onClose });
  const refresh = useAction(() => api.post(`/api/news/feeds/${feed.id}/refresh`), { success: tr("Feed fetched") });
  const remove = useAction(() => api.del(`/api/news/feeds/${feed.id}`), { success: tr("You no longer follow this feed"), onDone: onRemoved });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Rss size={16} />{feed.title}</span>} footer={feed.mine ? <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!title.trim()} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </> : <Button onClick={onClose}>{tr("Close")}</Button>}>
      <div className="space-y-4 text-[13.5px]">
        {feed.error && <div className="flex items-start gap-2 rounded-lg bg-amber-500/10 p-3 text-amber-700 dark:text-amber-300"><TriangleAlert size={16} className="mt-0.5 shrink-0" /><span>{srv(feed.error)} {tr("The NAS will try again later.")}</span></div>}
        {feed.mine ? <>
          <Field label={tr("Name")}><Input value={title} onChange={(e) => setTitle(e.target.value)} maxLength={200} /></Field>
          <Field label={tr("Folder")}>
            <Input list="news-folders-edit" value={folder} onChange={(e) => setFolder(e.target.value)} maxLength={60} placeholder={tr("No folder")} />
            <datalist id="news-folders-edit">{folders.map((f) => <option key={f} value={f} />)}</datalist>
          </Field>
        </> : <p className="text-muted">{tr("Shared with you by {0}.", feed.owner)}</p>}
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[12.5px]">
          <dt className="text-muted">{tr("Feed address")}</dt><dd className="truncate" title={feed.url}>{feed.url}</dd>
          {feed.site && <><dt className="text-muted">{tr("Site")}</dt><dd className="truncate"><a className="text-accent hover:underline" href={safeLink(feed.site)} target="_blank" rel="noopener noreferrer">{feed.site}</a></dd></>}
          <dt className="text-muted">{tr("Last fetched")}</dt><dd>{feed.ok && !feed.ok.startsWith("0001") ? ago(feed.ok) : tr("not yet")}</dd>
          <dt className="text-muted">{tr("Articles kept")}</dt><dd>{feed.total}</dd>
        </dl>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" icon={<RefreshCw size={14} />} loading={refresh.isPending} onClick={() => refresh.mutate()}>{tr("Fetch now")}</Button>
          {feed.mine && <Button size="sm" icon={<Share2 size={14} />} onClick={onShare}>{feed.shared ? tr("Shared") : tr("Share")}</Button>}
          {feed.mine && <Button size="sm" variant="danger" icon={<Trash2 size={14} />} loading={remove.isPending} onClick={async () => {
            if (await confirm({ title: tr("Stop following \"{0}\"?", feed.title), text: tr("Its articles leave your News app (your starred articles stay). The people you shared it with no longer see it."), confirm: tr("Stop following"), danger: true })) remove.mutate();
          }}>{tr("Stop following")}</Button>}
        </div>
        <ErrorBox error={save.error ?? refresh.error ?? remove.error} />
      </div>
    </Modal>
  );
}

function ImportModal({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<unknown>(null);
  const [res, setRes] = useState<{ found: number; added: number; known: number; refused: number; over: number } | null>(null);
  const send = async (f: File) => {
    setBusy(true);
    setErr(null);
    try {
      const r = await fetch("/api/news/opml", { method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f });
      const data = await r.json().catch(() => ({}));
      if (!r.ok) throw new ApiError(r.status, (data as { error?: string }).error || r.statusText);
      setRes(data);
      void qc.invalidateQueries({ queryKey: ["news"] });
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Upload size={16} />{tr("Import feeds (OPML)")}</span>} footer={<Button onClick={onClose}>{res ? tr("Close") : tr("Cancel")}</Button>}>
      <div className="space-y-4 text-[13.5px]">
        <p className="text-muted">{tr("Other news readers (Feedly, Inoreader, NetNewsWire, Thunderbird…) export your feeds as an OPML file. Choose it here: its feeds and folders are added to yours.")}</p>
        {!res && <label className={cx("flex cursor-pointer items-center justify-center gap-2 rounded-xl border-2 border-dashed border-border p-6 text-muted hover:border-accent hover:text-fg", busy && "pointer-events-none opacity-60")}>
          {busy ? <Spinner /> : <><Upload size={18} />{tr("Choose the OPML file")}</>}
          <input type="file" accept=".opml,.xml,text/xml,application/xml,text/x-opml" className="hidden" onChange={(e) => { const f = e.target.files?.[0]; if (f) void send(f); }} />
        </label>}
        {res && <div className="space-y-1">
          <p className="font-medium">{trn(res.added, "{0} feed added.", "{0} feeds added.", res.added)}</p>
          {res.known > 0 && <p className="text-muted">{trn(res.known, "{0} feed already followed.", "{0} feeds already followed.", res.known)}</p>}
          {res.refused > 0 && <p className="text-muted">{trn(res.refused, "{0} address left out (not a public web address).", "{0} addresses left out (not public web addresses).", res.refused)}</p>}
          {res.over > 0 && <p className="text-amber-600">{trn(res.over, "{0} feed left out: you follow the most feeds allowed.", "{0} feeds left out: you follow the most feeds allowed.", res.over)}</p>}
          {res.added > 0 && <p className="text-muted">{tr("Their articles arrive in a minute or two.")}</p>}
        </div>}
        <ErrorBox error={err} />
      </div>
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["news-settings"], queryFn: () => api.get<NewsSettings>("/api/news/settings") });
  const [f, setF] = useState<NewsSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/news/settings", f), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("News settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("News app turned on")} hint={tr("Turned off, it leaves everyone's menus and the NAS stops fetching the feeds; the feeds are kept.")} />
          <Switch checked={!f.noImages} onChange={(v) => setF({ ...f, noImages: !v })} label={tr("Show the pictures of the articles")} hint={tr("The NAS fetches them itself: the sites never see who reads. Turned off, the articles are shown as text only.")} />
          <Field label={tr("Fetch every feed every (minutes)")} hint={tr("15 minutes at least.")}>
            <Input type="number" min={15} max={10080} value={f.intervalMin} onChange={(e) => setF({ ...f, intervalMin: Number(e.target.value) })} />
          </Field>
          <Field label={tr("Keep the articles (days)")} hint={tr("Starred articles are kept as long as their star.")}>
            <Input type="number" min={1} max={3650} value={f.retentionDays} onChange={(e) => setF({ ...f, retentionDays: Number(e.target.value) })} />
          </Field>
          <Field label={tr("Most feeds per account")}>
            <Input type="number" min={1} max={300} value={f.maxFeeds} onChange={(e) => setF({ ...f, maxFeeds: Number(e.target.value) })} />
          </Field>
          <p className="text-[12px] text-muted">
            {trn(f.count, "{0} feed followed on this NAS", "{0} feeds followed on this NAS", f.count)}, {trn(f.items, "{0} article kept", "{0} articles kept", f.items)}.
            {f.failing > 0 && <> {trn(f.failing, "{0} feed cannot be fetched at the moment.", "{0} feeds cannot be fetched at the moment.", f.failing)}</>}
            {" "}{tr("The feeds followed are saved with the configuration backup when it includes the secrets (encrypted), without their articles.")}
          </p>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Side bar ---------- */

function FeedRow({ feed, active, onOpen, onEdit }: { feed: NewsFeed; active: boolean; onOpen: () => void; onEdit: () => void }) {
  return (
    <div className={cx("group flex items-center rounded-lg", active ? "bg-accent-soft text-accent" : "hover:bg-panel-2")}>
      <button type="button" onClick={onOpen} className="flex min-w-0 flex-1 items-center gap-2 px-2 py-1.5 text-left text-[13px]">
        {feed.error ? <TriangleAlert size={14} className="shrink-0 text-amber-500" aria-label={srv(feed.error)} /> : <Rss size={14} className="shrink-0 text-muted" />}
        <span className={cx("truncate", feed.unread > 0 && "font-medium")}>{feed.title}</span>
        {!feed.mine && <Share2 size={11} className="shrink-0 text-muted" aria-label={tr("Shared with you by {0}", feed.owner)} />}
        {feed.unread > 0 && <span className="ml-auto shrink-0 text-[11.5px] text-muted tabular-nums">{feed.unread}</span>}
      </button>
      <button type="button" onClick={onEdit} title={tr("About this feed")} aria-label={tr("About this feed")} className="shrink-0 rounded p-1 text-muted opacity-60 group-hover:opacity-100 hover:text-fg max-md:opacity-100"><MoreVertical size={14} /></button>
    </div>
  );
}

function SideBar({ home, view, setView, onEdit }: { home: NewsHome; view: NewsView; setView: (v: NewsView) => void; onEdit: (f: NewsFeed) => void }) {
  const g = useMemo(() => groupFeeds(home.feeds), [home.feeds]);
  const [closed, setClosed] = useState<Record<string, boolean>>({});
  const top = (label: string, icon: ReactNode, v: NewsView, count?: number) => {
    const on = view.kind === v.kind && (v.kind !== "folder" || (view.kind === "folder" && view.folder === v.folder));
    return (
      <button type="button" onClick={() => setView(v)} className={cx("flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-[13.5px]", on ? "bg-accent-soft text-accent" : "hover:bg-panel-2")}>
        {icon}<span className="truncate">{label}</span>{!!count && <span className="ml-auto text-[11.5px] text-muted tabular-nums">{count}</span>}
      </button>
    );
  };
  const isFeed = (f: NewsFeed) => view.kind === "feed" && view.feed === f.id;
  return (
    <nav className="space-y-3" aria-label={tr("Feeds")}>
      <div className="space-y-0.5">
        {top(tr("All articles"), <Inbox size={15} />, { kind: "all" }, totalUnread(home.feeds))}
        {top(tr("Starred"), <Star size={15} />, { kind: "starred" })}
      </div>
      {(g.loose.length > 0 || g.folders.length > 0) && (
        <div className="space-y-0.5">
          {g.folders.map((fo) => (
            <div key={fo.folder}>
              <div className={cx("flex items-center rounded-lg", view.kind === "folder" && view.folder === fo.folder ? "bg-accent-soft text-accent" : "hover:bg-panel-2")}>
                <button type="button" className="p-1 text-muted" aria-label={closed[fo.folder] ? tr("Open the folder") : tr("Close the folder")} onClick={() => setClosed({ ...closed, [fo.folder]: !closed[fo.folder] })}>
                  {closed[fo.folder] ? <ChevronRight size={14} /> : <ChevronDown size={14} />}
                </button>
                <button type="button" onClick={() => setView({ kind: "folder", folder: fo.folder })} className="flex min-w-0 flex-1 items-center gap-2 py-1.5 pr-2 text-left text-[13px] font-medium">
                  <Folder size={14} className="shrink-0 text-muted" /><span className="truncate">{fo.folder}</span>
                  {fo.unread > 0 && <span className="ml-auto text-[11.5px] font-normal text-muted tabular-nums">{fo.unread}</span>}
                </button>
              </div>
              {!closed[fo.folder] && <div className="ml-4 space-y-0.5">{fo.feeds.map((f) => <FeedRow key={f.id} feed={f} active={isFeed(f)} onOpen={() => setView({ kind: "feed", feed: f.id })} onEdit={() => onEdit(f)} />)}</div>}
            </div>
          ))}
          {g.loose.map((f) => <FeedRow key={f.id} feed={f} active={isFeed(f)} onOpen={() => setView({ kind: "feed", feed: f.id })} onEdit={() => onEdit(f)} />)}
        </div>
      )}
      {g.shared.length > 0 && (
        <div className="space-y-0.5">
          <div className="px-2 text-[11.5px] font-medium tracking-wide text-muted uppercase">{tr("Shared with me")}</div>
          {g.shared.map((f) => <FeedRow key={f.id} feed={f} active={isFeed(f)} onOpen={() => setView({ kind: "feed", feed: f.id })} onEdit={() => onEdit(f)} />)}
        </div>
      )}
    </nav>
  );
}

/* ---------- Article ---------- */

const articleCss = "news-article space-y-3 break-words [&_a]:text-accent [&_a]:underline [&_blockquote]:border-l-4 [&_blockquote]:border-border [&_blockquote]:pl-3 [&_blockquote]:text-muted [&_figcaption]:text-[0.85em] [&_figcaption]:text-muted [&_h3]:text-[1.15em] [&_h3]:font-semibold [&_h4]:font-semibold [&_img]:my-2 [&_img]:h-auto [&_img]:max-w-full [&_img]:rounded-lg [&_li]:ml-5 [&_ol]:list-decimal [&_pre]:overflow-x-auto [&_pre]:rounded-lg [&_pre]:bg-panel-2 [&_pre]:p-3 [&_table]:block [&_table]:overflow-x-auto [&_td]:border [&_td]:border-border [&_td]:px-2 [&_th]:border [&_th]:border-border [&_th]:px-2 [&_ul]:list-disc";

function Reader({ item, large, onBack, onStar, onRead }: { item: NewsItem; large: boolean; onBack: () => void; onStar: () => void; onRead: () => void }) {
  const full = useQuery({ queryKey: ["news-item", item.source, item.id], queryFn: () => api.get<NewsItem>(`/api/news/items/${item.source}/${item.id}`) });
  const html = useMemo(() => (full.data?.content ? cleanArticle(full.data.content) : ""), [full.data?.content]);
  const link = safeLink(item.link);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => { ref.current?.scrollTo({ top: 0 }); }, [item.id, item.source]);
  return (
    <article ref={ref} className="flex h-full min-h-0 flex-col overflow-y-auto">
      <div className="sticky top-0 z-10 flex items-center gap-1 border-b border-border bg-panel/95 px-2 py-1.5 backdrop-blur">
        <IconButton title={tr("Back to the articles")} className="md:hidden" onClick={onBack}><ArrowLeft size={18} /></IconButton>
        <div className="flex-1" />
        <IconButton title={item.starred ? tr("Remove the star") : tr("Star (keep this article)")} onClick={onStar}>
          <Star size={17} className={cx(item.starred && "fill-amber-400 text-amber-400")} />
        </IconButton>
        <IconButton title={item.read ? tr("Mark as unread") : tr("Mark as read")} onClick={onRead}>{item.read ? <Check size={17} /> : <CheckCheck size={17} />}</IconButton>
        {link && <a href={link} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[13px] text-accent hover:bg-panel-2"><ExternalLink size={15} />{tr("Open on the site")}</a>}
      </div>
      <div className={cx("mx-auto w-full max-w-3xl px-4 py-5 md:px-8", large ? "text-[20px] leading-relaxed" : "text-[15px] leading-relaxed")}>
        <div className="mb-1 text-[12.5px] text-muted">{item.feedTitle}{item.author ? " · " + item.author : ""} · <time dateTime={item.published} title={dateTime(item.published)}>{ago(item.published)}</time></div>
        <h2 className={cx("mb-4 font-semibold", large ? "text-[30px] leading-tight" : "text-[22px] leading-snug")}>{item.title}</h2>
        {full.isLoading ? <Spinner /> : full.error ? <ErrorBox error={full.error} /> : html ? (
          // Sanitized by the NAS (internal/news/sanitize.go) and again by cleanArticle.
          <div className={articleCss} dangerouslySetInnerHTML={{ __html: html }} />
        ) : <p className="text-muted">{item.summary || tr("This feed gives only the title: open the article on the site to read it.")}</p>}
        {link && html && <p className="mt-6"><a href={link} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1.5 text-accent hover:underline"><ExternalLink size={15} />{tr("Read the whole article on the site")}</a></p>}
      </div>
    </article>
  );
}

/* ---------- The page ---------- */

export default function NewsPage({ me }: { me: Me }) {
  const qc = useQueryClient();
  const { toast } = useUI();
  const admin = me.role === "admin";
  const home = useQuery({ queryKey: ["news"], queryFn: () => api.get<NewsHome>("/api/news"), refetchInterval: 5 * 60_000 });
  const [view, setView] = useState<NewsView>({ kind: "all" });
  const [unreadOnly, setUnreadOnly] = useState(true);
  const [search, setSearch] = useState("");
  const [q, setQ] = useState("");
  const [open, setOpen] = useState<NewsItem | null>(null);
  const [pane, setPane] = useState<"feeds" | "list">("list");
  const [modal, setModal] = useState<null | "add" | "import" | "settings" | { edit: NewsFeed } | { share: NewsFeed }>(null);
  const [menu, setMenu] = useState(false);
  const menuRef = useRef<HTMLSpanElement>(null);
  useEffect(() => { const t = setTimeout(() => setQ(search), 250); return () => clearTimeout(t); }, [search]);

  const query = itemsQuery(view, unreadOnly, q);
  const items = useInfiniteQuery({
    queryKey: ["news-items", query],
    queryFn: ({ pageParam }) => api.get<ItemsPage>(`/api/news/items?${itemsQuery(view, unreadOnly, q, pageParam)}&limit=${PAGE}`),
    initialPageParam: 0,
    getNextPageParam: (last, pages) => { const n = pages.reduce((s, p) => s + p.items.length, 0); return n < last.total ? n : undefined; },
    enabled: home.isSuccess,
  });
  const list = useMemo(() => items.data?.pages.flatMap((p) => p.items) ?? [], [items.data]);

  // Changes an article in the lists shown (without reloading them: an
  // article read stays in the "unread" list until the list is reloaded).
  const patch = (it: NewsItem, p: Partial<NewsItem>) => {
    qc.setQueriesData<InfiniteData<ItemsPage>>({ queryKey: ["news-items"] }, (d) => d && {
      ...d, pages: d.pages.map((pg) => ({ ...pg, items: pg.items.map((x) => (x.id === it.id && x.source === it.source ? { ...x, ...p } : x)) })),
    });
    setOpen((o) => (o && o.id === it.id && o.source === it.source ? { ...o, ...p } : o));
  };
  const setRead = async (it: NewsItem, read: boolean) => {
    patch(it, { read });
    try {
      await api.put(`/api/news/items/${it.source}/${it.id}`, { read });
      void qc.invalidateQueries({ queryKey: ["news"], exact: true });
    } catch (e) {
      patch(it, { read: !read });
      toast(srv((e as Error).message), "error");
    }
  };
  const setStar = async (it: NewsItem) => {
    const starred = !it.starred;
    patch(it, { starred });
    try {
      await api.put(`/api/news/items/${it.source}/${it.id}`, { starred });
    } catch (e) {
      patch(it, { starred: !starred });
      toast(srv((e as Error).message), "error");
    }
  };
  const show = (it: NewsItem) => {
    setOpen(it);
    if (!it.read) void setRead(it, true);
  };

  const refresh = useAction(() => api.post<{ fetched: number }>("/api/news/refresh"), { success: tr("Feeds fetched") });
  const markAll = useAction(() => {
    const body = view.kind === "feed" ? { feed: view.feed } : view.kind === "folder" ? { folder: view.folder } : { all: true };
    // Only what is listed: not what arrived since.
    const newest = list[0]?.published;
    return api.post<{ marked: number }>("/api/news/read", newest ? { ...body, before: newest } : body);
  }, { success: (r) => trn(r.marked, "{0} article marked as read", "{0} articles marked as read", r.marked) });
  const prefs = useAction((p: NewsPrefs) => api.put("/api/news/prefs", p));

  // Keyboard: j / k next / previous, s star, m read/unread, v open on the site.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement;
      if (e.ctrlKey || e.metaKey || e.altKey || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) || t.isContentEditable || modal) return;
      if (e.key === "j" || e.key === "k") {
        const i = neighbour(list, open, e.key === "j" ? 1 : -1);
        if (i >= 0) show(list[i]);
      } else if (open && e.key === "s") void setStar(open);
      else if (open && e.key === "m") void setRead(open, !open.read);
      else if (open && e.key === "v" && safeLink(open.link)) window.open(safeLink(open.link), "_blank", "noopener,noreferrer");
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  if (home.error instanceof ApiError && home.error.status === 403) {
    return (
      <div>
        <PageHeader title={tr("News")} icon={<Newspaper size={20} />} />
        <Empty icon={<Newspaper />} title={tr("The News app is turned off")} text={admin ? tr("Turn it on to let everyone follow their news feeds.") : tr("An administrator turned it off.")}
          action={admin ? <Button variant="primary" onClick={async () => { await api.put("/api/news/settings", { off: false }); void qc.invalidateQueries(); }}>{tr("Turn on")}</Button> : undefined} />
      </div>
    );
  }
  if (home.isLoading) return <Spinner />;
  if (home.error || !home.data) return <ErrorBox error={home.error} />;
  const h = home.data;
  const large = !!h.prefs.large;
  const choose = (v: NewsView) => { setView(v); setOpen(null); setPane("list"); };
  const viewTitle = view.kind === "all" ? tr("All articles") : view.kind === "starred" ? tr("Starred") : view.kind === "folder" ? view.folder : h.feeds.find((f) => f.id === view.feed)?.title ?? "";
  const editFeed = (f: NewsFeed) => setModal({ edit: f });

  const menuItem = (label: string, icon: ReactNode, fn: () => void) => (
    <button type="button" role="menuitem" className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-[13px] hover:bg-panel-2" onClick={() => { setMenu(false); fn(); }}>{icon}{label}</button>
  );

  return (
    <div className="flex h-[calc(100dvh-7.5rem)] min-h-[420px] flex-col gap-3 max-md:h-[calc(100dvh-9rem)]">
      <PageHeader title={tr("News")} subtitle={tr("The news of your sites, newspapers and blogs, in one place.")} icon={<Newspaper size={20} />} actions={<>
        <IconButton title={tr("Fetch the feeds now")} onClick={() => refresh.mutate()} disabled={refresh.isPending}><RefreshCw size={17} className={cx(refresh.isPending && "animate-spin")} /></IconButton>
        <span ref={menuRef} className="inline-flex"><IconButton title={tr("More")} aria-haspopup="menu" aria-expanded={menu} onClick={() => setMenu(!menu)}><MoreVertical size={17} /></IconButton></span>
        {menu && <Popover anchor={menuRef} onClose={() => setMenu(false)} className="w-64 p-1">
          {menuItem(tr("Import feeds (OPML)"), <Upload size={15} />, () => setModal("import"))}
          {menuItem(tr("Export my feeds (OPML)"), <Download size={15} />, () => { window.location.href = "/api/news/opml"; })}
          {h.images && menuItem(h.prefs.noImages ? tr("Show the pictures") : tr("Hide the pictures"), <ImageOff size={15} />, () => prefs.mutate({ ...h.prefs, noImages: !h.prefs.noImages }))}
          {menuItem(large ? tr("Normal text") : tr("Larger text (TV, tablet)"), <Type size={15} />, () => prefs.mutate({ ...h.prefs, large: !large }))}
          {admin && menuItem(tr("News settings"), <Settings size={15} />, () => setModal("settings"))}
        </Popover>}
        <Button variant="primary" icon={<Plus size={16} />} onClick={() => setModal("add")}>{tr("Follow a feed")}</Button>
      </>} />

      {!h.feeds.length ? (
        <Empty icon={<Rss />} title={tr("No news feed yet")}
          text={tr("Follow the sites you like (newspapers, blogs, podcasts): their new articles come here by themselves, without advertising or tracking. You can also import the feeds of another news reader.")}
          action={<div className="flex flex-wrap justify-center gap-2">
            <Button variant="primary" icon={<Plus size={16} />} onClick={() => setModal("add")}>{tr("Follow a feed")}</Button>
            <Button icon={<Upload size={16} />} onClick={() => setModal("import")}>{tr("Import feeds (OPML)")}</Button>
          </div>} />
      ) : (
        <div className="card flex min-h-0 flex-1 overflow-hidden">
          {/* Feeds */}
          <aside className={cx("w-64 shrink-0 overflow-y-auto border-r border-border p-2", pane === "feeds" ? "max-md:w-full max-md:border-0" : "max-md:hidden", open && "max-md:hidden")}>
            <SideBar home={h} view={view} setView={choose} onEdit={editFeed} />
          </aside>
          {/* Articles */}
          <section className={cx("flex min-w-0 flex-col border-r border-border md:w-[22rem] lg:w-[26rem] md:shrink-0", (open || pane === "feeds") ? "max-md:hidden" : "max-md:flex-1 max-md:border-0")}>
            <div className="space-y-2 border-b border-border p-2">
              <div className="flex items-center gap-1">
                <button type="button" className="flex min-w-0 flex-1 items-center gap-1 rounded-lg px-1.5 py-1 text-left md:pointer-events-none" onClick={() => setPane("feeds")}>
                  <ArrowLeft size={16} className="shrink-0 md:hidden" />
                  <span className="truncate text-[14px] font-semibold">{viewTitle}</span>
                </button>
                {view.kind !== "starred" && <IconButton title={tr("Mark all as read")} onClick={() => markAll.mutate()} disabled={markAll.isPending || !list.some((x) => !x.read)}><CheckCheck size={16} /></IconButton>}
                {view.kind === "feed" && <IconButton title={tr("About this feed")} onClick={() => { const f = h.feeds.find((x) => x.id === view.feed); if (f) editFeed(f); }}><Pencil size={15} /></IconButton>}
              </div>
              <div className="flex items-center gap-2">
                <label className="flex min-w-0 flex-1 items-center gap-2 rounded-lg bg-panel-2 px-2">
                  <Search size={14} className="text-muted" />
                  <input className="h-8 min-w-0 flex-1 bg-transparent text-[13px] outline-none" type="search" placeholder={tr("Search the articles")} aria-label={tr("Search the articles")} value={search} onChange={(e) => setSearch(e.target.value)} />
                </label>
                {view.kind !== "starred" && <div className="flex shrink-0 rounded-lg bg-panel-2 p-0.5 text-[12px]" role="group" aria-label={tr("Articles shown")}>
                  {[true, false].map((u) => <button key={String(u)} type="button" aria-pressed={unreadOnly === u} onClick={() => setUnreadOnly(u)} className={cx("rounded-md px-2 py-1", unreadOnly === u ? "bg-panel shadow-sm" : "text-muted")}>{u ? tr("Unread") : tr("All")}</button>)}
                </div>}
              </div>
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto">
              {items.isLoading ? <Spinner /> : items.error ? <div className="p-3"><ErrorBox error={items.error} /></div> : !list.length ? (
                <Empty icon={view.kind === "starred" ? <Star /> : <CheckCheck />} title={view.kind === "starred" ? tr("No starred article") : q ? tr("No article found") : unreadOnly ? tr("All read!") : tr("No article yet")}
                  text={view.kind === "starred" ? tr("Star an article to keep it, even when its site removes it.") : unreadOnly && !q ? tr("New articles come here as their sites publish them.") : undefined}
                  action={unreadOnly && view.kind !== "starred" && !q ? <Button size="sm" onClick={() => setUnreadOnly(false)}>{tr("Show the articles already read")}</Button> : undefined} />
              ) : (
                <ul>
                  {list.map((it) => {
                    const on = open?.id === it.id && open.source === it.source;
                    return (
                      <li key={it.source + "/" + it.id}>
                        <button type="button" onClick={() => show(it)} className={cx("flex w-full gap-3 border-b border-border px-3 py-2.5 text-left", on ? "bg-accent-soft" : "hover:bg-panel-2")}>
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center gap-1.5 text-[11.5px] text-muted">
                              {!it.read && <span className="h-2 w-2 shrink-0 rounded-full bg-accent" aria-label={tr("Unread")} />}
                              <span className="truncate">{it.feedTitle}</span>
                              <span className="shrink-0">· {ago(it.published)}</span>
                              {it.starred && <Star size={11} className="shrink-0 fill-amber-400 text-amber-400" aria-label={tr("Starred")} />}
                            </div>
                            <div className={cx("line-clamp-2 text-[13.5px] leading-snug", it.read ? "text-muted" : "font-semibold")}>{it.title}</div>
                            {it.summary && <div className="mt-0.5 line-clamp-2 text-[12.5px] text-muted">{it.summary}</div>}
                          </div>
                          {it.image && <img src={it.image} alt="" loading="lazy" referrerPolicy="no-referrer" className="h-16 w-16 shrink-0 rounded-lg bg-panel-2 object-cover" onError={(e) => { (e.target as HTMLImageElement).style.display = "none"; }} />}
                        </button>
                      </li>
                    );
                  })}
                  {items.hasNextPage && <li className="p-3 text-center"><Button size="sm" loading={items.isFetchingNextPage} onClick={() => void items.fetchNextPage()}>{tr("More articles")}</Button></li>}
                </ul>
              )}
            </div>
          </section>
          {/* Article */}
          <section className={cx("min-w-0 flex-1", !open && "max-md:hidden")}>
            {open ? <Reader item={open} large={large} onBack={() => setOpen(null)} onStar={() => void setStar(open)} onRead={() => void setRead(open, !open.read)} /> : (
              <div className="flex h-full items-center justify-center p-6 text-center text-[13px] text-muted">
                <div className="space-y-2">
                  <Newspaper size={36} className="mx-auto opacity-40" />
                  <p>{tr("Choose an article to read it here.")}</p>
                  <p className="text-[12px]">{tr("Keys: j and k for the next and previous article, s to star, m to mark as unread.")}</p>
                </div>
              </div>
            )}
          </section>
        </div>
      )}
      {h.feeds.length > 0 && <p className="text-[11.5px] text-muted max-md:hidden">
        {tr("The NAS fetches your feeds every {0} minutes.", h.intervalMin)} {h.feeds.some((f) => f.error) && <Badge tone="warn">{tr("Some feeds cannot be fetched at the moment")}</Badge>}
      </p>}
      {modal === "add" && <AddFeedModal folders={h.folders} onClose={() => setModal(null)} onAdded={(f) => { setModal(null); choose({ kind: "feed", feed: f.id }); }} />}
      {modal === "import" && <ImportModal onClose={() => setModal(null)} />}
      {modal === "settings" && <SettingsModal onClose={() => setModal(null)} />}
      {modal && typeof modal === "object" && "edit" in modal && <FeedModal feed={modal.edit} folders={h.folders} onClose={() => setModal(null)} onShare={() => setModal({ share: modal.edit })}
        onRemoved={() => { setModal(null); choose({ kind: "all" }); }} />}
      {modal && typeof modal === "object" && "share" in modal && <ShareModal feed={modal.share} onClose={() => setModal(null)} />}
    </div>
  );
}
