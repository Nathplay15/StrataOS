import { useRef, useState, type ReactNode } from "react";
import { ArchiveRestore, ArrowLeftRight, ChevronDown, Cloud, Download, FolderInput, HardDrive, LifeBuoy, Laptop, Layers, Plus } from "lucide-react";
import type { BackupTask } from "../../lib/types";
import { Button, MenuItem, Popover } from "../../components/ui";
import { RestoreWizard } from "../../components/RestoreWizard";
import { useOpenPage } from "../../components/AppLink";
import { tr } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { Editor, type EditorStart } from "./Editor";
import { useSources } from "./shared";

// The dialogs the Backup pages open: a new or edited task, and the restore
// wizard; with the Create ▾ and Restore ▾ menus of the toolbar.

type EditState = { task: BackupTask | null; start?: EditorStart; preset?: Partial<BackupTask> };

export function useBackupDialogs() {
  const sources = useSources();
  const [edit, setEdit] = useState<EditState | undefined>(undefined);
  const [restore, setRestore] = useState<{ source?: string } | null>(null);
  const element = (
    <>
      {edit && sources.data && <Editor initial={edit.task} start={edit.start} preset={edit.task ? undefined : edit.preset} sources={sources.data} onClose={() => setEdit(undefined)} />}
      {restore && <RestoreWizard initialSource={restore.source} onClose={() => setRestore(null)} />}
    </>
  );
  return {
    ready: !!sources.data,
    sources,
    /** A new task: the plain choices, one of them, every kind, or a preset (3-2-1 assistant). */
    create: (start?: EditorStart, preset?: Partial<BackupTask>) => setEdit({ task: null, start, preset }),
    edit: (task: BackupTask) => setEdit({ task }),
    restore: (source?: string) => setRestore({ source }),
    element,
  };
}

export type BackupDialogs = ReturnType<typeof useBackupDialogs>;

function Menu({ label, icon, variant, disabled, children }: { label: string; icon: ReactNode; variant?: "primary"; disabled?: boolean; children: (close: () => void) => ReactNode }) {
  const ref = useRef<HTMLSpanElement>(null);
  const [open, setOpen] = useState(false);
  return (
    <>
      <span ref={ref} className="inline-flex">
        <Button variant={variant} icon={icon} disabled={disabled} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
          {label}<ChevronDown size={14} className="-mr-1 opacity-70" />
        </Button>
      </span>
      {open && <Popover anchor={ref} onClose={() => setOpen(false)} label={label} className="w-72 p-1.5">{children(() => setOpen(false))}</Popover>}
    </>
  );
}

/** Create ▾: the kinds of backup in plain words, and the import of another NAS. */
export function CreateMenu({ d }: { d: BackupDialogs }) {
  const simple = simpleMode(useUILevel());
  const open = useOpenPage();
  return (
    <Menu label={tr("New backup")} icon={<Plus size={15} />} variant="primary" disabled={!d.ready}>
      {(close) => {
        const go = (f: () => void) => () => { close(); f(); };
        return (
          <>
            <MenuItem icon={<HardDrive size={15} />} onClick={go(() => d.create("usb"))}>{tr("To a USB disk")}</MenuItem>
            <MenuItem icon={<Cloud size={15} />} onClick={go(() => d.create("cloud"))}>{tr("To the cloud or another NAS")}</MenuItem>
            <MenuItem icon={<Download size={15} />} onClick={go(() => d.create("full", { kind: "rsync", sourceType: "ssh", destType: "local", port: 22, versions: true, keepLast: 14, keepDays: 0 }))}>{tr("Back up another NAS")}</MenuItem>
            {!simple && <MenuItem icon={<ArrowLeftRight size={15} />} onClick={go(() => d.create("full", syncPreset))}>{tr("Two-way sync")}</MenuItem>}
            <MenuItem icon={<Layers size={15} />} onClick={go(() => d.create("full"))}>{tr("Other types")}</MenuItem>
            <div className="my-1 border-t border-line" />
            <MenuItem icon={<FolderInput size={15} />} onClick={go(() => open("/migration"))}>{tr("Import from another NAS")}</MenuItem>
          </>
        );
      }}
    </Menu>
  );
}

/** The first values of a two-way sync (the editor then shows its fields). */
export const syncPreset: Partial<BackupTask> = { kind: "sync", sourceType: "", destType: "sftp", port: 22, sources: [], destPath: "", versions: false, keepLast: 7, keepDays: 0 };

/** Restore ▾ ("Restore…"): files from a backup or a version, the whole NAS
 *  from its system backup, or the files of a computer. */
export function RestoreMenu({ d }: { d: BackupDialogs }) {
  const open = useOpenPage();
  return (
    <Menu label={tr("Restore…")} icon={<ArchiveRestore size={15} />}>
      {(close) => {
        const go = (f: () => void) => () => { close(); f(); };
        return (
          <>
            <MenuItem icon={<ArchiveRestore size={15} />} onClick={go(() => d.restore())}>{tr("From a backup or a version")}</MenuItem>
            <MenuItem icon={<LifeBuoy size={15} />} onClick={go(() => open("/backup/system"))}>{tr("The NAS itself (system backup, rescue stick)")}</MenuItem>
            <MenuItem icon={<Laptop size={15} />} onClick={go(() => open("/backup/computers"))}>{tr("A computer's files")}</MenuItem>
          </>
        );
      }}
    </Menu>
  );
}
