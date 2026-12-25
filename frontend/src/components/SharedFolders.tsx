import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Edit3, KeyRound, Lock, Monitor, Plus, Share2, Trash2, Unlock } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Share } from "../lib/types";
import { bytes, cx } from "../lib/format";
import { lang, tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { permWords, whoLabel } from "../lib/shares";
import { Badge, Button, Card, Empty, ErrorBox, MenuItem, Modal, Progress, Spinner, useUI } from "./ui";
import { ConnectShare } from "./ConnectShare";
import { RowMenu } from "./RowMenu";
import { ShareModal, type ShareTab } from "./ShareModal";
import { UnlockModal } from "./UnlockModal";

/** The volume a share is on, from its path (/srv/strata/<volume>/<name>). */
const volumeOf = (s: Share) => s.path.split("/")[3] ?? s.path;

/** Who can open a share, in a few words. */
export const permSummary = (s: Share) =>
  s.guest ? tr("Guest access: everyone, without a password") : Object.entries(s.permissions).length === 0 ? tr("Read-only for all users") : Object.entries(s.permissions).map(([k, v]) => `${whoLabel(k)}: ${permWords(v)}`).join(" · ");

/** Shared folder management: the list (name, volume, size and quota, who can
 *  open it) with a "…" menu per folder, and the create / edit / unlock
 *  dialogs. Shown by the Shared folders page of the Control Panel and by
 *  Files (Manage › Shared folders). Administrators only. */
export function SharedFolders({ className }: { className?: string }) {
  const { confirm } = useUI();
  const [edit, setEdit] = useState<{ share: Share | null; tab?: ShareTab } | undefined>(undefined);
  const [unlocking, setUnlocking] = useState<string | null>(null);
  const [connect, setConnect] = useState<string | null>(null);
  const simple = simpleMode(useUILevel());
  const { data, isLoading, error } = useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares") });
  const lock = useAction((n: string) => api.post(`/api/shares/${encodeURIComponent(n)}/lock`), { success: tr("Folder locked") });
  const del = useAction((n: string) => api.del(`/api/shares/${encodeURIComponent(n)}`), { success: tr("Share deleted (files kept)") });
  const remove = async (s: Share) => { if (await confirm({ title: tr("Delete shared folder {0}?", s.name), text: tr("The share will no longer be accessible. Files remain on the volume."), danger: true })) del.mutate(s.name); };
  const lockNow = async (s: Share) => { if (await confirm({ title: tr("Lock {0}?", s.name), text: tr("Share connections are closed and files are unreadable until the next unlock.") })) lock.mutate(s.name); };
  const quotaTone = (s: Share) => ((s.used ?? 0) >= (s.quotaGb ?? 0) * 1e9 ? "danger" : (s.used ?? 0) >= (s.quotaGb ?? 0) * 0.9e9 ? "warn" : "ok");
  const gb = lang === "fr" ? "Go" : "GB";

  return (
    <div className={cx("@container", className)} data-shared-folders>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div className="text-[13px] text-muted">{data?.length ? trn(data.length, "{0} shared folder", "{0} shared folders") : ""}</div>
        <Button variant="primary" icon={<Plus size={15} />} onClick={() => setEdit({ share: null })}>{tr("New shared folder")}</Button>
      </div>
      <ErrorBox error={error} />
      {isLoading ? <Spinner /> : !data?.length ? (
        <Card><Empty icon={<Share2 />} title={tr("No shares")} text={tr("Create a shared folder to access it from your computers, phones or TVs.")} action={<Button variant="primary" onClick={() => setEdit({ share: null })}>{tr("Create a share")}</Button>} /></Card>
      ) : (
        <Card pad={false}>
          <table className="table">
            <thead>
              <tr>
                <th>{tr("Name")}</th>
                <th className="hidden @xl:table-cell">{tr("Volume")}</th>
                <th className="hidden @lg:table-cell">{tr("Size and quota")}</th>
                <th className="hidden @3xl:table-cell">{tr("Who can open it")}</th>
                <th className="w-0"><span className="sr-only">{tr("Actions")}</span></th>
              </tr>
            </thead>
            <tbody>
              {data.map((s) => (
                <tr key={s.name} data-share={s.name} onDoubleClick={() => setEdit({ share: s })}>
                  <td className="min-w-0">
                    <div className="flex items-start gap-3">
                      <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[var(--radius-ctl)] bg-accent-soft text-accent">{s.encrypted ? <KeyRound size={17} /> : <Share2 size={17} />}</div>
                      <div className="min-w-0">
                        <div className="truncate font-medium">{s.name}</div>
                        {s.description && <div className="truncate text-[12px] text-muted">{s.description}</div>}
                        <div className="text-[12px] text-muted @xl:hidden">{tr("On {0}", volumeOf(s))}{s.used !== undefined ? ` · ${bytes(s.used)}` : ""}</div>
                        <div className="mt-1 flex flex-wrap gap-1">
                          {s.encrypted && <Badge tone={s.locked ? "warn" : "ok"}>{s.locked ? tr("Encrypted · locked") : tr("Encrypted · unlocked")}</Badge>}
                          {s.smb && !simple && <Badge tone="accent">SMB</Badge>}
                          {s.nfs && !simple && <Badge tone="accent">NFS</Badge>}
                          {s.guest && <Badge tone="warn">{tr("Guest")}</Badge>}
                          {s.timeMachine && <Badge>{tr("Time Machine")}</Badge>}
                          {!s.browseable && <Badge>{tr("Hidden")}</Badge>}
                          {s.quotaFull && <Badge tone="danger">{tr("Quota reached: read-only")}</Badge>}
                          {s.frozen && <Badge tone="danger">{tr("Trap file touched: read-only")}</Badge>}
                        </div>
                      </div>
                    </div>
                  </td>
                  <td className="hidden text-[12.5px] @xl:table-cell">{volumeOf(s)}</td>
                  <td className="hidden min-w-40 text-[12.5px] @lg:table-cell">
                    {s.quotaGb ? (
                      <div>
                        <div className="mb-1">{bytes(s.used ?? 0)} / {s.quotaGb} {gb}</div>
                        <Progress value={Math.min(100, ((s.used ?? 0) / (s.quotaGb * 1e9)) * 100)} tone={quotaTone(s)} />
                      </div>
                    ) : (
                      <span>{s.used !== undefined ? bytes(s.used) : "—"} <span className="text-muted">· {tr("no quota")}</span></span>
                    )}
                  </td>
                  <td className="hidden max-w-[18rem] text-[12.5px] text-muted @3xl:table-cell">{permSummary(s)}</td>
                  <td className="whitespace-nowrap text-right">
                    {s.encrypted && s.locked && <Button size="sm" variant="primary" icon={<Unlock size={14} />} onClick={() => setUnlocking(s.name)}>{tr("Unlock")}</Button>}
                    <RowMenu name={s.name}>
                      <MenuItem icon={<Edit3 size={15} />} onClick={() => setEdit({ share: s })}>{tr("Edit")}</MenuItem>
                      <MenuItem icon={<KeyRound size={15} />} onClick={() => setEdit({ share: s, tab: "permissions" })}>{tr("Permissions")}</MenuItem>
                      {s.smb && <MenuItem icon={<Monitor size={15} />} onClick={() => setConnect(s.name)}>{tr("Open on my computer")}</MenuItem>}
                      {s.encrypted && (s.locked
                        ? <MenuItem icon={<Unlock size={15} />} onClick={() => setUnlocking(s.name)}>{tr("Unlock")}</MenuItem>
                        : <MenuItem icon={<Lock size={15} />} onClick={() => lockNow(s)}>{tr("Lock")}</MenuItem>)}
                      <MenuItem danger icon={<Trash2 size={15} />} onClick={() => remove(s)}>{tr("Delete")}</MenuItem>
                    </RowMenu>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      )}
      {edit !== undefined && <ShareModal initial={edit.share} tab={edit.tab} onClose={() => setEdit(undefined)} />}
      {unlocking && <UnlockModal name={unlocking} onClose={() => setUnlocking(null)} />}
      {connect && <ConnectShare name={connect} onClose={() => setConnect(null)} />}
    </div>
  );
}

/** Shared folder management in a dialog, for apps that open it from a menu
 *  (Files › Manage › Shared folders). */
export function SharedFoldersDialog({ onClose }: { onClose: () => void }) {
  return (
    <Modal open onClose={onClose} title={tr("Shared folders")} wide="xl">
      <SharedFolders />
    </Modal>
  );
}
