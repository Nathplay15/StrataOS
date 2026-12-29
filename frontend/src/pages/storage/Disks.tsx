import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, ChevronRight, Eraser, FlaskConical, Gauge, HardDrive, Lightbulb, Replace, Stethoscope, Thermometer, Usb } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { Disk, SmartInfo, SmartResult, Volume } from "../../lib/types";
import { ago, bytes } from "../../lib/format";
import { useUI, Badge, Button, Card, Empty, ErrorBox, Modal, Notice, PageHeader, Spinner, Tabs } from "../../components/ui";
import { HealthCard, portLabel, SmartHistory, useSsdWear, WearLine } from "../../components/DiskHealth";
import { tr, locale, srv } from "../../lib/i18n";
import { BurnInBadge, BurnInModal, useBurnIns } from "./BurnIn";
import { ReplaceBanner, ReplaceWizard, type ReplaceSel } from "./ReplaceDisk";
import { missingDiskNames } from "./Volumes";
import { useIntent } from "../../lib/intent";
import { SystemDiskCard, useSysDisk } from "./SystemDisk";
import { SystemSpaceCard } from "../system/SystemSpace";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { DangerDialog } from "../../components/DangerDialog";
import { AppLink } from "../../components/AppLink";
import { ItemMenu } from "./ItemMenu";
import { diskLevel, isExternal } from "./status";
import { DiskAdvanced, kindText, ResultBadge, TestPlans, useSmartResults } from "./TestPlans";

// Disks that belong to a redundancy group: the replacement wizard applies
// (to a system disk only when the system is mirrored).
const replaceable = (d: Disk, mirrored: boolean) => (d.system ? mirrored : ["raid", "zfs", "lvm", "btrfs"].includes(d.usage ?? ""));

const usageLabel: Record<string, [string, "neutral" | "ok" | "warn" | "danger" | "accent"]> = {
  free: [tr("Free"), "ok"],
  system: [tr("System"), "neutral"],
  raid: ["RAID", "accent"],
  lvm: ["LVM", "accent"],
  zfs: ["ZFS", "accent"],
  btrfs: [tr("Btrfs"), "accent"],
  filesystem: [tr("File system"), "warn"],
  partitioned: [tr("Partitioned"), "warn"],
  ceph: ["Ceph", "accent"],
};

const kindLabel: Record<string, string> = { hdd: "HDD", ssd: "SSD", nvme: "NVMe", usb: "USB" };

// Why a disk cannot be wiped or tested right now (the backend refuses too).
function activeUseText(d: Disk): string {
  const by = d.activeBy ?? "";
  switch (d.activeUse) {
    case "raid": return tr("Member of {0}: remove it from the RAID first", by);
    case "lvm": return tr("Used by the LVM volume group {0}: remove it from the group first", by);
    case "zfs": return tr("Member of the imported ZFS pool {0}", by);
    case "mounted": return tr("Mounted on {0}: unmount it first", by);
    case "swap": return tr("Used as swap ({0})", by);
    case "holder": return tr("Used by {0}", by);
    default: return "";
  }
}

