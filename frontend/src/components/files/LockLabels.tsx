// File locking and shared labels in the file manager (lib/filelock.ts,
// api/h_filelock.go): the lock badge and dialog, label chips, the labels
// dialog, the label filter, and the administrators' list of locked files.
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Lock, LockOpen, Monitor, Pencil, Plus, Tag, Trash2, Unlock } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { cx } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { colorName, labelColors, labelHex, labelState, labelsOf, lockDurations, lockExpiry, lockSource, lockText, lockTime, type FileLabel, type FileLock, type LabelColor } from "../../lib/filelock";
import { Badge, Button, Card, Empty, Field, Input, Modal, Notice, Select, Spinner, useUI } from "../ui";

type OpenFile = { path: string; user: string; name: string; machine?: string; since?: string; write: boolean };

/** The padlock next to a locked file, with "Locked by Alice since 10:02". */
export function LockBadge({ lock, onClick }: { lock: FileLock; onClick?: () => void }) {
  const text = lockText(lock);
  return (
    <button type="button" onClick={(e) => { e.stopPropagation(); onClick?.(); }} title={text} aria-label={text}
      className={cx("inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px]", lock.mine ? "bg-accent/10 text-accent" : "bg-warn/10 text-warn")}>
      <Lock size={11} />{lock.mine ? tr("Locked by you") : tr("Locked by {0}", lock.name || lock.owner)}
    </button>
  );
}

/** "Open on Bob's computer" (SMB). */
export function OpenBadge({ who }: { who: string[] }) {
  if (!who.length) return null;
  const text = tr("Open on a computer by {0}", who.join(", "));
  return <span className="inline-flex items-center gap-1 rounded-full bg-panel-2 px-2 py-0.5 text-[11px] text-muted" title={text}><Monitor size={11} />{who.join(", ")}</span>;
}

export function LabelDot({ color, size = 9 }: { color: LabelColor; size?: number }) {
  return <span aria-hidden className="inline-block shrink-0 rounded-full" style={{ width: size, height: size, background: labelHex[color] ?? labelHex.gray }} />;
}

/** The labels of an entry, as small coloured chips. */
export function LabelChips({ ids, labels }: { ids?: string[]; labels: FileLabel[] }) {
  const list = labelsOf(ids, labels);
  if (!list.length) return null;
  return (
    <span className="inline-flex flex-wrap items-center gap-1">
      {list.map((l) => (
        <span key={l.id} className="inline-flex items-center gap-1 rounded-full border border-line px-1.5 py-0.5 text-[11px]"><LabelDot color={l.color} />{l.name}</span>
      ))}
    </span>
  );
}

