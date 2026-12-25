// Docker › Settings: update detection, private registries, the engine
// (version, data folder, space), the clean-up, and moving Docker's data
// to another volume.
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Eraser, Settings2 } from "lucide-react";
import { api } from "../../lib/api";
import { bytes } from "../../lib/format";
import { Button, Card, PageHeader } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { DockerGuard } from "./Containers";
import { PruneModal, RegistriesTab } from "./Images";
import { UpdatesBar } from "./updates";
import { DockerDataCard } from "./DockerDataMove";

type Info = { available: boolean; dormant?: boolean; info?: { ServerVersion: string; Driver: string; DockerRootDir: string; Containers: number; Images: number }; df?: { LayersSize?: number } };

export default function Management() {
  const [prune, setPrune] = useState(false);
  const info = useQuery({ queryKey: ["docker-info"], queryFn: () => api.get<Info>("/api/docker/info") });
  const i = info.data?.info;
  const row = (k: string, v: string | number | undefined) => <div className="flex justify-between gap-4 py-1.5"><span className="text-muted">{k}</span><span className="mono truncate text-right">{v ?? "—"}</span></div>;
  return (
    <div>
      <PageHeader title={tr("Settings")} subtitle={tr("Updates, registries and the engine")} icon={<Settings2 size={20} />} />
      <DockerGuard>
        <div className="space-y-4" data-docker-settings>
          <Card title={tr("Updates")}>
            <p className="text-muted mb-3 text-[12.5px]">{tr("The NAS looks for newer images twice a day and tells you in the notifications. Automatic updates are set for each stack, on its page.")}</p>
            <div className="-mb-4"><UpdatesBar /></div>
          </Card>
          <RegistriesTab />
          <Card title={tr("Docker Engine")} actions={<Button size="sm" icon={<Eraser size={14} />} onClick={() => setPrune(true)}>{tr("Clean up")}</Button>}>
            <div className="divide-y divide-line text-[13px]">
              {row(tr("Version"), info.data?.dormant ? tr("Asleep") : i?.ServerVersion)}
              {row(tr("Storage driver"), i?.Driver)}
              {row(tr("Data folder"), i?.DockerRootDir)}
              {row(tr("Space used by images"), info.data?.df?.LayersSize !== undefined ? bytes(info.data.df.LayersSize) : undefined)}
            </div>
          </Card>
        </div>
      </DockerGuard>
      {/* Outside the guard: Docker is stopped during a move. */}
      <div className="mt-4"><DockerDataCard /></div>
      {prune && <PruneModal onClose={() => setPrune(false)} />}
    </div>
  );
}
