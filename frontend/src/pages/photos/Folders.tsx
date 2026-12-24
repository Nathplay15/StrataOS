import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronRight, Folder, FolderOpen, Images } from "lucide-react";
import { api, q } from "../../lib/api";
import { tr, trn } from "../../lib/i18n";
import { Button, Card, Empty, ErrorBox, Spinner } from "../../components/ui";
import { Grid, Viewer, dayLabel, thumb, type ImportFolder, type Page } from "./common";
import { dayGroups, folderView, ofKind, searchPath, shareRoots, type Kind } from "./layout";

// "Folders": the photo folders as they are on the NAS, folder by folder.
// The server lists the photos under a folder (search by path); the
// subfolders are worked out here (layout.ts).

const LIMIT = 1000;

export type Root = { path: string; name: string };

/** The photo folders this account sees: the ones it may import into, and
 *  for an administrator every photo folder. */
export function folderRoots(page?: Page): Root[] {
  const out: Root[] = [...(page?.importTo ?? [])];
  for (const f of page?.folders ?? []) if (!out.some((r) => r.path === f)) out.push({ path: f, name: f.split("/").filter(Boolean).pop() ?? f });
  // Shared folders read-only to this account: found from the photos it sees.
  for (const r of shareRoots(page?.items ?? [])) if (!out.some((o) => r.path === o.path || r.path.startsWith(o.path + "/") || o.path.startsWith(r.path + "/"))) out.push(r);
  return out;
}

export function FoldersView({ roots, size, kind, admin, onSettings }: { roots: ImportFolder[]; size: number; kind: Kind; admin: boolean; onSettings: () => void }) {
  const [at, setAt] = useState<{ root: Root; path: string } | null>(roots.length === 1 ? { root: roots[0], path: roots[0].path } : null);
  const [open, setOpen] = useState<number | null>(null);
  const list = useQuery({
    queryKey: ["photos", "folder", at?.path ?? ""],
    queryFn: () => api.get<Page>(`/api/photos${q({ offset: 0, limit: LIMIT, q: searchPath(at!.path) })}`),
    enabled: !!at,
  });
  const view = useMemo(() => folderView(list.data?.items ?? [], at?.path ?? "/"), [list.data, at?.path]);
  const here = useMemo(() => ofKind(view.here, kind), [view.here, kind]);
  const groups = useMemo(() => dayGroups(here, dayLabel), [here]);

  if (!roots.length) {
    return <Card><Empty icon={<Folder />} title={tr("No photo folders")} text={admin ? tr("Choose the shared folders that contain your photos.") : tr("Drop photos into a photo folder (Files, SMB, WebDAV…); they appear here after indexing.")}
      action={admin ? <Button variant="primary" onClick={onSettings}>{tr("Choose folders")}</Button> : undefined} /></Card>;
  }
  if (!at) {
    return (
      <div className="grid gap-3" style={{ gridTemplateColumns: "repeat(auto-fill, minmax(180px, 1fr))" }}>
        {roots.map((r) => (
          <button key={r.path} type="button" onClick={() => setAt({ root: r, path: r.path })} className="card flex items-center gap-3 p-3 text-left hover:border-accent/50" data-photo-folder={r.path}>
            <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-[var(--radius-ctl)] bg-accent-soft text-accent"><FolderOpen size={20} /></span>
            <span className="min-w-0 truncate font-medium text-[13.5px]">{r.name}</span>
          </button>
        ))}
      </div>
    );
  }
  // Breadcrumb: the root's name, then each folder below it.
  const below = at.path.slice(at.root.path.length).split("/").filter(Boolean);
  const crumbs = [{ name: at.root.name, path: at.root.path }, ...below.map((n, i) => ({ name: n, path: at.root.path + "/" + below.slice(0, i + 1).join("/") }))];
  return (
    <div>
      <nav aria-label={tr("Folder path")} className="mb-3 flex flex-wrap items-center gap-1 text-[13px]">
        {roots.length > 1 && <><button type="button" className="rounded px-1.5 py-0.5 text-muted hover:bg-field hover:text-fg" onClick={() => setAt(null)}>{tr("Folders")}</button><ChevronRight size={14} className="text-muted" /></>}
        {crumbs.map((c, i) => (
          <span key={c.path} className="flex items-center gap-1">
            {i > 0 && <ChevronRight size={14} className="text-muted" />}
            {i === crumbs.length - 1 ? <span className="px-1.5 font-semibold">{c.name}</span>
              : <button type="button" className="rounded px-1.5 py-0.5 text-muted hover:bg-field hover:text-fg" onClick={() => setAt({ root: at.root, path: c.path })}>{c.name}</button>}
          </span>
        ))}
      </nav>
      <ErrorBox error={list.error} />
      {list.isLoading ? <Spinner /> : <>
        {view.folders.length > 0 && (
          <div className="mb-5 grid gap-3" style={{ gridTemplateColumns: `repeat(auto-fill, minmax(${Math.max(120, size + 20)}px, 1fr))` }}>
            {view.folders.map((f) => (
              <button key={f.path} type="button" onClick={() => setAt({ root: at.root, path: f.path })} className="group text-left" data-photo-folder={f.path}>
                <div className="relative aspect-[4/3] overflow-hidden rounded-[var(--radius-card)] bg-panel-2">
                  <img src={thumb(f.cover.path)} alt="" loading="lazy" className="h-full w-full object-cover transition group-hover:scale-105" />
                  <span className="absolute top-2 left-2 rounded-full bg-black/55 p-1.5 text-white"><Folder size={13} /></span>
                </div>
                <div className="mt-1.5 truncate font-medium text-[13px]">{f.name}</div>
                <div className="text-muted text-[12px]">{trn(f.count, "{0} photo or video", "{0} photos and videos")}</div>
              </button>
            ))}
          </div>
        )}
        {here.length > 0 && <Grid groups={groups} size={size} selected={[]} selecting={false} onOpen={setOpen} />}
        {!view.folders.length && !here.length && <Card><Empty icon={<Images />} title={tr("No photos")} text={tr("Drop photos into a photo folder (Files, SMB, WebDAV…); they appear here after indexing.")} /></Card>}
        {list.data && list.data.total > LIMIT && <p className="mt-4 text-muted text-[12px]">{tr("Only the first {0} photos under this folder are shown here; the timeline has them all.", LIMIT)}</p>}
      </>}
      {open !== null && <Viewer items={here} index={open} onIndex={setOpen} onClose={() => setOpen(null)} />}
    </div>
  );
}
