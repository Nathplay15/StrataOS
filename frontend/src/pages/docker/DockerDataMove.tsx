// Moving Docker's data (images, containers, volumes) and the apps' data
// folders to another volume: the card of Docker › Settings, the dialog
// (also opened from the App Center settings), and the old copy left by a
// move (deleted with the password typed again).
import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { CheckCircle2, FolderInput, HardDrive, Loader2, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { bytes } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { Badge, Button, Card, ErrorBox, Field, Modal, Notice, Select } from "../../components/ui";
import { DangerDialog } from "../../components/DangerDialog";
import { SYSTEM_TARGET, defaultTarget, estimateMinutes, moveTargets, oldCopySize, volumeName, type DockerData, type DockerMovePlan } from "./dockerData";

export function useDockerData(enabled = true) {
  return useQuery({
    queryKey: ["docker-data"],
    queryFn: () => api.get<DockerData>("/api/docker/data"),
    enabled,
    refetchInterval: (q) => (q.state.data?.moving || q.state.data?.deleting ? 3000 : false),
  });
}

/** The move dialog. `apps`: worded for the App Center (no engine name). */
export function DockerMoveDialog({ open, onClose, apps = false }: { open: boolean; onClose: () => void; apps?: boolean }) {
  const data = useDockerData(open).data;
  const simple = simpleMode(useUILevel());
  const [to, setTo] = useState("");
  useEffect(() => {
    if (open && data && !to) setTo(defaultTarget(data, apps));
  }, [open, data, to, apps]);
  useEffect(() => {
    if (!open) setTo("");
  }, [open]);
  const targets = data ? moveTargets(data, apps) : [];
  const toSystem = to === SYSTEM_TARGET;
  const check = useQuery({
    queryKey: ["docker-data-check", to],
    queryFn: () => api.post<DockerMovePlan>("/api/docker/data/check", { volume: to }),
    enabled: open && !!to && !data?.moving,
    retry: false,
    staleTime: 0,
    gcTime: 0,
  });
  const move = useAction((v: string) => api.post("/api/docker/data/move", { volume: v }), { onDone: onClose });
  const plan = check.data;
  const stacks = plan?.stacks ?? [];
  return (
    <Modal open={open} onClose={onClose} title={apps ? tr("Move the apps to another volume") : tr("Move Docker's data")} footer={
      <>
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" icon={<FolderInput size={14} />} loading={move.isPending} disabled={!to || !plan || check.isFetching} onClick={() => move.mutate(to)} data-docker-move-start>{tr("Move")}</Button>
      </>
    }>
      <div className="space-y-3 text-[13px]" data-docker-move-dialog>
        <p>{apps
          ? tr("The apps stop during the move. Their data is copied to the new volume and checked file by file, then they start again from there. If anything goes wrong, everything is put back as it was. The old copy stays until you delete it.")
          : tr("Docker and the apps stop during the move. Images, containers, volumes and the apps' data folders are copied to the new volume and checked file by file, then Docker and the apps that were running start again from there. If anything goes wrong, everything is put back as it was. The old copy stays until you delete it.")}</p>
        {targets.length === 0 ? (
          <Notice>{tr("Everything is already on the only data volume: add another volume to move it.")}</Notice>
        ) : (
          <Field label={apps ? tr("New volume") : tr("Move to")}>
            <Select value={to} onChange={(e) => setTo(e.target.value)} data-docker-move-volume>
              {targets.map((v) => <option key={v.path} value={v.path}>{tr("{0} ({1} free)", v.system ? tr("System disk") : v.name, bytes(v.free))}</option>)}
            </Select>
          </Field>
        )}
        {toSystem && (
          <Notice tone="warn">
            <div data-docker-move-system>{tr("The system disk is usually small. Docker's images and containers can fill it, and a full system disk stops the NAS from working properly. Move them back only if you are removing their volume, or if the system disk has plenty of room.")}</div>
          </Notice>
        )}
        {check.isFetching && <p className="text-muted flex items-center gap-2"><Loader2 size={14} className="animate-spin" />{tr("Measuring the data to move…")}</p>}
        {!check.isFetching && check.error ? <ErrorBox error={check.error} /> : null}
        {!check.isFetching && plan && (
          <div className="space-y-2" data-docker-move-plan>
            <p className="text-ok flex items-start gap-1.5" data-docker-move-room><CheckCircle2 size={15} className="mt-0.5 shrink-0" />{plan.system
              ? tr("Needs {0}, the system disk has {1} free.", bytes(plan.need), bytes(plan.free))
              : tr("Needs {0}, the volume has {1} free.", bytes(plan.need), bytes(plan.free))}</p>
            {plan.system && plan.appsVolume && data && (
              <p className="text-ok flex items-start gap-1.5" data-docker-move-apps-room><CheckCircle2 size={15} className="mt-0.5 shrink-0" />{tr("The apps' data goes to the volume {0}, where new apps go: needs {1}, the volume has {2} free.", volumeName(data, plan.appsVolume), bytes(plan.appsNeed ?? 0), bytes(plan.appsFree ?? 0))}</p>
            )}
            <Notice tone="warn">
              <div className="space-y-1" data-docker-move-estimate>
                <div>{tr("The apps stop for about {0} minutes.", estimateMinutes(plan.estimate))}</div>
                {stacks.length > 0 && <div>{tr("Apps that stop: {0}", stacks.join(", "))}{!simple && plan.others > 0 ? " " + tr("and {0} other containers", plan.others) : ""}</div>}
              </div>
            </Notice>
            {!simple && (
              <div className="text-muted space-y-0.5 text-[12px]">
                {plan.to && <div className="mono break-all">{plan.from} → {plan.to}</div>}
                {(plan.apps ?? []).map((a) => <div key={a.from} className="mono break-all">{a.from} → {a.to}</div>)}
              </div>
            )}
            {(plan.backups ?? []).length > 0 && (
              <Notice>{tr("These backup tasks copy folders that move: point them at the new place afterwards: {0}", (plan.backups ?? []).join(", "))}</Notice>
            )}
          </div>
        )}
        <ErrorBox error={move.error} />
      </div>
    </Modal>
  );
}

/** The old copy a move left, with its delete button (password asked again). */
export function DockerOldCopy({ data, apps = false }: { data: DockerData; apps?: boolean }) {
  const [open, setOpen] = useState(false);
  const drop = useAction((password: string) => api.del("/api/docker/data/old-copy", { password }));
  if (data.oldCopy.length === 0) return null;
  const size = bytes(oldCopySize(data));
  return (
    <Notice>
      <div className="min-w-0 space-y-1.5" data-docker-oldcopy>
        <div>{apps
          ? tr("The previous copy of the apps' data is still kept ({0}). Delete it once you have checked your apps in their new place.", size)
          : tr("The previous copy of Docker's data is still kept ({0}). Delete it once you have checked your apps in their new place.", size)}</div>
        <div className="mono text-muted break-all text-[12px]">{data.oldCopy.map((c) => c.path).join(", ")}</div>
        <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={13} />} loading={drop.isPending || data.deleting} onClick={() => setOpen(true)} data-docker-oldcopy-delete>{tr("Delete the old copy")}</Button>
      </div>
      <DangerDialog open={open} onClose={() => setOpen(false)}
        title={tr("Delete the old copy?")}
        consequence={tr("{0} of old data is deleted for good. The data in use is not touched.", size)}
        action={tr("Delete")}
        onConfirm={(password) => drop.mutateAsync(password)} />
    </Notice>
  );
}

