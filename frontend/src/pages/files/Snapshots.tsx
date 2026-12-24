import type { Me } from "../../lib/types";
import { PageHeader } from "../../components/ui";
import { SnapshotsPage } from "../../components/files/Snapshots";
import { tr } from "../../lib/i18n";
import { Camera } from "lucide-react";
import { useContext } from "react";
import { InWindow } from "../../desktop/context";

/** The Snapshots app (window or /files/snapshots). */
export default function Snapshots({ me }: { me: Me }) {
  const inWindow = useContext(InWindow);
  return (
    <>
      {!inWindow && <PageHeader title={tr("Snapshots")} subtitle={tr("Earlier states of your shared folders, to browse and restore")} icon={<Camera size={20} />} />}
      <SnapshotsPage me={me} />
    </>
  );
}