/** Lock, unlock or break the lock of one file or folder. */
export function LockModal({ path, name, admin, onClose }: { path: string; name: string; admin: boolean; onClose: () => void }) {
  const { toast } = useUI();
  const info = useQuery({
    queryKey: ["file-lock", path],
    queryFn: () => api.get<{ lock: FileLock | null; open: OpenFile[]; canLock?: boolean; canUnlock?: boolean; canBreak?: boolean }>(`/api/files/lock${q({ path })}`),
  });
  const [hours, setHours] = useState(8);
  const [note, setNote] = useState("");
  const lock = useAction(() => api.post<{ lock: FileLock; open?: OpenFile[] }>("/api/files/lock", { path, hours, note }), {
    onDone: (r) => {
      const others = (r.open ?? []).map((o) => o.name || o.user).filter(Boolean);
      toast(others.length ? tr("Locked. Careful: {0} still has it open on a computer.", others.join(", ")) : tr("Locked: the others can read it but not change it"));
      onClose();
    },
  });
  const unlock = useAction((force: boolean) => api.post("/api/files/unlock", { path, force }), { success: tr("Unlocked"), onDone: onClose });
  const d = info.data;
  const l = d?.lock;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Lock size={16} />{name}</span>} footer={<>
      <Button onClick={onClose}>{tr("Close")}</Button>
      {d?.canLock && <Button variant="primary" icon={<Lock size={14} />} loading={lock.isPending} onClick={() => lock.mutate()}>{tr("Lock")}</Button>}
      {d?.canUnlock && <Button variant="primary" icon={<Unlock size={14} />} loading={unlock.isPending} onClick={() => unlock.mutate(false)}>{tr("Unlock")}</Button>}
      {d?.canBreak && admin && <Button variant="danger" icon={<LockOpen size={14} />} loading={unlock.isPending} onClick={() => unlock.mutate(true)}>{tr("Break the lock")}</Button>}
    </>}>
      {info.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13px]">
          {l ? (
            <div className="space-y-1">
              <div className="font-medium">{lockText(l)}</div>
              <div className="text-muted">{lockExpiry(l)} · {lockSource(l.source)}</div>
              {l.note && <div className="italic">« {l.note} »</div>}
              {l.deep && <div className="text-muted">{tr("The whole folder is locked, with everything in it.")}</div>}
              {!l.mine && <Notice>{d?.canBreak ? tr("As an administrator you can break this lock, for example if the person is away. Their unsaved changes in their own program are not lost, but they may save over the others' work: tell them.") : tr("You can open and copy it, but not change, rename, move or delete it until it is unlocked.")}</Notice>}
            </div>
          ) : d?.canLock ? (
            <>
              <p className="text-muted">{tr("While the file is locked, the others can read it but not change, rename, move or delete it: in the file manager, on network drives (WebDAV) and in the desktop app. It unlocks by itself after the chosen time.")}</p>
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label={tr("Unlock by itself after")}>
                  <Select value={hours} onChange={(e) => setHours(+e.target.value)}>
                    {lockDurations.map((x) => <option key={x.hours} value={x.hours}>{x.label()}</option>)}
                  </Select>
                </Field>
                <Field label={tr("Note for the others (optional)")}><Input value={note} maxLength={200} placeholder={tr("For example: updating the prices")} onChange={(e) => setNote(e.target.value)} /></Field>
              </div>
            </>
          ) : (
            <p className="text-muted">{tr("You can only lock files you are allowed to change.")}</p>
          )}
          {!!d?.open?.length && (
            <div>
              <div className="mb-1 font-medium">{tr("Open on a computer (shared folder access)")}</div>
              <ul className="space-y-0.5">
                {d.open.map((o, i) => (
                  <li key={i} className="flex items-center gap-2 text-muted"><Monitor size={13} />{o.name || o.user || tr("Unknown account")}{o.machine && <span className="mono text-[12px]">{o.machine}</span>}{o.write && <Badge tone="warn">{tr("editing")}</Badge>}{o.since && <span>· {lockTime(o.since)}</span>}</li>
                ))}
              </ul>
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}

/** The labels of a shared folder: put them on the chosen items, create,
 *  rename, recolour and delete them (with write access to the folder). */
export function LabelsModal({ folder, items, labels, canEdit, onClose }: { folder: string; items: { path: string; labels?: string[] }[]; labels: FileLabel[]; canEdit: boolean; onClose: () => void }) {
  const { confirm } = useUI();
  const [name, setName] = useState("");
  const [color, setColor] = useState<LabelColor>("blue");
  const [edit, setEdit] = useState<FileLabel | null>(null);
  const create = useAction(() => api.post<FileLabel>("/api/files/labels", { path: folder, name, color }), { success: tr("Label created"), onDone: () => setName("") });
  const update = useAction((l: FileLabel) => api.put(`/api/files/labels/${encodeURIComponent(l.id)}`, { path: folder, name: l.name, color: l.color }), { onDone: () => setEdit(null) });
  const remove = useAction((id: string) => api.del(`/api/files/labels/${encodeURIComponent(id)}${q({ path: folder })}`), { success: tr("Label deleted") });
  const set = useAction((p: { label: string; on: boolean }) => api.post("/api/files/labels/set", { paths: items.map((i) => i.path), ...p }));
  const askDelete = async (l: FileLabel) => {
    if (await confirm({ title: tr("Delete the label {0}?", l.name), text: tr("It is taken off every file and folder of this shared folder, for everyone. The files themselves stay."), danger: true })) remove.mutate(l.id);
  };
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Tag size={16} />{tr("Labels")}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <div className="space-y-4 text-[13px]">
        <p className="text-muted">{tr("Labels are shared: everyone who can open this shared folder sees them and can filter by them.")}</p>
        {labels.length === 0 ? <Empty icon={<Tag />} title={tr("No label yet")} text={canEdit ? tr("Create one below, for example « To check » in red.") : undefined} /> : (
          <ul className="divide-y divide-line rounded-lg border border-line">
            {labels.map((l) => {
              const state = items.length ? labelState(l.id, items) : "none";
              return (
                <li key={l.id} className="flex items-center gap-2 px-3 py-2">
                  {edit?.id === l.id ? (
                    <>
                      <ColorPick value={edit.color} onChange={(c) => setEdit({ ...edit, color: c })} />
                      <Input className="flex-1" value={edit.name} maxLength={40} onChange={(e) => setEdit({ ...edit, name: e.target.value })} onKeyDown={(e) => e.key === "Enter" && update.mutate(edit)} />
                      <Button size="sm" variant="primary" loading={update.isPending} onClick={() => update.mutate(edit)}>{tr("Save")}</Button>
                    </>
                  ) : (
                    <>
                      {items.length > 0 && canEdit ? (
                        <label className="flex flex-1 cursor-pointer items-center gap-2">
                          <input type="checkbox" checked={state === "all"} ref={(el) => { if (el) el.indeterminate = state === "some"; }} onChange={(e) => set.mutate({ label: l.id, on: e.target.checked })} />
                          <LabelDot color={l.color} size={11} />{l.name}
                        </label>
                      ) : <span className="flex flex-1 items-center gap-2"><LabelDot color={l.color} size={11} />{l.name}</span>}
                      {canEdit && <Button size="sm" variant="ghost" icon={<Pencil size={13} />} title={tr("Rename")} onClick={() => setEdit(l)} />}
                      {canEdit && <Button size="sm" variant="ghost" icon={<Trash2 size={13} />} title={tr("Delete")} onClick={() => askDelete(l)} />}
                    </>
                  )}
                </li>
              );
            })}
          </ul>
        )}
        {canEdit ? (
          <div className="flex flex-wrap items-end gap-2">
            <Field label={tr("New label")} className="min-w-40 flex-1"><Input value={name} maxLength={40} placeholder={tr("For example: To check")} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && name.trim() && create.mutate()} /></Field>
            <ColorPick value={color} onChange={setColor} />
            <Button icon={<Plus size={14} />} disabled={!name.trim()} loading={create.isPending} onClick={() => create.mutate()}>{tr("Create")}</Button>
          </div>
        ) : <Notice>{tr("Only people who can change this shared folder can change its labels.")}</Notice>}
      </div>
    </Modal>
  );
}

