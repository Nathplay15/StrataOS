// The list (or icons) of a folder in Files. A large folder is shown one
// page at a time (paging.ts): only PAGE_SIZE rows are ever in the page, so
// a folder of thousands of items stays quick to open, scroll and select.
import type { MouseEvent as ReactMouseEvent, ReactNode } from "react";
import { ChevronLeft, ChevronRight, File, FileArchive, FileAudio, FileImage, FileSpreadsheet, FileText, FileVideo, Folder, Lock, Star } from "lucide-react";
import { q } from "../../lib/api";
import type { FileEntry } from "../../lib/types";
import { bytes, cx, dateTime } from "../../lib/format";
import { fileKind } from "../../lib/filetypes";
import { tr } from "../../lib/i18n";
import { modeWords } from "../../lib/shares";
import type { FileLabel } from "../../lib/filelock";
import { Checkbox } from "../../components/ui";
import { LabelChips, LockBadge, OpenBadge } from "../../components/files/LockLabels";
import { PAGE_SIZE, clampPage, pageButtons, pageCount, pageSlice } from "./paging";

export function fileIcon(e: FileEntry, size = 18) {
  if (e.dir && e.encrypted) return <Lock size={size} className="shrink-0 text-ok" />;
  if (e.dir) return <Folder size={size} className="shrink-0 text-accent" fill="currentColor" fillOpacity={0.15} />;
  switch (fileKind(e.name)) {
    case "image": return <FileImage size={size} className="shrink-0 text-ok" />;
    case "video": return <FileVideo size={size} className="shrink-0 text-warn" />;
    case "audio": return <FileAudio size={size} className="shrink-0 text-warn" />;
    case "sheet": return <FileSpreadsheet size={size} className="shrink-0 text-ok" />;
    case "archive": return <FileArchive size={size} className="shrink-0 text-muted" />;
    case "pdf": case "docx": case "document": return <FileText size={size} className="shrink-0 text-accent" />;
    case "text": case "markdown": return <FileText size={size} className="shrink-0 text-muted" />;
  }
  return <File size={size} className="shrink-0 text-muted" />;
}

export type FileListProps = {
  /** The whole folder, already sorted; only the current page is drawn. */
  entries: FileEntry[];
  page: number;
  onPage: (p: number) => void;
  view: "list" | "grid";
  sel: string[];
  onSelect: (paths: string[]) => void;
  encrypted?: boolean;
  labels: FileLabel[];
  favorites: Set<string>;
  shownName: (e: FileEntry) => string;
  description?: (e: FileEntry) => string | undefined;
  onOpen: (e: FileEntry) => void;
  onContext: (ev: ReactMouseEvent, e: FileEntry) => void;
  onLock: (e: FileEntry) => void;
  /** The buttons at the end of a row (list view). */
  actions?: (e: FileEntry) => ReactNode;
};

