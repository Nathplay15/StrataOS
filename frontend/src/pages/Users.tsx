import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Edit3, FingerprintPattern, Plus, Shield, ShieldOff, Trash2, UserPlus, Users as UsersIcon } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Group, Me, Perm, Share, User, UserQuota } from "../lib/types";
import { bytes, dateTime } from "../lib/format";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";
import { tr, trn } from "../lib/i18n";
import { effectivePerm } from "../lib/shares";
import { PermPicker, whoLabel } from "./Shares";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { useIntent } from "../lib/intent";
import { AdminDevices } from "../components/AdminDevices";
import { AdvancedOptions } from "../components/AdvancedOptions";

type Form = { source?: string; username: string; fullName: string; email: string; role: "admin" | "user"; password: string; groups: string[]; ssh: boolean; docker: boolean; disabled: boolean };

// The login name rule of the server (accounts.nameRe).
const loginOK = (n: string) => /^[a-z_][a-z0-9_-]{0,31}$/.test(n);

/** A login name proposed from the full name: the first name without
 * accents, in lowercase ("Élodie Martin" → "elodie"), then with the
 * initial of the last name or the whole name when it is taken. */
export function suggestLogin(fullName: string, taken: string[]): string {
  const words = fullName.normalize("NFD").replace(/[\u0300-\u036f]/g, "").toLowerCase().replace(/[^a-z0-9 _-]+/g, " ").split(/\s+/).filter(Boolean);
  if (!words.length) return "";
  const clean = (x: string) => x.replace(/^[^a-z_]+/, "").slice(0, 32);
  const tries = [words[0], words.length > 1 ? `${words[0]}-${words[words.length - 1][0]}` : "", words.join("-")].map(clean).filter(Boolean);
  if (!tries.length) return "";
  for (const t of tries) if (loginOK(t) && !taken.includes(t)) return t;
  for (let i = 2; i < 100; i++) if (!taken.includes(`${tries[0]}${i}`)) return `${tries[0]}${i}`;
  return tries[0] ?? "";
}

