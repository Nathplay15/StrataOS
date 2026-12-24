import { Network } from "lucide-react";
import { PageHeader } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { DockerGuard } from "./Containers";
import { NetworksTab } from "./Images";

/** Docker › Networks: the networks of the engine and the containers on them. */
export default function Networks() {
  return (
    <div>
      <PageHeader title={tr("Networks")} subtitle={tr("Networks the containers are connected to")} icon={<Network size={20} />} />
      <DockerGuard><NetworksTab /></DockerGuard>
    </div>
  );
}
