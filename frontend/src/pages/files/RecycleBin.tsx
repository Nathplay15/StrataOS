import type { Me } from "../../lib/types";
import { PageHeader } from "../../components/ui";
import { RecycleBinPage } from "../../components/files/RecycleBin";
import { tr } from "../../lib/i18n";
import { Trash2 } from "lucide-react";
import { useContext } from "react";
import { InWindow } from "../../desktop/context";

/** The Recycle bin app (window or /files/recycle). */
export default function RecycleBin({ me }: { me: Me }) {
  const inWindow = useContext(InWindow);
  return (
    <>
      {!inWindow && <PageHeader title={tr("Recycle bin")} subtitle={tr("Deleted files of your shared folders, ready to come back")} icon={<Trash2 size={20} />} />}
      <RecycleBinPage me={me} />
    </>
  );
}
