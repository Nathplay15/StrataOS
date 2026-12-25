import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AppWindow, CheckCircle2, CircleSlash, FolderOpen, Usb } from "lucide-react";
import { api, q } from "../lib/api";
import type { EjectPlan } from "../lib/types";
import { srv, tr } from "../lib/i18n";
import { Button, ErrorBox, Modal, Notice, Spinner } from "./ui";

/** The disk to eject: a device (Storage › External storage) or a volume of
 *  the NAS on a USB disk (the external drives menu of the top bar). */
export type EjectTarget = { device?: string; volume?: string; mount?: string; label: string };

/** Eject an external disk (0.24): says what it stops and asks, or why it
 *  cannot be ejected now; then "You can unplug it". */
export function EjectDialog({ target, onClose }: { target: EjectTarget | null; onClose: () => void }) {
  const qc = useQueryClient();
  const [done, setDone] = useState(false);
  const key = { device: target?.device, volume: target?.volume, mount: target?.mount };
  const plan = useQuery({
    queryKey: ["eject-plan", key.device ?? "", key.volume ?? "", key.mount ?? ""],
    queryFn: () => api.get<EjectPlan>(`/api/storage/eject${q(key)}`),
    enabled: !!target && !done,
    staleTime: 0,
    gcTime: 0,
  });
  const eject = useMutation({
    mutationFn: () => api.post("/api/storage/eject", { ...key, confirm: true }),
    onSuccess: () => {
      setDone(true);
      qc.invalidateQueries();
    },
  });
  const close = () => {
    setDone(false);
    eject.reset();
    onClose();
  };
  const p = plan.data;
  return (
    <Modal open={!!target} onClose={close} title={tr("Eject {0}", target?.label ?? "")} footer={done || p?.blocked || plan.error ? (
      <Button variant="primary" onClick={close}>{tr("Close")}</Button>
    ) : (
      <>
        <Button onClick={close}>{tr("Cancel")}</Button>
        <Button variant="primary" icon={<Usb size={15} />} loading={eject.isPending} disabled={!p} onClick={() => eject.mutate()} data-eject-confirm>{p?.uses.length ? tr("Stop them and eject") : tr("Eject")}</Button>
      </>
    )}>
      {done ? (
        <div className="flex flex-col items-center gap-2 py-6 text-center" data-eject-done>
          <CheckCircle2 size={36} className="text-ok" />
          <div className="text-[16px] font-semibold">{tr("You can unplug it")}</div>
          <div className="max-w-sm text-[13px] text-muted">{tr("Its files are closed and the disk is turned off. Plugged in again, it comes back as before: its shared folders too.")}</div>
        </div>
      ) : plan.isLoading ? <Spinner /> : plan.error ? <ErrorBox error={plan.error} /> : p && (
        <div className="space-y-4 text-[13px]">
          {p.blocked ? (
            <div className="flex items-start gap-2 rounded-xl border border-danger/30 bg-danger/10 px-4 py-3 text-danger" data-eject-blocked>
              <CircleSlash size={16} className="mt-0.5 shrink-0" /><span>{srv(p.blocked)}</span>
            </div>
          ) : (
            <p>{tr("Ejecting closes the files of the disk so that it can be unplugged without losing anything.")}</p>
          )}
          {!p.blocked && p.uses.length > 0 && (
            <div>
              <div className="mb-1.5 font-medium">{tr("This stops:")}</div>
              <ul className="space-y-1.5" data-eject-uses>
                {p.uses.map((u) => (
                  <li key={u.kind + u.name} className="flex items-start gap-2 rounded-[var(--radius-ctl)] bg-field px-3 py-2">
                    {u.kind === "share" ? <FolderOpen size={15} className="mt-0.5 shrink-0 text-muted" /> : <AppWindow size={15} className="mt-0.5 shrink-0 text-muted" />}
                    <span>
                      <b>{u.name}</b>{" "}
                      <span className="text-muted">{u.kind === "share" ? tr("shared folder: unavailable until the disk is back") : tr("app: stopped, start it again once the disk is back")}</span>
                    </span>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {!p.blocked && p.waiting.length > 0 && (
            <Notice>{tr("These scheduled backups wait until the disk is plugged in again: {0}", p.waiting.join(", "))}</Notice>
          )}
          <ErrorBox error={eject.error} />
        </div>
      )}
    </Modal>
  );
}