/** Docker › Settings: where Docker keeps its data, and moving it. */
export function DockerDataCard() {
  const q = useDockerData();
  const [open, setOpen] = useState(false);
  const d = q.data;
  if (!d?.installed) return null;
  const onSystem = !d.rootVolume;
  const targets = moveTargets(d);
  return (
    <Card title={tr("Where Docker keeps its data")} data-docker-data actions={
      targets.length > 0 && <Button size="sm" icon={<FolderInput size={14} />} disabled={d.moving} onClick={() => setOpen(true)} data-docker-move>{targets.every((v) => v.system) ? tr("Move back to the system disk") : tr("Move to another volume")}</Button>
    }>
      <div className="space-y-3 text-[13px]">
        <div className="flex flex-wrap items-center gap-2">
          <HardDrive size={15} className="text-muted" />
          <span>{onSystem ? tr("Images, containers and volumes are on the system disk.") : tr("Images, containers and volumes are on the volume {0}.", volumeName(d, d.rootVolume))}</span>
          {onSystem && <Badge tone="warn">{tr("System disk")}</Badge>}
        </div>
        <div className="mono text-muted break-all text-[12px]" data-docker-root>{d.root}</div>
        {d.appsVolume && <p>{tr("New apps keep their data on the volume {0}.", volumeName(d, d.appsVolume))}</p>}
        {d.apps.length > 0 && (
          <details className="text-[12.5px]">
            <summary className="cursor-pointer">{tr("{0} app data folders", d.apps.length)}</summary>
            <ul className="mono text-muted mt-1 space-y-0.5 break-all text-[12px]">
              {d.apps.map((a) => <li key={a.from}>{a.from} <span className="font-sans">({a.stacks.join(", ")})</span></li>)}
            </ul>
          </details>
        )}
        {onSystem && targets.length > 0 && <p className="text-muted text-[12.5px]">{tr("Moving them to a data volume leaves room on the system disk and keeps them with the rest of your data.")}</p>}
        {d.moving && <Notice>{tr("Docker's data is being moved to another volume: the apps start again at the end.")}</Notice>}
        <DockerOldCopy data={d} />
      </div>
      <DockerMoveDialog open={open} onClose={() => setOpen(false)} />
    </Card>
  );
}

/** App Center settings: where the apps are kept, with the move button. */
export function AppsPlace({ onMove }: { onMove: () => void }) {
  const d = useDockerData().data;
  if (!d?.installed) return null;
  const where = d.appsVolume ? volumeName(d, d.appsVolume) : "";
  return (
    <div data-apps-place>
      <div className="mb-1 text-[13px] font-medium">{tr("Where the apps are kept")}</div>
      <p className="text-muted text-[12.5px]">{where ? tr("The apps and their data are on the volume {0}.", where) : tr("The apps and their data are on the system disk.")}</p>
      {d.moving && <p className="text-muted mt-1 text-[12.5px]">{tr("The apps are being moved to another volume: they start again at the end.")}</p>}
      {moveTargets(d, true).length > 0 && <Button size="sm" className="mt-2" icon={<FolderInput size={13} />} disabled={d.moving} onClick={onMove} data-apps-move>{tr("Move the apps to another volume")}</Button>}
      {d.oldCopy.length > 0 && <div className="mt-2"><DockerOldCopy data={d} apps /></div>}
    </div>
  );
}
