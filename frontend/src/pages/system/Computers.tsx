import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Apple, ArrowLeft, ChevronRight, Download, File, Folder, Laptop, MonitorSmartphone, RotateCcw, Trash2 } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { ago, bytes, cx, dateTime } from "../../lib/format";
import { Badge, Button, Card, Empty, ErrorBox, IconButton, Modal, Notice, PageHeader, Select, Spinner, useUI } from "../../components/ui";
import { tr, srv, trn } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";

type Health = "ok" | "late" | "failing" | "off" | "never";
export type Computer = {
  id: string; kind: "app" | "timemachine"; name: string; user?: string; os?: string; app?: string; model?: string;
  lastBackup?: string; lastRun?: string; size: number; files?: number; folders?: string[]; health: Health; error?: string;
  dest?: string; share?: string; online?: boolean; lastSeen?: string; restore?: boolean; paired: boolean;
};
type RestoreReq = { id: string; device: string; path: string; by: string; created: string; status: "pending" | "sent" | "done" | "failed"; message?: string; done?: string };
type ComputersState = { computers: Computer[]; other: Computer[]; alertDays: number; restores: RestoreReq[] };
type Entry = { name: string; path: string; dir: boolean; size: number; mtime: string };

const healthTone = { ok: "ok", late: "danger", failing: "warn", off: "neutral", never: "neutral" } as const;
const healthLabel = (h: Health, days: number) => ({
  ok: tr("Backed up"),
  late: days ? trn(days, "No backup for more than {0} day", "No backup for more than {0} days") : tr("Late"),
  failing: tr("Last backup failed"),
  off: tr("Backup turned off on the computer"),
  never: tr("Never backed up"),
})[h];

export const useComputers = () => useQuery({ queryKey: ["computers"], queryFn: () => api.get<ComputersState>("/api/computers"), refetchInterval: 30000 });

/** Browse a computer's backup and restore a file to it (or download it). */
function RestoreModal({ c, onClose }: { c: Computer; onClose: () => void }) {
  const [path, setPath] = useState("");
  const list = useQuery({ queryKey: ["computer-files", c.id, path], queryFn: () => api.get<{ entries: Entry[] }>(`/api/computers/${c.id}/files${q({ path })}`) });
  const [asked, setAsked] = useState<string[]>([]);
  const ask = useAction((p: string) => api.post(`/api/computers/${c.id}/restore`, { path: p }).then(() => p), { onDone: (p) => setAsked((a) => [...a, p]) });
  const crumbs = path ? path.split("/") : [];
  return (
    <Modal open onClose={onClose} wide title={tr("Restore to {0}", c.name)} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <div className="space-y-3">
        {c.restore ? (
          <Notice>{c.online ? tr("The computer is on: the file comes back within a few minutes, where it was. If a file with that name is there, the restored one is put next to it.") : tr("The computer is off or away: the file comes back the next time it connects to the NAS, where it was.")}</Notice>
        ) : (
          <Notice tone="warn">{c.paired ? tr("The StrataOS app of this computer cannot restore files asked from the NAS (it is too old): update it, or download the file and copy it to the computer.") : tr("This computer is no longer paired with the NAS: download the file and copy it to the computer.")}</Notice>
        )}
        <div className="flex flex-wrap items-center gap-1 text-[12.5px]">
          <button type="button" className="text-accent" onClick={() => setPath("")}>{c.name}</button>
          {crumbs.map((p, i) => (
            <span key={i} className="flex items-center gap-1"><ChevronRight size={13} className="text-muted" /><button type="button" className="text-accent" onClick={() => setPath(crumbs.slice(0, i + 1).join("/"))}>{p}</button></span>
          ))}
        </div>
        <ErrorBox error={list.error || ask.error} />
        {list.isLoading ? <Spinner /> : !list.data?.entries.length ? <Empty icon={<Folder />} title={tr("Empty folder")} /> : (
          <div className="divide-y divide-line rounded-xl border border-line">
            {path && <button type="button" className="flex w-full items-center gap-2 px-3 py-2 text-left text-[13px] hover:bg-panel-2" onClick={() => setPath(crumbs.slice(0, -1).join("/"))}><ArrowLeft size={15} />{tr("Back")}</button>}
            {list.data.entries.map((e) => (
              <div key={e.path} className="flex items-center gap-2 px-3 py-2 text-[13px]">
                {e.dir ? <Folder size={16} className="shrink-0 text-accent" /> : <File size={16} className="shrink-0 text-muted" />}
                {e.dir ? <button type="button" className="min-w-0 flex-1 truncate text-left hover:text-accent" onClick={() => setPath(e.path)}>{e.name}</button> : <span className="min-w-0 flex-1 truncate">{e.name}</span>}
                <span className="hidden text-muted text-[11.5px] sm:inline">{e.dir ? "" : bytes(e.size) + " · "}{dateTime(e.mtime)}</span>
                {c.restore && (asked.includes(e.path) ? <Badge tone="ok">{tr("Asked")}</Badge> : <Button size="sm" variant="ghost" icon={<RotateCcw size={14} />} loading={ask.isPending && ask.variables === e.path} onClick={() => ask.mutate(e.path)}>{tr("Restore")}</Button>)}
                {!e.dir && <IconButton title={tr("Download")} onClick={() => { window.location.href = `/api/computers/${c.id}/download${q({ path: e.path })}`; }}><Download size={15} /></IconButton>}
              </div>
            ))}
          </div>
        )}
      </div>
    </Modal>
  );
}

