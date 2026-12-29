// Dialogs of the Files app: choosing a destination folder ("Copy to…" /
// "Move to…") and what to do with names already taken when pasting.
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowUp, ChevronRight, Copy, Folder, FolderInput, Lock, Share2 } from "lucide-react";
import { api, q } from "../../lib/api";
import type { FileEntry, Share } from "../../lib/types";
import { tr, trn } from "../../lib/i18n";
import { Button, ErrorBox, Modal, Spinner } from "../../components/ui";
import { ROOT, parentOf, type PasteChoice } from "../../components/files/places";

/** Names of the pasted items already present in the destination folder. */
export function takenNames(paths: string[], destination: { name: string }[]): string[] {
  const there = new Set(destination.map((e) => e.name));
  return paths.map((p) => p.slice(p.lastIndexOf("/") + 1)).filter((n) => there.has(n));
}

/** Picks a folder to copy or move the selection to: the shared folders first, then their subfolders. */
export function FolderChooser({ move, count, start, shares, onPick, onClose }: { move: boolean; count: number; start: string; shares: Share[]; onPick: (path: string) => void; onClose: () => void }) {
  const share = (p: string) => shares.filter((s) => p === s.path || p.startsWith(s.path + "/")).sort((a, b) => b.path.length - a.path.length)[0];
  const [at, setAt] = useState(share(start) ? start : ROOT);
  const here = share(at);
  const list = useQuery({
    queryKey: ["files-chooser", at],
    queryFn: () => api.get<{ entries: FileEntry[]; writable: boolean }>(`/api/files${q({ path: at })}`),
    enabled: !!here,
  });
  const folders = here ? (list.data?.entries ?? []).filter((e) => e.dir) : [];
  const up = () => setAt(here && at === here.path ? ROOT : parentOf(at));
  const where = here ? [here.name, ...at.slice(here.path.length + 1).split("/").filter(Boolean)].join(" › ") : tr("Shared folders");
  const title = move ? trn(count, "Move {0} item to…", "Move {0} items to…") : trn(count, "Copy {0} item to…", "Copy {0} items to…");
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2">{move ? <FolderInput size={17} /> : <Copy size={17} />}{title}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!here || !list.data?.writable} onClick={() => onPick(at)}>{move ? tr("Move here") : tr("Copy here")}</Button>
    </>}>
      <div className="mb-2 flex items-center gap-2">
        <Button size="sm" icon={<ArrowUp size={14} />} disabled={!here} onClick={up} title={tr("Parent folder")} aria-label={tr("Parent folder")} />
        <span className="min-w-0 flex-1 truncate text-[13px] font-medium" data-chooser-at>{where}</span>
      </div>
      <ErrorBox error={list.error} />
      <div role="listbox" aria-label={tr("Folders")} className="max-h-[50vh] min-h-40 overflow-y-auto rounded-[var(--radius-ctl)] border border-line p-1">
        {!here ? shares.filter((s) => !s.locked).map((s) => (
          <button key={s.path} type="button" role="option" aria-selected={false} className="menu-item" onClick={() => setAt(s.path)}>
            {s.encrypted ? <Lock size={15} /> : <Share2 size={15} />}<span className="min-w-0 flex-1 truncate">{s.name}</span><ChevronRight size={14} className="text-muted" />
          </button>
        )) : list.isLoading ? <Spinner /> : folders.length === 0 ? (
          <p className="px-3 py-6 text-center text-[13px] text-muted">{tr("No subfolder here.")}</p>
        ) : folders.map((f) => (
          <button key={f.path} type="button" role="option" aria-selected={false} className="menu-item" onClick={() => setAt(f.path)}>
            <Folder size={15} className="text-accent" /><span className="min-w-0 flex-1 truncate">{f.name}</span><ChevronRight size={14} className="text-muted" />
          </button>
        ))}
      </div>
      {here && list.data && !list.data.writable && <p className="mt-2 text-[12.5px] text-warn">{tr("You cannot add files to this folder.")}</p>}
    </Modal>
  );
}

/** Some pasted names are already taken: keep both, skip them, or replace them. */
export function ConflictDialog({ names, folder, bin, onChoose, onClose }: { names: string[]; folder: string; bin: boolean; onChoose: (c: Exclude<PasteChoice, "ask">) => void; onClose: () => void }) {
  return (
    <Modal open onClose={onClose} title={trn(names.length, "{0} name already taken", "{0} names already taken")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button onClick={() => onChoose("skip")}>{tr("Skip them")}</Button>
      <Button onClick={() => onChoose("rename")}>{tr("Keep both")}</Button>
      <Button variant={bin ? "primary" : "danger"} onClick={() => onChoose("replace")}>{tr("Replace")}</Button>
    </>}>
      <p className="text-[13px]">{trn(names.length, "This item already exists in \"{1}\":", "These items already exist in \"{1}\":", folder)}</p>
      <ul className="my-2 max-h-40 overflow-y-auto rounded-[var(--radius-ctl)] bg-panel-2 px-3 py-2 text-[13px]">
        {names.slice(0, 50).map((n) => <li key={n} className="truncate">{n}</li>)}
        {names.length > 50 && <li className="text-muted">{tr("and {0} more", names.length - 50)}</li>}
      </ul>
      <ul className="space-y-1 text-[12.5px] text-muted">
        <li><b className="text-fg">{tr("Keep both")}</b>{" — "}{tr("the pasted item gets a number, for example \"photo (2).jpg\".")}</li>
        <li><b className="text-fg">{tr("Skip them")}</b>{" — "}{tr("the items already there stay as they are.")}</li>
        <li><b className="text-fg">{tr("Replace")}</b>{" — "}{bin ? tr("the items already there go to the recycle bin.") : tr("the items already there are deleted for good: this folder has no recycle bin.")}</li>
      </ul>
    </Modal>
  );
}
