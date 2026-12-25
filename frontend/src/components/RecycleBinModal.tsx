import { History, Trash2 } from "lucide-react";
import { Button, Modal } from "./ui";
import { RecycleBinView } from "./files/RecycleBin";
import { tr } from "../lib/i18n";

/** The recycle bin of a share in a dialog (from Files); the Recycle bin window shows the same view. */
export function RecycleBinModal({ share, onClose }: { share: string; onClose: () => void }) {
  return (
    <Modal open onClose={onClose} wide title={<span className="flex items-center gap-2"><History size={17} />{tr("Recycle bin")}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <RecycleBinView share={share} actions={({ count, run }) => count > 0 && (
        <div className="mb-3 flex justify-end"><Button size="sm" variant="danger" icon={<Trash2 size={14} />} onClick={run}>{tr("Empty the recycle bin")}</Button></div>
      )} />
    </Modal>
  );
}