function SmartModal({ disk, onClose, onReplace }: { disk: Disk | null; onClose: () => void; onReplace: (d: Disk) => void }) {
  const { data, isLoading, error } = useQuery({
    queryKey: ["smart", disk?.path],
    queryFn: () => api.get<SmartInfo>(`/api/storage/disks/smart${q({ device: disk!.path })}`),
    enabled: !!disk,
  });
  const test = useAction((type: string) => api.post("/api/storage/disks/smart-test", { device: disk!.path, type }), { success: tr("SMART test started") });
  const [tab, setTab] = useState<"now" | "history">("now");
  const mirrored = !!useSysDisk().data?.layout.mirrored;
  return (
    <Modal open={!!disk} onClose={() => { setTab("now"); onClose(); }} title={tr("SMART — {0}", disk?.model || disk?.path)} wide footer={<>
      <Button onClick={() => test.mutate("short")} loading={test.isPending}>{tr("Short test")}</Button>
      <Button onClick={() => test.mutate("long")} loading={test.isPending}>{tr("Extended test")}</Button>
    </>}>
      <Tabs tabs={[{ id: "now", label: tr("Current values") }, { id: "history", label: tr("History") }]} value={tab} onChange={setTab} />
      {tab === "history" && disk ? <SmartHistory device={disk.path} /> : isLoading ? <Spinner /> : error ? <ErrorBox error={error} /> : data && (
        <div className="space-y-5">
          <div className="grid gap-3 sm:grid-cols-4">
            {[
              [tr("Status"), data.passed === null ? tr("Unknown") : !data.passed ? tr("FAILED") : data.warnings?.length ? tr("Watch") : tr("Healthy")],
              [tr("Temperature"), data.temperature ? tr("{0} °C", data.temperature) : "—"],
              [tr("Power-on hours"), data.powerOnHours ? tr("{0} h", data.powerOnHours.toLocaleString(locale)) : "—"],
              [tr("Power cycles"), data.powerCycles || "—"],
            ].map(([k, v]) => (
              <div key={String(k)} className="rounded-xl bg-panel-2 p-3">
                <div className="text-muted text-[12px]">{k}</div>
                <div className={`font-semibold ${v === tr("FAILED") ? "text-danger" : v === tr("Watch") ? "text-warn" : ""}`}>{v}</div>
              </div>
            ))}
          </div>
          <div className="text-[13px] text-muted">{data.model} {" "}{tr("· S/N")}{" "}{data.serial} {" "}{tr("· firmware")}{" "}{data.firmware}</div>
          {data.messages?.map((m) => <div key={m} className="text-warn text-[12.5px]">{m}</div>)}
          {(!!data.warnings?.length || data.passed === false) && (
            <Notice tone="warn">
              {!!data.warnings?.length && <><b>{tr("Signs of wear:")}</b>{" "}{data.warnings.map((w) => srv(w)).join(", ")}. </>}{tr("Check your backups and plan to replace the disk.")}
              {disk && replaceable(disk, mirrored) && <div className="mt-2"><Button size="sm" icon={<Replace size={14} />} onClick={() => onReplace(disk)}>{tr("Replace this disk")}</Button></div>}
            </Notice>
          )}
          {data.attributes.length > 0 && (
            <div className="overflow-x-auto rounded-xl border border-line">
              <table className="table">
                <thead><tr><th>ID</th><th>{tr("Attribute")}</th><th>{tr("Value")}</th><th>{tr("Worst")}</th><th>{tr("Threshold")}</th><th>{tr("Raw")}</th></tr></thead>
                <tbody>
                  {data.attributes.map((a) => (
                    <tr key={a.id} className={a.failed && a.failed !== "-" ? "text-danger" : ""}>
                      <td className="mono">{a.id}</td><td>{a.name.replace(/_/g, " ")}</td><td>{a.value}</td><td>{a.worst}</td><td>{a.thresh}</td><td className="mono">{a.raw}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {data.nvme && (
            <div className="grid gap-2 sm:grid-cols-2">
              {Object.entries(data.nvme).map(([k, v]) => (
                <div key={k} className="flex justify-between rounded-lg bg-panel-2 px-3 py-1.5 text-[12.5px]"><span className="text-muted">{k.replace(/_/g, " ")}</span><span className="mono">{JSON.stringify(v)}</span></div>
              ))}
            </div>
          )}
          {!data.available && <div className="text-muted text-[13px]">{tr("This device does not provide SMART data (virtual disk?).")}</div>}
        </div>
      )}
    </Modal>
  );
}

type DiskTab = "disks" | "plans" | "advanced";

/** Storage › Disks: the disks, their test plans and (advanced mode) the
 *  settings that apply to them. */
export default function Disks() {
  const simple = simpleMode(useUILevel());
  const [tab, setTab] = useState<DiskTab>("disks");
  // The replacement wizard asked from elsewhere (home status, alerts).
  const [asked, setAsked] = useState<ReplaceSel | null>(null);
  useIntent("disks", (i) => { setTab("disks"); setAsked(i.replace); });
  const tabs: { id: DiskTab; label: string }[] = [{ id: "disks", label: tr("Disks") }, { id: "plans", label: tr("Test plans") }];
  if (!simple) tabs.push({ id: "advanced", label: tr("Advanced") });
  return (
    <div>
      <PageHeader title={tr("Disks")} subtitle={tr("Detected physical disks and their health status")} icon={<HardDrive size={20} />} />
      <Tabs tabs={tabs} value={tab === "advanced" && simple ? "disks" : tab} onChange={setTab} />
      {tab === "plans" ? <TestPlans simple={simple} /> : tab === "advanced" && !simple ? <DiskAdvanced /> : <DiskList asked={asked} onAsked={() => setAsked(null)} />}
    </div>
  );
}

/** The newest test of a disk (by serial number, else by path). */
function lastTest(d: Disk, all: SmartResult[] | undefined): SmartResult | undefined {
  return all?.find((r) => (d.serial ? r.serial === d.serial : r.device === d.path));
}

function DiskList({ asked, onAsked }: { asked: ReplaceSel | null; onAsked: () => void }) {
  const { toast } = useUI();
  const qc = useQueryClient();
  const all = useQuery({ queryKey: ["disks"], queryFn: () => api.get<Disk[]>("/api/storage/disks"), refetchInterval: 15000 });
  const { isLoading, error } = all;
  // External (USB) disks have their own page; a link below says how many.
  const data = all.data?.filter((d) => !isExternal(d));
  const external = all.data?.filter(isExternal) ?? [];
  const [smart, setSmart] = useState<Disk | null>(null);
  const [burn, setBurn] = useState<Disk | null>(null);
  const burnIns = useBurnIns();
  const wear = useSsdWear();
  const [replace, setReplace] = useState<ReplaceSel | null>(null);
  const [replaceId, setReplaceId] = useState<string | null>(null);
  const mirrored = !!useSysDisk().data?.layout.mirrored;
  // Simple mode: disks by model and serial number; /dev names and partitions under "Details".
  const simple = simpleMode(useUILevel());
  useEffect(() => {
    if (asked) {
      setReplace(asked);
      onAsked();
    }
  }, [asked, onAsked]);
  const results = useSmartResults();
  const testNow = useAction(({ d, type }: { d: Disk; type: "short" | "long" }) => api.post("/api/storage/disks/smart-test", { device: d.path, type }), { success: tr("SMART test started"), onDone: () => qc.invalidateQueries({ queryKey: ["smart-results"] }) });

  const [wipe, setWipe] = useState<Disk | null>(null);
  // Locate: the bay light blinks (ledctl), else the drive's activity light for a while.
  const [locating, setLocating] = useState<Record<string, boolean>>({});
  const locate = useAction(async ({ d, on }: { d: Disk; on: boolean }) => ({ ...(await api.post<{ method: "led" | "activity"; seconds?: number }>("/api/storage/disks/locate", { device: d.path, on })), d, on }), {
    onDone: ({ d, on, ...r }) => {
      if (!on) { setLocating((m) => ({ ...m, [d.path]: false })); return; }
      if (r.method === "led") {
        setLocating((m) => ({ ...m, [d.path]: true }));
        toast(tr("The light of the bay of {0} is blinking.", d.model || d.name));
      } else {
        toast(tr("The activity light of {0} blinks for {1} seconds.", d.model || d.name, r.seconds ?? 30));
      }
    },
  });

  return (
    <div>
      <ErrorBox error={error} />
      <ReplaceBanner onOpen={setReplaceId} />
      <MissingDisks onReplace={setReplace} />
      <SystemDiskCard />
      <SystemSpaceCard className="mb-5" />
      {external.length > 0 && (
        <AppLink to="/storage/external" className="mb-5 flex items-center gap-3 rounded-[var(--radius-card)] border border-line bg-panel px-4 py-3 text-[13px] hover:bg-panel-2" >
          <Usb size={18} className="text-muted" />
          <span className="flex-1">{external.length === 1 ? tr("1 external disk connected (USB)") : tr("{0} external disks connected (USB)", external.length)}</span>
          <span className="text-accent">{tr("External storage")}</span><ChevronRight size={16} className="text-accent" />
        </AppLink>
      )}
      {isLoading ? <Spinner /> : !data?.length ? <Empty icon={<HardDrive />} title={tr("No disks detected")} /> : (
        <div className="space-y-3" data-disk-rows>
          {data.map((d) => {
            const [ul, ut] = usageLabel[d.usage ?? ""] ?? [d.usage ?? "?", "neutral"];
            const kind = d.kind === "virtual" ? tr("Virtual") : kindLabel[d.kind ?? ""] ?? d.kind;
            const inUse = activeUseText(d);
            // The burn-in test (even read-only) only runs on a free disk.
            const noBurnIn = inUse || (d.usage !== "free" ? tr("Only a free disk can be tested: wipe it first") : "");
            const warnings = (d.warnings ?? []).map((w) => srv(w));
            const level = diskLevel(d);
            return (
              <Card key={d.path} pad={false} data-disk={d.name} data-disk-state={level}>
                <div className="px-4 py-3.5">
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                    <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent"><HardDrive size={19} /></div>
                    <div className="min-w-0 flex-1 basis-40">
                      <div className="truncate font-semibold">{d.model || d.name}</div>
                      {/* Simple mode: where it is plugged in and its serial number wait under "Details". */}
                      {!simple && <div className="truncate text-muted text-[12px]">{[d.path, d.serial || tr("no serial number"), portLabel(d.port)].filter(Boolean).join(" · ")}</div>}
                    </div>
                    <div className="flex flex-wrap items-center gap-1.5" data-disk-chips>
                      {!d.dataOf && <Badge tone={level === "normal" ? "ok" : level === "warning" ? "warn" : "danger"} dot>{level === "normal" ? tr("Normal") : level === "warning" ? tr("Warning") : tr("Danger")}</Badge>}
                      <Badge>{kind}</Badge>
                      <Badge>{bytes(d.size)}</Badge>
                      <Badge><Thermometer size={11} className="-ml-0.5 mr-0.5 inline" />{d.standby ? tr("Standby") : d.temperature ? tr("{0} °C", d.temperature) : "—"}</Badge>
                      <Badge tone={ut}>{ul}{d.usedBy ? ` · ${d.usedBy}` : ""}</Badge>
                      {d.dataOf && <Badge tone="accent">{tr("Data partition of {0}", d.dataOf)}</Badge>}
                      {!simple && d.transport && d.transport.toLowerCase() !== (d.kind ?? "").toLowerCase() && <Badge>{d.transport.toUpperCase()}</Badge>}
                      {locating[d.path] && <Badge tone="accent" dot>{tr("Locating")}</Badge>}
                      {burnIns.data?.running.some((r) => r.device === d.path) ? <Badge tone="accent" dot>{tr("Burn-in test running")}</Badge> : (() => {
                        const last = burnIns.data?.reports.find((r) => d.serial ? r.serial === d.serial : r.device === d.path);
                        return last && <BurnInBadge report={last} onClick={() => setBurn(d)} />;
                      })()}
                    </div>
                    <ItemMenu label={d.model || d.name} actions={[
                      { label: tr("Details"), icon: <Activity size={15} />, hidden: !!d.dataOf, onClick: () => setSmart(d) },
                      { label: tr("Quick test now"), icon: <Stethoscope size={15} />, hidden: !!d.dataOf, onClick: () => testNow.mutate({ d, type: "short" }) },
                      { label: tr("Extended test now"), icon: <Gauge size={15} />, hidden: !!d.dataOf || simple, onClick: () => testNow.mutate({ d, type: "long" }) },
                      { label: locating[d.path] ? tr("Stop locating") : tr("Locate"), icon: <Lightbulb size={15} />, hidden: !!d.dataOf, onClick: () => locate.mutate({ d, on: !locating[d.path] }) },
                      { label: tr("Replace"), icon: <Replace size={15} />, hidden: !!d.dataOf || !replaceable(d, mirrored), onClick: () => setReplace({ disk: d.path }) },
                      { label: tr("Burn-in test"), icon: <FlaskConical size={15} />, hidden: !!d.system || !!d.dataOf, disabled: !!noBurnIn, title: noBurnIn || undefined, onClick: () => setBurn(d) },
                      { label: tr("Erase"), icon: <Eraser size={15} />, danger: true, separator: true, hidden: !!d.system || d.usage === "free" || d.usage === "ceph", disabled: !!inUse, title: inUse || undefined, onClick: () => setWipe(d) },
                    ]} />
                  </div>
                  {!(simple && d.health) && !d.dataOf && (
                    <div className="mt-2 flex flex-wrap gap-1.5">
                      {d.healthy === true && !warnings.length && <Badge tone="ok" dot>{tr("SMART OK")}</Badge>}
                      {d.healthy === true && warnings.length > 0 && <Badge tone="warn" dot title={warnings.join(", ")}>{tr("SMART: warning")}</Badge>}
                      {d.healthy === false && <Badge tone="danger" dot>{tr("SMART failing")}</Badge>}
                      {!simple && d.powerOnHours > 0 && <span className="inline-flex items-center gap-1 text-[12px] text-muted"><Activity size={13} /> {tr("{0} h", d.powerOnHours.toLocaleString(locale))}</span>}
                    </div>
                  )}
                  {!d.dataOf && <HealthCard disk={d} onReplace={replaceable(d, mirrored) ? () => setReplace({ disk: d.path }) : undefined} />}
                  {!simple && d.healthy === true && warnings.length > 0 && (
                    <div className="mt-3 text-[12.5px] text-warn">
                      {tr("Signs of wear: {0}. Check your backups and plan its replacement.", warnings.join(", "))}
                      {replaceable(d, mirrored) && <>{" "}<button className="font-medium text-accent underline-offset-2 hover:underline" onClick={() => setReplace({ disk: d.path })}>{tr("Replace this disk")}</button></>}
                    </div>
                  )}
                  {!d.health && d.healthy === false && replaceable(d, mirrored) && (
                    <div className="mt-3 text-[12.5px] text-danger">
                      {tr("This disk fails its SMART health check.")}{" "}<button className="font-medium text-accent underline-offset-2 hover:underline" onClick={() => setReplace({ disk: d.path })}>{tr("Replace this disk")}</button>
                    </div>
                  )}
                  {(() => {
                    const w = wear.data?.find((x) => x.device === d.path);
                    return w && <WearLine w={w} />;
                  })()}
                  {!d.dataOf && (() => {
                    const t = lastTest(d, results.data);
                    return t && (
                      <div className="mt-3 flex flex-wrap items-center gap-2 text-[12.5px] text-muted" data-last-test>
                        <Stethoscope size={14} /> {t.status === "running" ? tr("{0} running since {1}", kindText(t.kind), ago(t.started)) : tr("Last test: {0}, {1}", kindText(t.kind), ago(t.started))} <ResultBadge r={t} />
                      </div>
                    );
                  })()}
                  {inUse && !simple && <div className="mt-3 text-[12px] text-muted">{tr("In use — wipe and burn-in test unavailable. {0}", inUse)}</div>}
                  {(() => {
                    const parts = d.children && d.children.length > 0 && (
                      <div className="space-y-1">
                        {d.children.map((c) => (
                          <div key={c.path} className="flex justify-between gap-2 text-[12px]">
                            <span className="mono truncate">{c.name}</span>
                            <span className="truncate text-muted">{[c.fsType, c.label, c.mountpoints.join(", ")].filter(Boolean).join(" · ")} · {bytes(c.size)}</span>
                          </div>
                        ))}
                      </div>
                    );
                    if (!simple) return parts && <div className="mt-3 border-t border-line pt-3">{parts}</div>;
                    return (
                      <details className="mt-3 border-t border-line pt-2 text-[12px]" data-disk-details>
                        <summary className="cursor-pointer select-none text-muted">{tr("Details")}</summary>
                        <div className="mt-1.5 space-y-1">
                          {d.port && <div><span className="text-muted">{tr("Plugged into")}</span> {portLabel(d.port)}</div>}
                          {d.model && <div><span className="text-muted">{tr("Model")}</span> {d.model}</div>}
                          <div><span className="text-muted">{tr("Serial number")}</span> <span className="mono">{d.serial || "—"}</span></div>
                          <div className="mono text-muted">{d.path}</div>
                          {inUse && <div className="text-muted">{tr("In use — wipe and burn-in test unavailable. {0}", inUse)}</div>}
                          {parts}
                        </div>
                      </details>
                    );
                  })()}
                </div>
              </Card>
            );
          })}
        </div>
      )}
      <SmartModal disk={smart} onClose={() => setSmart(null)} onReplace={(d) => { setSmart(null); setReplace({ disk: d.path }); }} />
      <ReplaceWizard sel={replace} replacement={replaceId} onClose={() => { setReplace(null); setReplaceId(null); }} />
      <BurnInModal disk={burn} data={burnIns.data} onClose={() => setBurn(null)} />
      <EraseDisk disk={wipe} simple={simple} onClose={() => setWipe(null)} onDone={() => { toast(tr("Disk erased")); qc.invalidateQueries(); }} />
    </div>
  );
}

/** The disks missing from Btrfs volumes: they are not in the list below
 *  (they are gone), so they are named here, with the way to replace them. */
function MissingDisks({ onReplace }: { onReplace: (s: ReplaceSel) => void }) {
  const { data } = useQuery({ queryKey: ["volumes"], queryFn: () => api.get<Volume[]>("/api/storage/volumes"), refetchInterval: 15000 });
  const vols = (data ?? []).filter((v) => v.missing);
  if (!vols.length) return null;
  return (
    <div className="mb-4 space-y-2">
      {vols.map((v) => (
        <Notice key={v.id} tone="warn">
          <div className="flex flex-wrap items-center gap-3">
            <span className="min-w-0 flex-1">
              <b>{tr("Missing disk of the volume {0}", v.name)}</b>{": "}{missingDiskNames(v.missing!)}.{" "}
              {v.missing!.mounted ? tr("The volume works in degraded mode: replace the disk.") : v.missing!.canMount ? tr("Your data is intact: mount the volume in degraded mode (Volumes), then replace the disk.") : tr("The volume keeps no second copy of its data: reconnect that disk.")}
            </span>
            {v.missing!.mounted && <Button size="sm" icon={<Replace size={14} />} onClick={() => onReplace({ group: v.missing!.group })}>{tr("Replace the disk")}</Button>}
          </div>
        </Notice>
      ))}
    </div>
  );
}

/** Erase a disk: warning, then the password again (checked by the server). */
export function EraseDisk({ disk, simple, onClose, onDone }: { disk: Disk | null; simple: boolean; onClose: () => void; onDone: () => void }) {
  return (
    <DangerDialog open={!!disk} onClose={onClose}
      title={tr("Erase the disk {0}?", disk ? (simple ? disk.model || disk.name : `${disk.model || disk.name} (${disk.path})`) : "")}
      consequence={<div className="space-y-2">
        <p>{tr("Everything on this disk ({0}) will be lost: files, partitions and what made it part of a RAID, LVM or ZFS group.", disk ? bytes(disk.size) : "")}</p>
        <p className="text-muted">{tr("This cannot be undone. Copy what you want to keep to another place first.")}</p>
      </div>}
      action={tr("Erase")} accept={tr("I understand that the data will be lost")}
      onConfirm={(password) => api.post("/api/storage/disks/wipe", { device: disk!.path, password })}
      onDone={onDone} />
  );
}
