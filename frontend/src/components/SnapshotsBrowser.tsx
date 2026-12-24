import { History } from "lucide-react";
import { Button, Modal } from "./ui";
import { SnapshotsView } from "./files/Snapshots";
import { tr } from "../lib/i18n";

/** The previous versions of a folder in a dialog (from Files); the Snapshots window shows the same view. */
export function SnapshotsBrowser({ path, name, admin, onClose }: { path: string; name: string; admin?: boolean; onClose: () => void }) {
  return (
    <Modal open onClose={onClose} wide title={<span className="flex items-center gap-2"><History size={17} />{tr("Previous versions of {0}", name)}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <SnapshotsView path={path} name={name} admin={admin} />
    </Modal>
  );
}
