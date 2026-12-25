import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { DatabaseBackup, Eraser, FolderOpen, Import, Usb } from "lucide-react";
import { api } from "../../lib/api";
import type { Disk, Volume } from "../../lib/types";
import { bytes, pct } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { Badge, Button, Card, Empty, ErrorBox, Notice, PageHeader, Progress, Spinner, useUI } from "../../components/ui";
import { useOpenPage } from "../../components/AppLink";
import { ItemMenu } from "./ItemMenu";
import { EraseDisk } from "./Disks";
import { ImportModal } from "./Volumes";
import { isExternal } from "./status";
import { EjectDialog, type EjectTarget } from "../../components/EjectDialog";
import { postIntent } from "../../lib/intent";

/** USB disks and memory cards: what is on them, back up to them, import or
 *  erase them. They are never used for the storage itself. */
export default function External() {
  const simple = simpleMode(useUILevel());
  const { toast } = useUI();
  const qc = useQueryClient();
  const open = useOpenPage();
  const disks = useQuery({ queryKey: ["disks"], queryFn: () => api.get<Disk[]>("/api/storage/disks"), refetchInterval: 10000 });
  const vols = useQuery({ queryKey: ["volumes"], queryFn: () => api.get<Volume[]>("/api/storage/volumes"), refetchInterval: 10000 });
  const [imp, setImp] = useState(false);
  const [erase, setErase] = useState<Disk | null>(null);
  const [eject, setEject] = useState<EjectTarget | null>(null);
  // Opens Files on the disk (its volume, else its first mounted partition).
  const openFiles = (dir: string) => { postIntent({ page: "files", dir }); open("/files"); };
  const list = (disks.data ?? []).filter(isExternal);
  // A volume made on a USB disk (a backup disk), found by its partitions.
  const volumeOn = (d: Disk) => (vols.data ?? []).find((v) => v.usb && v.devices.some((x) => x === d.path || d.children?.some((c) => c.path === x)));

  return (
    <div>
      <PageHeader title={tr("External storage")} subtitle={tr("USB disks and memory cards connected to the NAS")} icon={<Usb size={20} />} />
      <ErrorBox error={disks.error} />
      {disks.isLoading ? <Spinner /> : !list.length ? (
        <Card><Empty icon={<Usb />} title={tr("No external disk")} text={tr("Plug in a USB disk to back up the NAS to it, or to copy the files it holds.")} /></Card>
      ) : (
        <div className="space-y-4">
          {list.map((d) => {
            const v = volumeOn(d);
            const parts = d.children ?? [];
            const busy = d.activeUse && d.activeUse !== "mounted" ? d.activeBy || d.activeUse : "";
            const filesDir = v?.mounted ? v.mountPoint : parts.flatMap((c) => c.mountpoints).find((m) => m.startsWith("/srv/strata/")) ?? "";
            const label = [d.vendor, d.model].filter(Boolean).join(" ") || d.name;
            return (
              <Card key={d.path} pad={false} data-external={d.serial || d.name}>
                <div className="flex flex-wrap items-start gap-3 px-5 pt-4">
                  <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-[var(--radius-ctl)] bg-accent-soft text-accent"><Usb size={19} /></div>
                  <div className="min-w-[11rem] flex-1">
                    <div className="flex flex-wrap items-center gap-2 text-[15px] font-semibold">{[d.vendor, d.model].filter(Boolean).join(" ") || d.name}{v && <Badge tone="accent">{tr("Backup disk")}</Badge>}</div>
                    <div className="mt-1 text-[12px] text-muted">{[bytes(d.size), d.serial && `${tr("S/N")} ${d.serial}`, !simple && d.path].filter(Boolean).join(" · ")}</div>
                  </div>
                  <div className="ml-auto flex items-center gap-1.5">
                    {filesDir && <Button size="sm" variant="ghost" icon={<FolderOpen size={14} />} onClick={() => openFiles(filesDir)} data-external-files>{tr("Open in Files")}</Button>}
                    <Button size="sm" icon={<Usb size={14} />} onClick={() => setEject({ device: d.path, label })} data-eject>{tr("Eject")}</Button>
                  </div>
                  <ItemMenu label={d.model || d.name} actions={[
                    { label: tr("Back up to this disk"), icon: <DatabaseBackup size={15} />, onClick: () => open("/backup") },
                    { label: tr("Import its files"), icon: <Import size={15} />, hidden: !parts.some((c) => c.fsType && !c.mountpoints.length), onClick: () => setImp(true) },
                    { label: tr("Erase"), icon: <Eraser size={15} />, danger: true, disabled: !!busy || !!d.mountpoints.length || parts.some((c) => c.mountpoints.length > 0), title: busy || tr("In use: stop what uses it first"), onClick: () => setErase(d) },
                  ]} />
                </div>
                <div className="space-y-2 px-5 pb-4 pt-3">
                  {v && v.mounted && <>
                    <Progress value={pct(v.usage.used, v.usage.total)} />
                    <div className="flex justify-between text-[12px] text-muted"><span>{tr("{0} used of {1}", bytes(v.usage.used), bytes(v.usage.total))}</span><span>{tr("{0} free", bytes(v.usage.free))}</span></div>
                  </>}
                  {parts.length === 0 ? <div className="text-[12.5px] text-muted">{d.fsType ? `${d.fsType}${d.label ? ` · ${d.label}` : ""}` : tr("Empty: no partition")}</div> : parts.map((c) => (
                    <div key={c.path} className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--radius-ctl)] bg-field px-3 py-2 text-[12.5px]">
                      <span className="min-w-0 truncate"><b>{c.label || (simple ? tr("Partition") : c.name)}</b> <span className="text-muted">{c.fsType || tr("unknown format")}</span></span>
                      <span className="text-muted">{c.mountpoints.length ? tr("In use") : tr("Not in use")} · {bytes(c.size)}</span>
                    </div>
                  ))}
                </div>
              </Card>
            );
          })}
          <Notice>{tr("External disks are kept for backups and copies: StrataOS never uses them for its storage. Eject a disk before unplugging it.")}</Notice>
        </div>
      )}
      <EjectDialog target={eject} onClose={() => setEject(null)} />
      {imp && <ImportModal onClose={() => setImp(false)} />}
      <EraseDisk disk={erase} simple={simple} onClose={() => setErase(null)} onDone={() => { toast(tr("Disk erased")); qc.invalidateQueries(); }} />
    </div>
  );
}