function ColorPick({ value, onChange }: { value: LabelColor; onChange: (c: LabelColor) => void }) {
  return (
    <div className="flex flex-wrap items-center gap-1 pb-1.5" role="radiogroup" aria-label={tr("Colour")}>
      {labelColors.map((c) => (
        <button key={c} type="button" role="radio" aria-checked={value === c} title={colorName(c)} aria-label={colorName(c)} onClick={() => onChange(c)}
          className={cx("h-5 w-5 rounded-full border-2", value === c ? "border-fg" : "border-transparent")} style={{ background: labelHex[c] }} />
      ))}
    </div>
  );
}

/** Filter the folder by a label; "everywhere" searches the whole shared folder. */
export function LabelFilter({ labels, value, onChange }: { labels: FileLabel[]; value: string; onChange: (id: string) => void }) {
  if (!labels.length) return null;
  return (
    <div className="flex items-center gap-1.5">
      <Tag size={14} className="text-muted" />
      <Select aria-label={tr("Show only a label")} value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">{tr("All labels")}</option>
        {labels.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
      </Select>
    </div>
  );
}

/** Administrators: every locked file, who has what open over SMB. */
export function LockedFilesCard({ advanced }: { advanced: boolean }) {
  const { data, isLoading } = useQuery({ queryKey: ["file-locks"], queryFn: () => api.get<{ locks: FileLock[]; open?: OpenFile[] }>("/api/files/locks"), refetchInterval: 30000 });
  const unlock = useAction((path: string) => api.post("/api/files/unlock", { path, force: true }), { success: tr("Unlocked") });
  const { confirm } = useUI();
  const ask = async (l: FileLock) => {
    if (l.mine || await confirm({ title: tr("Break the lock of {0}?", l.name || l.owner), text: tr("The others can change the file again. If {0} is still working on it, they may save over the others' work: tell them.", l.name || l.owner), confirm: tr("Break the lock"), danger: true })) unlock.mutate(l.path);
  };
  return (
    <Card title={<span className="flex items-center gap-2"><Lock size={16} className="text-accent" />{tr("Locked files")}</span>}>
      {isLoading ? <Spinner /> : !data?.locks.length ? <div className="text-muted text-[13px]">{tr("No file is locked. People lock a file from the file manager (right click → Lock) or their office program over a network drive.")}</div> : (
        <ul className="divide-y divide-line text-[13px]">
          {data.locks.map((l) => (
            <li key={l.path} className="flex flex-wrap items-center gap-2 py-2">
              <span className="mono min-w-0 flex-1 truncate" title={l.path}>{l.path}</span>
              <span className="text-muted">{lockText(l)}{advanced && ` · ${lockSource(l.source)}`}</span>
              <Button size="sm" variant="ghost" icon={<LockOpen size={13} />} onClick={() => ask(l)}>{l.mine ? tr("Unlock") : tr("Break the lock")}</Button>
            </li>
          ))}
        </ul>
      )}
      {advanced && !!data?.open?.length && (
        <details className="mt-3 text-[13px]">
          <summary className="cursor-pointer text-muted">{tr("Files open over SMB ({0})", data.open.length)}</summary>
          <ul className="mt-2 space-y-1">
            {data.open.map((o, i) => (
              <li key={i} className="flex flex-wrap gap-2"><span className="mono min-w-0 flex-1 truncate">{o.path}</span><span className="text-muted">{o.name || o.user}{o.machine && ` · ${o.machine}`}{o.write && ` · ${tr("editing")}`}</span></li>
            ))}
          </ul>
        </details>
      )}
    </Card>
  );
}
