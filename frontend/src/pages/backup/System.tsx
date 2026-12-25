import { LifeBuoy } from "lucide-react";
import { ErrorBox, PageHeader } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { RescueCard } from "../system/Rescue";
import { useSources, volumesOf } from "./shared";

// Backup › System and rescue: the backup of the NAS itself (system disk and
// settings), the rescue USB stick, and bringing a system backup back.

export default function System() {
  const sources = useSources();
  return (
    <div className="[&>.card]:!mt-0">
      <PageHeader title={tr("System and rescue")} subtitle={tr("A backup of the NAS itself and a rescue USB stick, to start again after a broken system disk")} icon={<LifeBuoy size={20} />} />
      <ErrorBox error={sources.error} />
      <RescueCard volumes={volumesOf(sources.data)} />
    </div>
  );
}