function UserModal({ user, groups, taken, shares, onClose }: { user: User | null; groups: Group[]; taken: string[]; shares: Share[]; onClose: () => void }) {
  const editing = !!user;
  // The person's own right on each folder (changed here, saved with the account).
  const [access, setAccess] = useState<Record<string, Perm | undefined>>(() => Object.fromEntries(shares.map((sh) => [sh.name, user ? sh.permissions[user.username] : undefined])));
  const [f, setF] = useState<Form>(user ? { ...user, password: "" } : { username: "", fullName: "", email: "", role: "user", password: "", groups: [], ssh: false, docker: false, disabled: false });
  // The login follows the full name until it is typed by hand.
  const [loginTyped, setLoginTyped] = useState(editing);
  const [lowered, setLowered] = useState(false);
  const loginBad = !editing && !!f.username && !loginOK(f.username);
  const saveAccess = async () => {
    for (const sh of shares) {
      const want = access[sh.name];
      if (want === sh.permissions[f.username]) continue;
      const permissions = { ...sh.permissions };
      if (want) permissions[f.username] = want; else delete permissions[f.username];
      await api.put(`/api/shares/${encodeURIComponent(sh.name)}`, { ...sh, permissions });
    }
  };
  const save = useAction(async () => {
    if (editing) await api.put(`/api/users/${encodeURIComponent(user!.username)}`, f); else await api.post("/api/users", f);
    await saveAccess();
  }, { success: editing ? tr("User updated") : tr("User created"), onDone: onClose });
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((p) => ({ ...p, [k]: v }));
  return (
    <Modal open onClose={onClose} title={editing ? tr("Edit {0}", user!.username) : tr("New user")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!f.username || loginBad || (!editing && f.password.length < 8)} onClick={() => save.mutate()}>{editing ? tr("Save") : tr("Create")}</Button>
    </>}>
      <div className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("Full name")}><Input value={f.fullName} onChange={(e) => { const v = e.target.value; setF((p) => ({ ...p, fullName: v, username: loginTyped ? p.username : suggestLogin(v, taken) })); }} /></Field>
          <Field label={tr("Login name")} hint={editing ? undefined : <span className={loginBad ? "text-danger" : undefined}>{lowered && !loginBad ? tr("Written in lowercase: login names use lowercase letters.") + " " : ""}{tr("Lowercase letters without accents, digits, - or _, no spaces. Used to sign in.")}</span>}>
            <Input value={f.username} disabled={editing} onChange={(e) => { const v = e.target.value; setLoginTyped(true); setLowered(v !== v.toLowerCase()); set("username", v.toLowerCase()); }} />
          </Field>
          <Field label="E-mail"><Input type="email" value={f.email} onChange={(e) => set("email", e.target.value)} /></Field>
          <Field label={tr("Role")} hint={f.role === "admin" ? tr("Manages the whole NAS: storage, folders, accounts, settings.") : tr("Uses the folders and apps they are given.")}>
            <Select value={f.role} onChange={(e) => set("role", e.target.value as Form["role"])}>
              <option value="user">{tr("User")}</option>
              <option value="admin">{tr("Administrator")}</option>
            </Select>
          </Field>
        </div>
        {f.source ? <Notice>{tr("Directory account: its password and groups are managed in the directory (Active Directory / LDAP).")}</Notice> : <>
        <Field label={editing ? tr("New password (leave empty to keep unchanged)") : tr("Password")} hint={tr("Used to sign in and to open the shared folders from a computer. 8 characters minimum.")}>
          <Input type="password" autoComplete="new-password" value={f.password} onChange={(e) => set("password", e.target.value)} />
        </Field>
        {groups.length > 0 && (
          <div>
            <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Groups")}</div>
            <div className="flex flex-wrap gap-3">
              {groups.map((g) => <Checkbox key={g.name} checked={f.groups.includes(g.name)} onChange={(v) => set("groups", v ? [...f.groups, g.name] : f.groups.filter((x) => x !== g.name))} label={g.name} />)}
            </div>
          </div>
        )}
        </>}
        {shares.length > 0 && (
          <div>
            <div className="mb-1 text-[12.5px] font-medium text-muted">{tr("Access to the shared folders")}</div>
            <div className="divide-y divide-line rounded-xl border border-line">
              {shares.map((sh) => {
                const own = access[sh.name];
                const eff = effectivePerm({ ...sh.permissions, [f.username]: own as Perm }, f.username, f.groups);
                return (
                  <div key={sh.name} className="flex flex-wrap items-center gap-2 px-3 py-2 text-[13px]">
                    <div className="min-w-[120px] flex-1">
                      <div className="font-medium">{sh.name}</div>
                      {!own && eff.via && <div className="text-muted text-[11.5px]">{eff.perm === "rw" ? tr("Read and write through {0}", whoLabel(eff.via)) : tr("Read only through {0}", whoLabel(eff.via))}</div>}
                    </div>
                    <PermPicker value={own} onChange={(p) => setAccess((a) => ({ ...a, [sh.name]: p }))} />
                  </div>
                );
              })}
            </div>
          </div>
        )}
        {editing && (
          <div>
            <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Disk space quotas")}</div>
            <QuotaEditor user={user!.username} />
          </div>
        )}
        {editing && <Switch checked={f.disabled} onChange={(v) => set("disabled", v)} label={tr("Account disabled")} hint={tr("The person can no longer sign in; files and settings are kept.")} />}
        {!f.source && (
          <AdvancedOptions open={editing && (f.ssh || f.docker)} summary={tr("Command line, containers")}>
            <Switch checked={f.ssh} onChange={(v) => set("ssh", v)} label={tr("Command-line access (SSH)")} hint={tr("For experts: lets this person open a terminal on the NAS with their password. Not needed for files, photos or backups.")} />
            <Switch checked={f.docker} onChange={(v) => set("docker", v)} label={tr("Can manage the containers (Docker)")} hint={tr("Gives full control of the NAS, like an administrator of the system: only for someone you fully trust.")} />
          </AdvancedOptions>
        )}
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function QuotaEditor({ user }: { user: string }) {
  const { data, isLoading } = useQuery({ queryKey: ["user-quotas", user], queryFn: () => api.get<UserQuota[]>(`/api/users/${encodeURIComponent(user)}/quotas`) });
  const [edit, setEdit] = useState<Record<string, string>>({});
  const save = useAction((q: UserQuota) => api.put(`/api/users/${encodeURIComponent(user)}/quotas`, { kind: q.kind, target: q.target, limit: edit[q.kind + q.target] ? Math.round(parseFloat(edit[q.kind + q.target].replace(",", ".")) * 1024 ** 3) : 0 }), { success: tr("Quota saved") });
  if (isLoading) return <Spinner />;
  if (!data?.length) return <div className="text-muted text-[12.5px]">{tr("No volumes.")}</div>;
  return (
    <div className="divide-y divide-line rounded-xl border border-line">
      {data.map((q) => {
        const key = q.kind + q.target;
        return (
          <div key={key} className="flex flex-wrap items-center gap-3 px-3 py-2.5 text-[13px]">
            <div className="min-w-[140px] flex-1">
              <div className="font-medium">{q.name} <span className="text-muted text-[11.5px]">{q.kind}</span></div>
              {q.supported && q.enabled && <div className="text-muted text-[11.5px]">{bytes(q.used)} {" "}{tr("used")}{q.limit ? tr(" on {0}", bytes(q.limit)) : ""}</div>}
            </div>
            {!q.supported ? <span className="text-muted text-[12px]">{tr("No per-user quota on")}{" "}{q.kind}</span>
              : !q.enabled ? <span className="text-muted text-[12px]">{tr("Quotas disabled (Storage Manager → Volumes)")}</span>
              : (
                <div className="flex items-center gap-2">
                  <Input className="!w-24 !py-1" placeholder={q.limit ? String(+(q.limit / 1024 ** 3).toFixed(2)) : tr("unlimited")} value={edit[key] ?? ""} onChange={(e) => setEdit({ ...edit, [key]: e.target.value })} />
                  <span className="text-muted text-[12px]">{tr("GB")}</span>
                  <Button size="sm" loading={save.isPending} onClick={() => save.mutate(q)}>{edit[key] ? tr("Apply") : tr("Unlimited")}</Button>
                </div>
              )}
          </div>
        );
      })}
    </div>
  );
}

