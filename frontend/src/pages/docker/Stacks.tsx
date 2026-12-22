import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { AppWindow, ArrowDownToLine, Edit3, Package, Play, Plus, RotateCw, Square, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { Stack } from "../../lib/types";
import { ago } from "../../lib/format";
import { Badge, Button, Card, Empty, ErrorBox, Health, PageHeader, Spinner, useUI } from "../../components/ui";
import { DockerGuard } from "./Containers";
import { CustomMetaModal } from "./AppStore";
import { tr, trn } from "../../lib/i18n";
import { UpdateBadge, UpdatesBar, useApplyUpdate, useDockerUpdates } from "./updates";
import { NewStack } from "./NewStack";

export default function Stacks() {
  const { confirm } = useUI();
  const nav = useNavigate();
  const [create, setCreate] = useState(false);
  const [meta, setMeta] = useState<Stack | null>(null);
  const { data, isLoading, error } = useQuery({ queryKey: ["stacks"], queryFn: () => api.get<Stack[]>("/api/docker/stacks"), refetchInterval: 8000 });
  const act = useAction((p: { name: string; action: string }) => api.post(`/api/docker/stacks/${p.name}/${p.action}`));
  const updates = useDockerUpdates();
  const update = useApplyUpdate();
  const del = useAction((p: { name: string; volumes: boolean }) => api.del(`/api/docker/stacks/${p.name}${p.volumes ? "?volumes=1" : ""}`), { success: tr("Stack deleted") });

  return (
    <div>
      <PageHeader title={tr("Compose stacks")} subtitle={tr("Multi-container applications described by a docker-compose file")} icon={<Package size={20} />} actions={<Button variant="primary" icon={<Plus size={15} />} onClick={() => setCreate(true)}>{tr("New stack")}</Button>} />
      <DockerGuard>
        <ErrorBox error={error} />
        <UpdatesBar />
        {isLoading ? <Spinner /> : !data?.length ? (
          <Card><Empty icon={<Package />} title={tr("No stacks")} text={tr("Paste a docker-compose.yaml file to deploy a complete application, or use the App Center.")} action={<Button variant="primary" onClick={() => setCreate(true)}>{tr("Create a stack")}</Button>} /></Card>
        ) : (
          <div className="@container"><div className="grid gap-4 @2xl:grid-cols-2 @4xl:grid-cols-3">
            {data.map((s) => (
              <Card key={s.name} pad={false}>
                <div className="p-5">
                  <div className="flex items-center justify-between gap-2">
                    <button className="flex items-center gap-2.5 font-semibold hover:text-accent" onClick={() => nav(`/docker/stacks/${s.name}`)}><Package size={17} className="text-accent" />{s.name}</button>
                    <Health value={s.status} />
                  </div>
                  <div className="mt-2 flex gap-2 text-[12.5px] text-muted">
                    <span>{trn(s.services, "{1}/{0} container active", "{1}/{0} containers active", s.running)}</span>
                    <span>{tr("· modified")}{" "}{ago(s.modifiedAt)}</span>
                  </div>
                  {updates.data?.stacks[s.name] && <div className="mt-2"><UpdateBadge /></div>}
                  {s.app && <div className="mt-2"><Badge tone="accent">{tr("App Center:")}{" "}{s.app}</Badge></div>}
                  {s.custom && <div className="mt-2"><Badge tone="accent">{tr("My apps:")}{" "}{s.custom.name}</Badge></div>}
                </div>
                <div className="flex flex-wrap justify-end gap-1 border-t border-line bg-panel-2/50 px-3 py-2">
                  {s.status === "stopped" ? (
                    <Button size="sm" variant="ghost" icon={<Play size={14} />} onClick={() => act.mutate({ name: s.name, action: "up" })}>{tr("Start")}</Button>
                  ) : (
                    <>
                      <Button size="sm" variant="ghost" icon={<Square size={14} />} onClick={() => act.mutate({ name: s.name, action: "stop" })}>{tr("Stop")}</Button>
                      <Button size="sm" variant="ghost" icon={<RotateCw size={14} />} onClick={() => act.mutate({ name: s.name, action: "restart" })} />
                    </>
                  )}
                  <Button size="sm" variant={updates.data?.stacks[s.name] ? "primary" : "ghost"} icon={<ArrowDownToLine size={14} />} title={tr("Update images")} onClick={() => update.mutate({ stack: s.name })}>{updates.data?.stacks[s.name] ? tr("Update") : null}</Button>
                  <Button size="sm" variant="ghost" icon={<Edit3 size={14} />} title={tr("Open")} onClick={() => nav(`/docker/stacks/${s.name}`)} />
                  {!s.app && <Button size="sm" variant="ghost" icon={<AppWindow size={14} />} title={s.custom ? tr("App Center details") : tr("Add to My apps")} onClick={() => setMeta(s)} />}
                  <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={async () => {
                    if (await confirm({ title: tr("Delete stack {0}?", s.name), text: tr("Containers and networks will be deleted. Named Docker volumes too; folders mounted from /srv/strata are kept."), danger: true, typeToConfirm: s.name })) del.mutate({ name: s.name, volumes: true });
                  }} />
                </div>
              </Card>
            ))}
          </div></div>
        )}
      </DockerGuard>
      {create && <NewStack onClose={() => setCreate(false)} onCreated={(n) => { setCreate(false); nav(`/docker/stacks/${n}`); }} />}
      {meta && <CustomMetaModal stack={meta.name} initial={meta.custom} onClose={() => setMeta(null)} />}
    </div>
  );
}
