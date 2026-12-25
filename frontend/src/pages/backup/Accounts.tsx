import { Cloud } from "lucide-react";
import { ErrorBox, PageHeader } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { SaaSBackupCard } from "../system/SaaSBackup";
import { useSources, volumesOf } from "./shared";

// Backup › Online accounts: Microsoft 365 and Google accounts backed up to the NAS.

export default function Accounts() {
  const sources = useSources();
  return (
    <div className="[&>.card]:!mt-0">
      <PageHeader title={tr("Online accounts")} subtitle={tr("Mail, files and calendars of Microsoft 365 and Google accounts, kept on the NAS")} icon={<Cloud size={20} />} />
      <ErrorBox error={sources.error} />
      <SaaSBackupCard volumes={volumesOf(sources.data)} />
    </div>
  );
}