function ComputerCard({ c, days, onRestore, onForget }: { c: Computer; days: number; onRestore: () => void; onForget: () => void }) {
  const mac = c.kind === "timemachine";
  return (
    <Card pad={false}>
      <div className="p-5">
        <div className="flex items-start gap-3">
          <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent">{mac ? <Apple size={18} /> : <Laptop size={18} />}</div>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2 font-semibold">{c.name}{c.online && <Badge tone="ok" dot>{tr("Online")}</Badge>}</div>
            <div className="text-muted text-[12px]">{[c.user, c.os || c.model, mac ? tr("Time Machine") : tr("StrataOS app")].filter(Boolean).join(" · ")}</div>
          </div>
          <Badge tone={healthTone[c.health]}>{healthLabel(c.health, days)}</Badge>
        </div>
        <div className="mt-3 space-y-1 text-[12.5px]">
          <div><span className="text-muted">{tr("Last backup")}{" "}</span>{c.lastBackup ? `${ago(c.lastBackup)} (${dateTime(c.lastBackup)})` : tr("never")}</div>
          <div><span className="text-muted">{tr("Size")}{" "}</span>{bytes(c.size)}{c.files ? ` · ${trn(c.files, "{0} file", "{0} files")}` : ""}</div>
          {!!c.folders?.length && <div className="truncate"><span className="text-muted">{tr("Folders")}{" "}</span>{c.folders.join(", ")}</div>}
          {c.share && <div className="truncate"><span className="text-muted">{tr("On the NAS")}{" "}</span>{c.share}</div>}
          {c.error && <div className="rounded-lg bg-warn/10 px-3 py-1.5 text-warn">{srv(c.error)}</div>}
        </div>
      </div>
      <div className="flex flex-wrap items-center justify-end gap-1 border-t border-line bg-panel-2/50 px-3 py-2">
        {mac ? <span className="mr-auto text-muted text-[11.5px]">{tr("Restore from the Mac: Time Machine, or Migration Assistant for a new Mac.")}</span> : <>
          <Button size="sm" variant="ghost" icon={<RotateCcw size={14} />} onClick={onRestore}>{c.restore ? tr("Restore a file") : tr("Download a file")}</Button>
          <IconButton title={tr("Forget")} className="hover:!text-danger" onClick={onForget}><Trash2 size={15} /></IconButton>
        </>}
      </div>
    </Card>
  );
}

const statusText = { pending: tr("Waiting for the computer"), sent: tr("In progress on the computer"), done: tr("Restored"), failed: tr("Failed") };