export function FileList(p: FileListProps) {
  const { entries, sel, onSelect, encrypted, labels } = p;
  const page = clampPage(p.page, entries.length);
  const shown = pageSlice(entries, page);
  const picked = new Set(sel);
  const toggle = (path: string, on: boolean) => onSelect(on ? [...sel, path] : sel.filter((x) => x !== path));
  const allSel = entries.length > 0 && sel.length === entries.length;

  const body = p.view === "grid" ? (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(7.5rem,1fr))] gap-2 p-3">
      {shown.map((e) => {
        const on = picked.has(e.path);
        const thumb = !e.dir && !encrypted && fileKind(e.name) === "image" && e.size > 0;
        return (
          <div key={e.path} data-file={e.name} onContextMenu={(ev) => p.onContext(ev, e)} onDoubleClick={() => p.onOpen(e)}
            className={cx("group relative flex flex-col items-center gap-1.5 rounded-[var(--radius-ctl)] p-2 text-center", on ? "bg-accent-soft" : "hover:bg-panel-2")}>
            <div className={cx("absolute left-1.5 top-1.5", on ? "" : "opacity-0 group-hover:opacity-100 max-md:opacity-100")}><Checkbox checked={on} onChange={(v) => toggle(e.path, v)} /></div>
            <button className="flex w-full flex-col items-center gap-1.5" onClick={() => p.onOpen(e)} title={p.shownName(e)}>
              <span className="flex h-16 w-full items-center justify-center overflow-hidden rounded-md">
                {thumb ? <img src={`/api/files/image${q({ path: e.path, size: 256, v: e.modTime })}`} alt="" loading="lazy" className="max-h-16 max-w-full rounded object-contain" /> : fileIcon(e, 40)}
              </span>
              <span className={cx("line-clamp-2 w-full break-all text-[12.5px]", encrypted && "mono text-muted")}>{p.shownName(e)}</span>
            </button>
            {(e.lock || e.labels?.length) && <div className="flex flex-wrap justify-center gap-1">{e.lock && <LockBadge lock={e.lock} onClick={() => p.onLock(e)} />}<LabelChips ids={e.labels} labels={labels} /></div>}
          </div>
        );
      })}
    </div>
  ) : (
    <div className="overflow-x-auto">
      <table className="table">
        <thead>
          <tr>
            <th className="w-10"><Checkbox checked={allSel} onChange={(v) => onSelect(v ? entries.map((e) => e.path) : [])} /></th>
            <th>{tr("Name")}</th><th>{tr("Size")}</th><th className="hidden sm:table-cell">{tr("Modified")}</th><th className="hidden 2xl:table-cell">{tr("Permissions")}</th><th />
          </tr>
        </thead>
        <tbody>
          {shown.map((e) => {
            const desc = p.description?.(e);
            return (
              <tr key={e.path} data-file={e.name} className={cx(picked.has(e.path) && "bg-accent-soft/60")} onDoubleClick={() => p.onOpen(e)} onContextMenu={(ev) => p.onContext(ev, e)}>
                <td><Checkbox checked={picked.has(e.path)} onChange={(v) => toggle(e.path, v)} /></td>
                <td>
                  <button className="flex items-center gap-2.5 text-left" onClick={() => p.onOpen(e)}>
                    {fileIcon(e)}<span className={cx("hover:text-accent", encrypted && "mono text-[12px] text-muted")}>{p.shownName(e)}</span>
                    {desc && <span className="text-muted text-[12px]">{desc}</span>}
                    {p.favorites.has(e.path) && <Star size={13} className="shrink-0 text-warn" fill="currentColor" aria-label={tr("Favorites")} />}
                    {e.encrypted && <span className="rounded-full bg-ok/10 px-2 py-0.5 text-[11px] text-ok">{tr("End-to-end encrypted")}</span>}
                    {e.offline && <span className="rounded-full bg-accent-soft px-2 py-0.5 text-[11px] text-accent" title={tr("Kept in the cloud (cloud tiering): opening it brings it back to the NAS first.")}>{tr("In the cloud")}</span>}
                  </button>
                  {(e.lock || e.openBy?.length || e.labels?.length) && (
                    <div className="mt-1 flex flex-wrap items-center gap-1.5 pl-7">
                      {e.lock && <LockBadge lock={e.lock} onClick={() => p.onLock(e)} />}
                      {e.openBy && <OpenBadge who={e.openBy} />}
                      <LabelChips ids={e.labels} labels={labels} />
                    </div>
                  )}
                </td>
                <td className="text-muted whitespace-nowrap">{e.dir ? "—" : bytes(e.size)}</td>
                <td className="hidden whitespace-nowrap text-muted text-[12.5px] sm:table-cell">{e.modTime ? dateTime(e.modTime) : ""}</td>
                <td className="hidden text-muted 2xl:table-cell" title={e.mode}>{modeWords(e.mode)}</td>
                <td className="text-right whitespace-nowrap">{p.actions?.(e)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
  return (
    <>
      {body}
      <Pager page={page} total={entries.length} onPage={p.onPage} />
    </>
  );
}

/** Page buttons under a large folder ("1 … 4 5 6 … 25"), nothing for a small one. */
export function Pager({ page, total, onPage }: { page: number; total: number; onPage: (p: number) => void }) {
  const count = pageCount(total);
  if (count <= 1) return null;
  const from = page * PAGE_SIZE + 1;
  const to = Math.min(total, (page + 1) * PAGE_SIZE);
  const btn = "flex h-8 min-w-8 items-center justify-center rounded-md px-2 text-[12.5px] transition hover:bg-panel-2 disabled:opacity-40 disabled:hover:bg-transparent";
  return (
    <nav aria-label={tr("Pages")} data-files-pager className="flex flex-wrap items-center justify-between gap-2 border-t border-line px-3 py-2">
      <span className="text-[12px] text-muted">{tr("{0}–{1} of {2}", from, to, total)}</span>
      <div className="flex flex-wrap items-center gap-0.5">
        <button type="button" className={btn} disabled={page === 0} onClick={() => onPage(page - 1)} aria-label={tr("Previous page")} title={tr("Previous page")}><ChevronLeft size={15} /></button>
        {pageButtons(page, count).map((b, i) => b === null
          ? <span key={"gap" + i} className="px-1 text-muted">…</span>
          : <button key={b} type="button" className={cx(btn, b === page && "bg-accent-soft font-medium text-accent")} aria-current={b === page ? "page" : undefined} onClick={() => onPage(b)}>{b + 1}</button>)}
        <button type="button" className={btn} disabled={page >= count - 1} onClick={() => onPage(page + 1)} aria-label={tr("Next page")} title={tr("Next page")}><ChevronRight size={15} /></button>
      </div>
    </nav>
  );
}
