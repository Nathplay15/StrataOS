import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { User as UserIcon, Users as UsersIcon } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Group, Me, Perm, Share, User } from "../lib/types";
import { bytes } from "../lib/format";
import { tr, trn } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { ALL_USERS, emptyShare, newShareDefaults, shareNameOK, shareNameRule } from "../lib/shares";
import { Button, ErrorBox, Field, Input, Modal, Notice, Select, Spinner, Switch, Tabs } from "./ui";
import { AdvancedOptions } from "./AdvancedOptions";
import { DomainPerms } from "./DomainPerms";
import { PermPicker } from "./PermPicker";
import { ApplyInside, DEFAULT_APPLY, type ApplyMode } from "./ApplyInside";
import { useJobs } from "../lib/jobs";

export type ShareTab = "general" | "permissions" | "advanced";

/** Creates a shared folder (two steps: General, then Permissions) or edits
 *  one (tabs General / Permissions / Advanced). Used by the Shared folders
 *  list and by Files (Create › Shared folder). tab: the tab an edit opens on.
 *  onSaved: called with the name once the folder is created or saved. */
export function ShareModal({ initial, onClose, tab: firstTab = "general", onSaved }: { initial: Share | null; onClose: () => void; tab?: ShareTab; onSaved?: (name: string) => void }) {
  const editing = !!initial?.name;
  const [s, setS] = useState<Share>(initial ?? emptyShare);
  const [tab, setTab] = useState<ShareTab>(editing ? firstTab : "general");
  const locations = useQuery({ queryKey: ["locations"], queryFn: () => api.get<{ path: string; label: string; free: number; name: string; usb?: boolean }[]>("/api/storage/locations") });
  const simple = simpleMode(useUILevel());
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<User[]>("/api/users") });
  const groups = useQuery({ queryKey: ["groups"], queryFn: () => api.get<Group[]>("/api/groups") });
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me"), enabled: !editing });
  const [base, setBase] = useState("");
  const [pass, setPass] = useState({ a: "", b: "" });
  const [recovery, setRecovery] = useState("");
  // What the rights do inside the folder: sent only when they changed
  // (a new folder, other rights, guest access or another path).
  const [apply, setApply] = useState<ApplyMode>(DEFAULT_APPLY);
  const [applyPass, setApplyPass] = useState("");
  const { track } = useJobs();
  const rightsChanged = !editing || s.guest !== initial!.guest || s.path !== initial!.path || JSON.stringify(Object.entries(s.permissions).sort()) !== JSON.stringify(Object.entries(initial!.permissions ?? {}).sort());
  const applySent = rightsChanged && !s.guest ? apply : "none";
  const save = useAction(() => {
    const extra = { apply: applySent, applyPassword: applySent === "overwrite" ? applyPass : undefined };
    return editing ? api.put(`/api/shares/${encodeURIComponent(initial!.name)}`, { ...s, ...extra }) : api.post<{ recoveryKey?: string }>("/api/shares", { ...s, ...extra, passphrase: s.encrypted ? pass.a : undefined });
  }, {
    success: editing ? tr("Share updated") : tr("Share created"),
    onDone: (r) => {
      onSaved?.(s.name);
      const res = r as { recoveryKey?: string; job?: unknown } | null;
      if (res?.job) track(res.job);
      if (res?.recoveryKey) setRecovery(res.recoveryKey); else onClose();
    },
  });
  // The rights did not change: they can still be applied inside now
  // (subfolders made before, or rights changed on them since).
  const applyNow = useAction(() => api.post("/api/files/acl/apply", { path: initial!.path, mode: apply, password: apply === "overwrite" ? applyPass : undefined }));
  const passOK = !s.encrypted || editing || (pass.a.length >= 8 && pass.a === pass.b);
  // The name is checked while typing (the server says the same rule).
  const nameOK = !s.name || shareNameOK(s.name.trim()) || (editing && s.name === initial?.name);
  const generalOK = !!s.name && !!s.path && passOK && nameOK;
  // A new share: the only volume is preselected, and its creator can write
  // while the other users get nothing until picked. Both stay editable.
  const defaulted = useRef({ base: false, perms: false });
  useEffect(() => {
    if (editing) return;
    const locs = locations.data;
    if (!defaulted.current.base && locs) {
      defaulted.current.base = true;
      // A USB disk (kept for backups) is never preselected.
      const data = locs.filter((l) => !l.usb);
      if (data.length === 1 && !base) {
        setBase(data[0].path);
        setS((p) => ({ ...p, path: `${data[0].path}/${p.name || "share"}` }));
      }
    }
    const who = me.data?.username;
    if (!defaulted.current.perms && who) {
      defaulted.current.perms = true;
      setS((p) => (Object.keys(p.permissions).length ? p : { ...p, permissions: newShareDefaults(p.name, "", who).permissions }));
    }
  }, [editing, locations.data, me.data, base]);
  if (recovery) {
    return (
      <Modal open onClose={onClose} title={tr("Recovery key of the encrypted folder")} footer={<Button variant="primary" onClick={onClose}>{tr("I have noted it")}</Button>}>
        <div className="space-y-3">
          <Notice tone="warn">{tr("Write down this key and keep it somewhere safe: it is the only way to open the folder if the passphrase is forgotten. It will never be shown again.")}</Notice>
          <div className="mono break-all rounded-lg bg-field p-3 text-[14px] tracking-wide">{recovery}</div>
          <Button size="sm" onClick={() => navigator.clipboard?.writeText(recovery)}>{tr("Copy")}</Button>
        </div>
      </Modal>
    );
  }
  const set = <K extends keyof Share>(k: K, v: Share[K]) => setS((p) => ({ ...p, [k]: v }));
  const setPerm = (who: string, p?: Perm) => setS((x) => { const perms = { ...x.permissions }; if (p) perms[who] = p; else delete perms[who]; return { ...x, permissions: perms }; });
  const pickBase = (b: string) => {
    setBase(b);
    if (b) set("path", `${b}/${s.name || "share"}`);
  };

  // The expert fields: folded in General (new folder), their own tab (editing).
  const advanced = (
    <>
      <Field label={tr("Folder path")} hint={tr("Created automatically if it does not exist.")}><Input className="mono" value={s.path} onChange={(e) => set("path", e.target.value)} /></Field>
      <div className="grid gap-4 rounded-[var(--radius-card)] border border-line p-4 sm:grid-cols-2">
        <Switch checked={s.smb} onChange={(v) => set("smb", v)} label={tr("SMB / CIFS")} hint={tr("Windows, macOS, Linux")} />
        <Switch checked={s.nfs} disabled={!!s.encrypted} onChange={(v) => set("nfs", v)} label="NFS" hint={s.encrypted ? tr("Not available for an encrypted folder") : tr("Linux, hypervisors")} />
        <Switch checked={s.timeMachine} onChange={(v) => set("timeMachine", v)} label={tr("Time Machine target")} hint={tr("macOS backup")} />
        <Switch checked={s.guest} onChange={(v) => set("guest", v)} label={tr("Guest access")} hint={tr("Read/write without password")} />
      </div>
      {s.nfs && (
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("Allowed NFS clients")} hint={tr("e.g. 192.168.1.0/24 10.0.0.5 — empty = all")}><Input value={s.nfsClients} onChange={(e) => set("nfsClients", e.target.value)} /></Field>
          <Field label={tr("NFS options")} hint={tr("Default: rw,sync,no_subtree_check,root_squash")}><Input className="mono" value={s.nfsOptions} onChange={(e) => set("nfsOptions", e.target.value)} /></Field>
        </div>
      )}
    </>
  );

  const general = (
    <div className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("Share name")} hint={!nameOK ? <span className="text-danger">{shareNameRule()}</span> : editing && s.name !== initial?.name ? tr("Renaming changes the network name; the folder stays where it is. The DLNA and music settings follow the new name.") : undefined}><Input autoFocus={!editing} value={s.name} onChange={(e) => { const n = e.target.value; setS((p) => ({ ...p, name: n, path: base ? `${base}/${n}` : p.path })); }} /></Field>
        <Field label={tr("Description")}><Input value={s.description} onChange={(e) => set("description", e.target.value)} /></Field>
      </div>
      {!editing && (
        <Field label={tr("Location")} hint={locations.data?.length === 0 ? tr("First create a volume or a ZFS pool.") : undefined}>
          <Select value={base} onChange={(e) => pickBase(e.target.value)}>
            <option value="">{tr("Choose a volume…")}</option>
            {locations.data?.map((l) => <option key={l.path} value={l.path}>{simple ? l.name || l.label : l.label}{l.usb ? ` (${tr("USB disk")})` : ""} — {tr("{0} free", bytes(l.free))}</option>)}
          </Select>
        </Field>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("Quota (GB)")} hint={tr("0 = unlimited. Alert at 90% and 100%, measured every 30 minutes")}><Input type="number" min={0} step="1" value={s.quotaGb ?? 0} onChange={(e) => set("quotaGb", Math.max(0, +e.target.value))} /></Field>
        {!!s.quotaGb && <div className="sm:pt-6"><Switch checked={!!s.quotaBlock} onChange={(v) => set("quotaBlock", v)} label={tr("Read-only when the quota is reached")} hint={tr("For all protocols, until space is freed")} /></div>}
      </div>
      <div className="space-y-3">
        <Switch checked={s.browseable} onChange={(v) => set("browseable", v)} label={tr("Visible on the network")} hint={tr("Shown in the network places of computers. Hidden, it still opens with its address.")} />
        <Switch checked={s.recycleBin} onChange={(v) => set("recycleBin", v)} label={tr("Recycle bin")} hint={tr("Deleted files are kept so you can get them back")} />
      </div>
      {!editing && (
        <div className="space-y-3 rounded-[var(--radius-card)] border border-line p-4">
          <Switch checked={!!s.encrypted} onChange={(v) => setS((p) => ({ ...p, encrypted: v, nfs: v ? false : p.nfs }))} label={tr("Encrypt this folder")} hint={tr("Files are stored encrypted; after each startup, the folder stays closed until an administrator enters the passphrase. Useful if the NAS or its disks are stolen.")} />
          {s.encrypted && (
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={tr("Passphrase")} hint={tr("8 characters minimum, never stored on the NAS")}><Input type="password" autoComplete="new-password" value={pass.a} onChange={(e) => setPass({ ...pass, a: e.target.value })} /></Field>
              <Field label={tr("Confirmation")}><Input type="password" autoComplete="new-password" value={pass.b} onChange={(e) => setPass({ ...pass, b: e.target.value })} /></Field>
            </div>
          )}
        </div>
      )}
      {!editing && <AdvancedOptions summary={s.path}>{advanced}</AdvancedOptions>}
    </div>
  );

  const permissions = s.guest ? (
    <Notice tone="warn">{tr("Guest access is on: anyone on the network can read and write this folder without a password. Turn it off in Advanced to choose who can open it.")}</Notice>
  ) : (
    <div>
      <p className="mb-2 text-[12.5px] text-muted">{Object.keys(s.permissions).length ? tr("Only the people and groups given a right below can open this folder.") : tr("Without explicit permission, all StrataOS users have read-only access.")}</p>
      {users.isLoading ? <Spinner /> : (
        <div className="divide-y divide-line rounded-[var(--radius-card)] border border-line">
          {users.data?.map((u) => (
            <div key={u.username} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 px-4 py-2.5">
              <span className="flex min-w-0 items-center gap-2"><UserIcon size={15} className="shrink-0 text-muted" /><span className="truncate">{u.fullName || u.username}</span>{u.fullName && <span className="text-muted text-[12px]">{u.username}</span>}</span>
              <PermPicker label={u.username} value={s.permissions[u.username]} onChange={(p) => setPerm(u.username, p)} />
            </div>
          ))}
          <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 px-4 py-2.5">
            <span className="flex items-center gap-2"><UsersIcon size={15} className="text-accent" />{tr("All StrataOS users")}</span>
            <PermPicker label={tr("All StrataOS users")} value={s.permissions[ALL_USERS]} onChange={(p) => setPerm(ALL_USERS, p)} />
          </div>
          {groups.data?.filter((g) => !g.system).map((g) => (
            <div key={g.name} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 px-4 py-2.5">
              <span className="flex items-center gap-2"><UsersIcon size={15} className="text-accent" />{tr("Group {0}", g.name)}<span className="text-muted text-[12px]">{trn(g.members.length, "{0} member", "{0} members")}</span></span>
              <PermPicker label={tr("Group {0}", g.name)} value={s.permissions["@" + g.name]} onChange={(p) => setPerm("@" + g.name, p)} />
            </div>
          ))}
        </div>
      )}
      <DomainPerms perms={s.permissions} local={new Set([ALL_USERS, ...(users.data ?? []).map((u) => u.username), ...(groups.data ?? []).map((g) => "@" + g.name)])} setPerm={setPerm} />
      <p className="mt-3 text-[12px] text-muted">{tr("A person's own right comes first; otherwise the best right of their groups applies.")}</p>
      <div className="mt-4 rounded-[var(--radius-card)] border border-line p-4">
        <ApplyInside value={apply} onChange={setApply} wholeShare password={applyPass} onPassword={setApplyPass} />
        {editing && !rightsChanged && (
          <div className="mt-3 flex flex-wrap items-center gap-3">
            <span className="text-[12px] text-muted">{tr("The rights did not change. You can still apply them to what is inside now.")}</span>
            <Button size="sm" disabled={apply === "none"} loading={applyNow.isPending} onClick={() => applyNow.mutate()} data-apply-now>{tr("Apply inside now")}</Button>
          </div>
        )}
        <ErrorBox error={applyNow.error} />
      </div>
    </div>
  );


  const footer = editing ? (
    <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!generalOK} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>
  ) : tab === "general" ? (
    <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!generalOK} onClick={() => setTab("permissions")}>{tr("Next")}</Button>
    </>
  ) : (
    <>
      <Button onClick={() => setTab("general")}>{tr("Previous")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!generalOK} onClick={() => save.mutate()}>{tr("Create")}</Button>
    </>
  );

  return (
    <Modal open onClose={onClose} title={editing ? tr("Edit \"{0}\"", initial!.name) : tr("New shared folder")} wide footer={footer}>
      <div data-share-dialog={editing ? "edit" : "create"}>
        {editing ? (
          <Tabs value={tab} onChange={setTab} tabs={[{ id: "general", label: tr("General") }, { id: "permissions", label: tr("Permissions") }, { id: "advanced", label: tr("Advanced") }]} />
        ) : (
          <ol className="mb-4 flex gap-4 text-[12.5px]" aria-label={tr("Steps")}>
            {([["general", tr("General")], ["permissions", tr("Who can open it")]] as const).map(([id, label], i) => (
              <li key={id} aria-current={tab === id ? "step" : undefined} className={tab === id ? "font-semibold text-accent" : "text-muted"}>{i + 1}. {label}</li>
            ))}
          </ol>
        )}
        {tab === "general" ? general : tab === "permissions" ? permissions : <div className="space-y-4">{advanced}</div>}
        <div className="mt-4"><ErrorBox error={save.error} /></div>
      </div>
    </Modal>
  );
}