function GroupModal({ group, users, onClose }: { group: Group | null; users: User[]; onClose: () => void }) {
  const [name, setName] = useState(group?.name ?? "");
  const [members, setMembers] = useState<string[]>(group?.members ?? []);
  const save = useAction(() => (group ? api.put(`/api/groups/${group.name}`, { members }) : api.post("/api/groups", { name, members })), { success: tr("Group saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={group ? tr("Group {0}", group.name) : tr("New group")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!name} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <Field label={tr("Name")}><Input value={name} disabled={!!group} onChange={(e) => setName(e.target.value.toLowerCase())} /></Field>
        <div>
          <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Members")}</div>
          <div className="grid gap-2 sm:grid-cols-2">
            {users.map((u) => <Checkbox key={u.username} checked={members.includes(u.username)} onChange={(v) => setMembers(v ? [...members, u.username] : members.filter((x) => x !== u.username))} label={u.username} />)}
          </div>
        </div>
      </div>
    </Modal>
  );
}

export default function Users({ me }: { me: Me }) {
  const { confirm } = useUI();
  const [tab, setTab] = useState<"users" | "groups" | "devices">("users");
  const [editUser, setEditUser] = useState<User | null | undefined>(undefined);
  const [editGroup, setEditGroup] = useState<Group | null | undefined>(undefined);
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<User[]>("/api/users") });
  // Opened from the global search: edit that user once the list is there.
  const [wanted, setWanted] = useState<string | null>(null);
  useIntent("users", (i) => { setTab("users"); setWanted(i.name); });
  useEffect(() => {
    const u = wanted && users.data?.find((x) => x.username === wanted);
    if (u) { setEditUser(u); setWanted(null); }
  }, [wanted, users.data]);
  const groups = useQuery({ queryKey: ["groups"], queryFn: () => api.get<Group[]>("/api/groups") });
  const delUser = useAction((p: { name: string; home: boolean }) => api.del(`/api/users/${encodeURIComponent(p.name)}${p.home ? "?removeHome=1" : ""}`), { success: tr("User deleted") });
  const reset2fa = useAction((n: string) => api.post(`/api/users/${encodeURIComponent(n)}/2fa/reset`), { success: tr("Two-factor authentication reset") });
  const delPasskeys = useAction((n: string) => api.del(`/api/users/${encodeURIComponent(n)}/passkeys`), { success: tr("Passkeys removed") });
  const delGroup = useAction((n: string) => api.del(`/api/groups/${n}`), { success: tr("Group deleted") });
  const userGroups = (groups.data ?? []).filter((g) => !g.system);
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares") });
  // Simple mode: who can open which folder; SSH, Docker and SMB badges in advanced mode.
  const simple = simpleMode(useUILevel(me));
  const foldersOf = (u: User) => (shares.data ?? []).map((sh) => ({ sh, ...effectivePerm(sh.permissions, u.username, u.groups) })).filter((x) => x.perm !== "none");

  return (
    <div>
      <PageHeader title={tr("Users and groups")} subtitle={simple ? tr("The people who use the NAS, and the folders they can open") : tr("NAS accounts (web interface, SMB, NFS, SSH)")} icon={<UsersIcon size={20} />} actions={tab === "devices" ? undefined : tab === "users"
        ? <Button variant="primary" icon={<UserPlus size={15} />} onClick={() => setEditUser(null)}>{tr("New user")}</Button>
        : <Button variant="primary" icon={<Plus size={15} />} onClick={() => setEditGroup(null)}>{tr("New group")}</Button>} />
      <Tabs value={tab} onChange={setTab} tabs={[{ id: "users", label: tr("Users ({0})", users.data?.length ?? 0) }, { id: "groups", label: tr("Groups ({0})", userGroups.length) }, { id: "devices", label: tr("Devices") }]} />
      <ErrorBox error={users.error || groups.error} />
      {tab === "devices" ? <AdminDevices /> : tab === "users" ? (
        <Card pad={false}>
          {users.isLoading ? <Spinner /> : (
            <div className="overflow-x-auto">
              <table className="table">
                <thead><tr><th>{tr("User")}</th><th>{tr("Role")}</th><th>{tr("Groups")}</th><th>{tr("Folders")}</th>{!simple && <th>{tr("Access")}</th>}{!simple && <th>{tr("Created on")}</th>}<th /></tr></thead>
                <tbody>
                  {users.data?.map((u) => (
                    <tr key={u.username} className={u.disabled ? "opacity-60" : ""}>
                      <td>
                        <div className="flex items-center gap-3">
                          <span className="flex h-8 w-8 items-center justify-center rounded-full bg-gradient-to-br from-accent to-accent-2 text-[12px] font-semibold text-white">{u.username[0].toUpperCase()}</span>
                          <div><div className="font-medium">{u.username}{u.username === me.username && <span className="text-muted"> {tr("(you)")}</span>}</div><div className="text-muted text-[12px]">{u.fullName || u.email}</div></div>
                        </div>
                      </td>
                      <td>{u.role === "admin" ? <Badge tone="accent"><Shield size={11} /> {" "}{tr("Admin")}</Badge> : <Badge>{tr("User")}</Badge>}{u.disabled && <span className="ml-1"><Badge tone="danger">{tr("Disabled")}</Badge></span>}</td>
                      <td className="text-[12.5px]">{u.groups.join(", ") || <span className="text-muted">—</span>}</td>
                      <td className="max-w-[16rem] text-[12.5px]">{(() => { const list = foldersOf(u); return list.length === 0 ? <span className="text-muted">{tr("None")}</span> : <span title={list.map((x) => `${x.sh.name} (${x.perm === "rw" ? tr("read and write") : tr("read only")})`).join(", ")}>{list.slice(0, 3).map((x) => x.sh.name).join(", ")}{list.length > 3 ? " " + trn(list.length - 3, "and {0} more", "and {0} more") : ""}</span>; })()}</td>
                      {!simple && <td className="space-x-1">{u.source && <Badge tone="accent">{u.source === "ad" ? "Active Directory" : "LDAP"}</Badge>}{u.ssh && <Badge>SSH</Badge>}{u.docker && <Badge>{tr("Docker")}</Badge>}<Badge>SMB</Badge>{u.twoFactor && <Badge tone="ok">2FA</Badge>}{!!u.passkeys && <Badge tone="ok">{trn(u.passkeys, "{0} passkey", "{0} passkeys")}</Badge>}</td>}
                      {!simple && <td className="text-muted text-[12.5px]">{dateTime(u.createdAt)}</td>}
                      <td className="text-right whitespace-nowrap">
                        <Button size="sm" variant="ghost" icon={<Edit3 size={14} />} onClick={() => setEditUser(u)} />
                        {u.twoFactor && u.username !== me.username && <Button size="sm" variant="ghost" title={tr("Reset two-factor authentication")} icon={<ShieldOff size={14} />} onClick={async () => { if (await confirm({ title: tr("Reset two-factor authentication for {0}?", u.username), text: tr("Use if the user has lost their phone and backup codes. They will be able to sign in with their password alone and then set it up again."), danger: true })) reset2fa.mutate(u.username); }} />}
                        {!!u.passkeys && <Button size="sm" variant="ghost" title={tr("Remove passkeys")} icon={<FingerprintPattern size={14} />} onClick={async () => { if (await confirm({ title: tr("Remove the passkeys of {0}?", u.username), text: tr("Use if a device was lost or stolen. The user signs in with their password (and two-factor code) and can add passkeys again."), danger: true })) delPasskeys.mutate(u.username); }} />}
                        {u.username !== me.username && <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={async () => {
                          if (await confirm({ title: tr("Delete {0}?", u.username), text: tr("The Linux and Samba account will be deleted. Its home folder too."), danger: true, typeToConfirm: u.username })) delUser.mutate({ name: u.username, home: true });
                        }} />}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      ) : (
        <Card pad={false}>
          {groups.isLoading ? <Spinner /> : userGroups.length === 0 ? <Empty icon={<UsersIcon />} title={tr("No groups")} text={tr("Groups simplify permission management on shares.")} /> : (
            <table className="table">
              <thead><tr><th>{tr("Group")}</th><th>GID</th><th>{tr("Members")}</th><th /></tr></thead>
              <tbody>
                {userGroups.map((g) => (
                  <tr key={g.name}>
                    <td className="font-medium">{g.name}</td><td className="mono text-muted">{g.gid}</td><td className="text-[12.5px]">{g.members.join(", ") || "—"}</td>
                    <td className="text-right">
                      <Button size="sm" variant="ghost" icon={<Edit3 size={14} />} onClick={() => setEditGroup(g)} />
                      <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={async () => { if (await confirm({ title: tr("Delete group {0}?", g.name), text: tr("Their permissions on shares will be removed."), danger: true })) delGroup.mutate(g.name); }} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </Card>
      )}
      {editUser !== undefined && <UserModal user={editUser} groups={userGroups} shares={shares.data ?? []} taken={(users.data ?? []).map((u) => u.username)} onClose={() => setEditUser(undefined)} />}
      {editGroup !== undefined && <GroupModal group={editGroup} users={users.data ?? []} onClose={() => setEditGroup(undefined)} />}
    </div>
  );
}