export default function Computers() {
  const { confirm } = useUI();
  const simple = simpleMode(useUILevel());
  const { data, isLoading, error } = useComputers();
  const [open, setOpen] = useState<Computer | null>(null);
  const setDays = useAction((d: number) => api.put("/api/computers/settings", { alertDays: d }));
  const forget = useAction((id: string) => api.del(`/api/computers/${id}`), { success: tr("Computer forgotten (its backup stays on the NAS)") });
  const names = new Map((data?.computers ?? []).map((c) => [c.id.replace(/^app-/, ""), c.name]));
  return (
    <div>
      <PageHeader title={tr("Computers")} subtitle={tr("The computers that back up to this NAS: last backup, size, health, and files brought back to them")} icon={<MonitorSmartphone size={20} />}
        actions={<Link to="/backup"><Button icon={<ArrowLeft size={15} />}>{tr("Backup")}</Button></Link>} />
      <ErrorBox error={error} />
      {isLoading ? <Spinner /> : data && (<>
        <Card className="mb-4">
          <div className="flex flex-wrap items-center gap-3 text-[13px]">
            <span className="min-w-0 flex-1">{tr("Alert me when a computer has not backed up for")}</span>
            <Select aria-label={tr("Alert delay")} className="!w-44" value={String(data.alertDays)} onChange={(e) => setDays.mutate(+e.target.value)}>
              {[3, 7, 14, 30].map((d) => <option key={d} value={d}>{trn(d, "{0} day", "{0} days")}</option>)}
              <option value="0">{tr("Never")}</option>
            </Select>
          </div>
        </Card>
        {!data.computers.length ? (
          <Card><Empty icon={<Laptop />} title={tr("No computer backs up here yet")} text={tr("On a PC or a Mac: install the StrataOS app, sign in to this NAS, then turn on “Back up this computer”. A Mac can also use Time Machine (Backup → Time Machine).")} /></Card>
        ) : (
          <div className="@container"><div className="grid gap-4 @3xl:grid-cols-2">
            {data.computers.map((c) => <ComputerCard key={c.id} c={c} days={data.alertDays} onRestore={() => setOpen(c)} onForget={async () => { if (await confirm({ title: tr("Forget {0}?", c.name), text: tr("It leaves this list until its app reports again. Its backup stays on the NAS."), danger: true })) forget.mutate(c.id); }} />)}
          </div></div>
        )}
        {data.restores.length > 0 && (
          <Card className="mt-6" title={tr("Files brought back to the computers")}>
            <div className="space-y-1.5 text-[12.5px]">
              {data.restores.slice(0, 10).map((r) => (
                <div key={r.id} className="flex flex-wrap items-center gap-2">
                  <Badge tone={r.status === "done" ? "ok" : r.status === "failed" ? "danger" : "accent"}>{statusText[r.status]}</Badge>
                  <span className="min-w-0 flex-1 truncate" title={r.path}>{r.path.split("/").pop()} → {names.get(r.device) ?? ""}</span>
                  <span className="text-muted">{ago(r.done || r.created)}{r.message ? ` · ${srv(r.message)}` : ""}</span>
                </div>
              ))}
            </div>
          </Card>
        )}
        {data.other.length > 0 && (
          <Card className="mt-6" title={tr("Other computers with the StrataOS app")}>
            <p className="mb-2 text-muted text-[12.5px]">{tr("They are paired with the NAS but report no backup: the backup is not turned on there, or the app needs an update.")}</p>
            <div className="space-y-1 text-[12.5px]">
              {data.other.map((c) => (
                <div key={c.id} className={cx("flex flex-wrap items-center gap-2")}>
                  <Laptop size={14} className="text-muted" /><span className="font-medium">{c.name}</span>
                  <span className="text-muted">{[c.user, c.os, !simple && c.app ? `app ${c.app}` : ""].filter(Boolean).join(" · ")}{c.lastSeen ? ` · ${tr("seen {0}", ago(c.lastSeen))}` : ""}</span>
                </div>
              ))}
            </div>
          </Card>
        )}
      </>)}
      {open && <RestoreModal c={open} onClose={() => setOpen(null)} />}
    </div>
  );
}

/** The Computers line of the Backup page. */
export function ComputersSummary() {
  const { data } = useComputers();
  if (!data) return null;
  const late = data.computers.filter((c) => c.health === "late" || c.health === "failing").length;
  return (
    <Link to="/backup/computers" className="mb-6 flex items-center gap-3 rounded-2xl border border-line bg-panel px-5 py-3.5 transition hover:border-accent/50">
      <MonitorSmartphone size={18} className="shrink-0 text-accent" />
      <span className="min-w-0 flex-1 text-[13px]">
        <span className="font-medium">{tr("Computers")}</span>{" · "}
        <span className="text-muted">{data.computers.length ? trn(data.computers.length, "{0} computer backs up to this NAS", "{0} computers back up to this NAS") : tr("No computer backs up here yet")}</span>
      </span>
      {late > 0 && <Badge tone="warn">{trn(late, "{0} needs attention", "{0} need attention")}</Badge>}
      <ChevronRight size={16} className="text-muted" />
    </Link>
  );
}
