import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, Edit3, Eye, EyeOff, FileUp, FingerprintPattern, KeyRound, MailPlus, Plus, Shield, ShieldOff, Trash2, UserPlus, Users as UsersIcon, Wand2 } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Group, Me, Share, User, UserQuota } from "../lib/types";
import { bytes, dateTime } from "../lib/format";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, IconButton, Input, MenuItem, Modal, Notice, PageHeader, Popover, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";
import { tr, trn } from "../lib/i18n";
import { accessOf } from "../lib/shares";
import { generatePassword, loginOK } from "../lib/userImport";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { useIntent } from "../lib/intent";
import { AdminDevices } from "../components/AdminDevices";
import { AdvancedOptions } from "../components/AdvancedOptions";
import { FolderAccess, accessFor, saveFolderAccess, type AccessMap } from "../components/FolderAccess";
import { PermissionViewer } from "../components/PermissionViewer";
import { RowMenu } from "../components/RowMenu";
import { UserImport } from "../components/UserImport";
import { avatarInitial } from "../lib/avatar";
import { meets } from "../lib/passpolicy";
import { PasswordRules, usePasswordPolicy } from "../components/PasswordRules";
import { InvitationsPanel, InviteModal, PasswordPolicyPanel, useInvites } from "../components/UserInvites";

type Form = { source?: string; username: string; fullName: string; email: string; role: "admin" | "user"; password: string; groups: string[]; ssh: boolean; docker: boolean; disabled: boolean; mustChange: boolean };

/** A login name proposed from the full name: the first name without
 * accents, in lowercase ("Élodie Martin" → "elodie"), then with the
 * initial of the last name or the whole name when it is taken. */
export function suggestLogin(fullName: string, taken: string[]): string {
  const words = fullName.normalize("NFD").replace(/[̀-ͯ]/g, "").toLowerCase().replace(/[^a-z0-9 _-]+/g, " ").split(/\s+/).filter(Boolean);
  if (!words.length) return "";
  const clean = (x: string) => x.replace(/^[^a-z_]+/, "").slice(0, 32);
  const tries = [words[0], words.length > 1 ? `${words[0]}-${words[words.length - 1][0]}` : "", words.join("-")].map(clean).filter(Boolean);
  if (!tries.length) return "";
  for (const t of tries) if (loginOK(t) && !taken.includes(t)) return t;
  for (let i = 2; i < 100; i++) if (!taken.includes(`${tries[0]}${i}`)) return `${tries[0]}${i}`;
  return tries[0] ?? "";
}

/** The steps of a creation wizard, as a short numbered line. */
function Steps<T extends string>({ steps, value }: { steps: [T, string][]; value: T }) {
  return (
    <ol className="mb-4 flex flex-wrap gap-x-4 gap-y-1 text-[12.5px]" aria-label={tr("Steps")}>
      {steps.map(([id, label], i) => <li key={id} aria-current={value === id ? "step" : undefined} className={value === id ? "font-semibold text-accent" : "text-muted"}>{i + 1}. {label}</li>)}
    </ol>
  );
}

type UserTab = "account" | "folders" | "quotas";

/** New user: two steps (the account, then its folders). Editing: tabs
 *  Account / Folder access / Quotas, saved together. */
function UserModal({ user, groups, taken, shares, onClose, tab: firstTab = "account" }: { user: User | null; groups: Group[]; taken: string[]; shares: Share[]; onClose: () => void; tab?: UserTab }) {
  const editing = !!user;
  const [tab, setTab] = useState<UserTab>(editing ? firstTab : "account");
  // The person's own right on each folder (changed here, saved with the account).
  const [access, setAccess] = useState<AccessMap>(() => accessFor(shares, user?.username ?? ""));
  const [f, setF] = useState<Form>(user ? { ...user, password: "", mustChange: !!user.mustChange } : { username: "", fullName: "", email: "", role: "user", password: "", groups: [], ssh: false, docker: false, disabled: false, mustChange: false });
  const policy = usePasswordPolicy();
  // The login follows the full name until it is typed by hand.
  const [loginTyped, setLoginTyped] = useState(editing);
  const [lowered, setLowered] = useState(false);
  const [showPass, setShowPass] = useState(false);
  const loginBad = !editing && !!f.username && !loginOK(f.username);
  const loginTaken = !editing && taken.includes(f.username);
  const passOK = meets(policy, f.username, f.password);
  const accountOK = !!f.username && !loginBad && !loginTaken && (editing ? !f.password || passOK : passOK);
  const save = useAction(async () => {
    if (editing) await api.put(`/api/users/${encodeURIComponent(user!.username)}`, f); else await api.post("/api/users", f);
    await saveFolderAccess(shares, f.username, access);
  }, { success: editing ? tr("User updated") : tr("User created"), onDone: onClose });
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((p) => ({ ...p, [k]: v }));

  const account = (
    <div className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("Full name")}><Input autoFocus={!editing} value={f.fullName} onChange={(e) => { const v = e.target.value; setF((p) => ({ ...p, fullName: v, username: loginTyped ? p.username : suggestLogin(v, taken) })); }} /></Field>
        <Field label={tr("Login name")} hint={editing ? tr("A login name cannot be changed.") : <span className={loginBad || loginTaken ? "text-danger" : undefined}>{loginTaken ? tr("This login name is already used.") + " " : lowered && !loginBad ? tr("Written in lowercase: login names use lowercase letters.") + " " : ""}{tr("Lowercase letters without accents, digits, - or _, no spaces. Used to sign in.")}</span>}>
          <Input value={f.username} disabled={editing} onChange={(e) => { const v = e.target.value; setLoginTyped(true); setLowered(v !== v.toLowerCase()); set("username", v.toLowerCase()); }} />
        </Field>
      </div>
      {f.source ? <Notice>{tr("Directory account: its password and groups are managed in the directory (Active Directory / LDAP).")}</Notice> : (
        <div>
          <Field label={editing ? tr("New password (leave empty to keep unchanged)") : tr("Password")} hint={tr("Used to sign in and to open the shared folders from a computer.")}>
            <div className="flex gap-2">
              <div className="relative min-w-0 flex-1">
                <Input type={showPass ? "text" : "password"} className={showPass ? "mono pr-9" : "pr-9"} autoComplete="new-password" value={f.password} onChange={(e) => set("password", e.target.value)} />
                <IconButton type="button" title={showPass ? tr("Hide the password") : tr("Show the password")} className="absolute right-0.5 top-1/2 -translate-y-1/2" onClick={() => setShowPass(!showPass)}>{showPass ? <EyeOff size={15} /> : <Eye size={15} />}</IconButton>
              </div>
              <Button type="button" icon={<Wand2 size={15} />} onClick={() => { set("password", generatePassword()); setShowPass(true); }}>{tr("Generate")}</Button>
            </div>
          </Field>
          {(!editing || f.password) && <PasswordRules policy={policy} name={f.username} password={f.password} />}
          <div className="mt-2"><Checkbox checked={f.mustChange} onChange={(v) => set("mustChange", v)} label={editing ? tr("Ask for a new password at the next sign-in") : tr("Ask for a new password at the first sign-in")} /></div>
        </div>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="E-mail"><Input type="email" value={f.email} onChange={(e) => set("email", e.target.value)} /></Field>
        <Field label={tr("Role")} hint={f.role === "admin" ? tr("Manages the whole NAS: storage, folders, accounts, settings.") : tr("Uses the folders and apps they are given.")}>
          <Select value={f.role} onChange={(e) => set("role", e.target.value as Form["role"])}>
            <option value="user">{tr("User")}</option>
            <option value="admin">{tr("Administrator")}</option>
          </Select>
        </Field>
      </div>
      {!f.source && groups.length > 0 && (
        <div>
          <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Groups")}</div>
          <div className="flex flex-wrap gap-3">
            {groups.map((g) => <Checkbox key={g.name} checked={f.groups.includes(g.name)} onChange={(v) => set("groups", v ? [...f.groups, g.name] : f.groups.filter((x) => x !== g.name))} label={g.name} />)}
          </div>
        </div>
      )}
      {editing && <Switch checked={f.disabled} onChange={(v) => set("disabled", v)} label={tr("Account disabled")} hint={tr("The person can no longer sign in; files and settings are kept.")} />}
      {!f.source && (
        <AdvancedOptions open={editing && (f.ssh || f.docker)} summary={tr("Command line, containers")}>
          <Switch checked={f.ssh} onChange={(v) => set("ssh", v)} label={tr("Command-line access (SSH)")} hint={tr("For experts: lets this person open a terminal on the NAS with their password. Not needed for files, photos or backups.")} />
          <Switch checked={f.docker} onChange={(v) => set("docker", v)} label={tr("Can manage the containers (Docker)")} hint={tr("Gives full control of the NAS, like an administrator of the system: only for someone you fully trust.")} />
        </AdvancedOptions>
      )}
    </div>
  );
  const folders = (
    <div>
      <p className="mb-2 text-[12.5px] text-muted">{tr("The person's own right on each shared folder. Left on \"—\", the rights of their groups apply.")}</p>
      <FolderAccess shares={shares} who={f.username} groups={f.groups} value={access} onChange={setAccess} />
    </div>
  );

  const footer = editing ? (
    <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!accountOK} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>
  ) : tab === "account" ? (
    <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!accountOK} onClick={() => setTab("folders")}>{tr("Next")}</Button>
    </>
  ) : (
    <>
      <Button onClick={() => setTab("account")}>{tr("Previous")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!accountOK} onClick={() => save.mutate()}>{tr("Create")}</Button>
    </>
  );

  return (
    <Modal open onClose={onClose} title={editing ? tr("Edit {0}", user!.username) : tr("New user")} wide={tab === "folders"} footer={footer}>
      <div data-user-dialog={editing ? "edit" : "create"}>
        {editing
          ? <Tabs value={tab} onChange={setTab} tabs={[{ id: "account", label: tr("Account") }, { id: "folders", label: tr("Folder access") }, { id: "quotas", label: tr("Quotas") }]} />
          : <Steps value={tab} steps={[["account", tr("Account")], ["folders", tr("Folder access")]]} />}
        {tab === "account" ? account : tab === "folders" ? folders : <QuotaEditor user={user!.username} />}
        <div className="mt-4"><ErrorBox error={save.error} /></div>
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
    <div>
      <p className="mb-2 text-[12.5px] text-muted">{tr("Disk space quotas")}</p>
      <div className="divide-y divide-line rounded-[var(--radius-card)] border border-line">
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
    </div>
  );
}

type GroupTab = "members" | "folders";

/** New group: two steps (name and members, then folders). Editing: tabs Members / Folder access. */
function GroupModal({ group, users, shares, onClose, tab: firstTab = "members" }: { group: Group | null; users: User[]; shares: Share[]; onClose: () => void; tab?: GroupTab }) {
  const [tab, setTab] = useState<GroupTab>(group ? firstTab : "members");
  const [name, setName] = useState(group?.name ?? "");
  const [members, setMembers] = useState<string[]>(group?.members ?? []);
  const [access, setAccess] = useState<AccessMap>(() => accessFor(shares, group ? "@" + group.name : ""));
  const nameBad = !group && !!name && !loginOK(name);
  const save = useAction(async () => {
    if (group) await api.put(`/api/groups/${group.name}`, { members }); else await api.post("/api/groups", { name, members });
    await saveFolderAccess(shares, "@" + name, access);
  }, { success: tr("Group saved"), onDone: onClose });
  const ok = !!name && !nameBad;
  const membersPane = (
    <div className="space-y-4">
      <Field label={tr("Name")} hint={group ? undefined : <span className={nameBad ? "text-danger" : undefined}>{tr("Lowercase letters without accents, digits, - or _, no spaces.")}</span>}><Input autoFocus={!group} value={name} disabled={!!group} onChange={(e) => setName(e.target.value.toLowerCase())} /></Field>
      <div>
        <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Members")}</div>
        <div className="grid gap-2 sm:grid-cols-2">
          {users.map((u) => <Checkbox key={u.username} checked={members.includes(u.username)} onChange={(v) => setMembers(v ? [...members, u.username] : members.filter((x) => x !== u.username))} label={u.fullName ? `${u.fullName} (${u.username})` : u.username} />)}
        </div>
      </div>
    </div>
  );
  const folders = (
    <div>
      <p className="mb-2 text-[12.5px] text-muted">{tr("The group's right on each shared folder; its members get it, unless they have their own.")}</p>
      <FolderAccess shares={shares} who={"@" + name} value={access} onChange={setAccess} />
    </div>
  );
  const footer = group ? (
    <><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" disabled={!ok} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button></>
  ) : tab === "members" ? (
    <><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" disabled={!ok} onClick={() => setTab("folders")}>{tr("Next")}</Button></>
  ) : (
    <><Button onClick={() => setTab("members")}>{tr("Previous")}</Button><Button variant="primary" disabled={!ok} loading={save.isPending} onClick={() => save.mutate()}>{tr("Create")}</Button></>
  );
  return (
    <Modal open onClose={onClose} title={group ? tr("Group {0}", group.name) : tr("New group")} footer={footer}>
      <div data-group-dialog={group ? "edit" : "create"}>
        {group
          ? <Tabs value={tab} onChange={setTab} tabs={[{ id: "members", label: tr("Members") }, { id: "folders", label: tr("Folder access") }]} />
          : <Steps value={tab} steps={[["members", tr("Name and members")], ["folders", tr("Folder access")]]} />}
        {tab === "members" ? membersPane : folders}
        <div className="mt-4"><ErrorBox error={save.error} /></div>
      </div>
    </Modal>
  );
}

/** The "Add ▾" button of the users list: create one account, or import several. */
function AddMenu({ onCreate, onImport, onInvite }: { onCreate: () => void; onImport: () => void; onInvite: () => void }) {
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLSpanElement>(null);
  return (
    <>
      <span ref={btn} className="inline-flex"><Button variant="primary" icon={<UserPlus size={15} />} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>{tr("Add")}<ChevronDown size={14} className="-mr-1" /></Button></span>
      {open && (
        <Popover anchor={btn} onClose={() => setOpen(false)} className="min-w-52 p-1" label={tr("Add")}>
          <MenuItem icon={<UserPlus size={15} />} onClick={() => { setOpen(false); onCreate(); }}>{tr("Create a user")}</MenuItem>
          <MenuItem icon={<MailPlus size={15} />} onClick={() => { setOpen(false); onInvite(); }}>{tr("Invite with a link")}</MenuItem>
          <MenuItem icon={<FileUp size={15} />} onClick={() => { setOpen(false); onImport(); }}>{tr("Import from a CSV file")}</MenuItem>
        </Popover>
      )}
    </>
  );
}

export default function Users({ me }: { me: Me }) {
  const { confirm } = useUI();
  const [tab, setTab] = useState<"users" | "groups" | "invites" | "devices" | "advanced">("users");
  const [inviting, setInviting] = useState(false);
  const invites = useInvites();
  const waiting = invites.data?.applications.length ?? 0;
  const [editUser, setEditUser] = useState<{ user: User | null; tab?: UserTab } | undefined>(undefined);
  const [editGroup, setEditGroup] = useState<{ group: Group | null; tab?: GroupTab } | undefined>(undefined);
  const [importing, setImporting] = useState(false);
  const [viewer, setViewer] = useState<{ mode: "user" | "group" | "share"; name: string } | null | undefined>(undefined);
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<User[]>("/api/users") });
  // Opened from the global search: edit that user once the list is there.
  const [wanted, setWanted] = useState<string | null>(null);
  useIntent("users", (i) => { setTab("users"); setWanted(i.name); });
  useEffect(() => {
    const u = wanted && users.data?.find((x) => x.username === wanted);
    if (u) { setEditUser({ user: u }); setWanted(null); }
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
  const foldersOf = (u: User) => (shares.data ?? []).map((sh) => ({ sh, ...accessOf(sh, u.username, u.groups) })).filter((x) => x.perm !== "none");
  const removeUser = async (u: User) => { if (await confirm({ title: tr("Delete {0}?", u.username), text: tr("The Linux and Samba account will be deleted. Its home folder too."), danger: true, typeToConfirm: u.username })) delUser.mutate({ name: u.username, home: true }); };
  const removeGroup = async (g: Group) => { if (await confirm({ title: tr("Delete group {0}?", g.name), text: tr("Their permissions on shares will be removed."), danger: true })) delGroup.mutate(g.name); };
  const viewerButton = <Button icon={<KeyRound size={15} />} onClick={() => setViewer(null)}>{tr("Permission viewer")}</Button>;

  return (
    <div>
      <PageHeader title={tr("Users and groups")} subtitle={simple ? tr("The people who use the NAS, and the folders they can open") : tr("NAS accounts (web interface, SMB, NFS, SSH)")} icon={<UsersIcon size={20} />} actions={tab === "devices" || tab === "advanced" ? undefined : tab === "invites"
        ? <Button variant="primary" icon={<MailPlus size={15} />} onClick={() => setInviting(true)}>{tr("Invite someone")}</Button>
        : tab === "users"
        ? <div className="flex flex-wrap gap-2">{viewerButton}<AddMenu onCreate={() => setEditUser({ user: null })} onImport={() => setImporting(true)} onInvite={() => setInviting(true)} /></div>
        : <div className="flex flex-wrap gap-2">{viewerButton}<Button variant="primary" icon={<Plus size={15} />} onClick={() => setEditGroup({ group: null })}>{tr("New group")}</Button></div>} />
      <Tabs value={tab} onChange={setTab} tabs={[{ id: "users", label: tr("Users ({0})", users.data?.length ?? 0) }, { id: "groups", label: tr("Groups ({0})", userGroups.length) }, { id: "invites", label: waiting ? tr("Invitations ({0})", waiting) : tr("Invitations") }, { id: "devices", label: tr("Devices") }, { id: "advanced", label: tr("Advanced") }]} />
      <ErrorBox error={users.error || groups.error} />
      {tab === "users" && waiting > 0 && <div className="mb-3"><Notice>{trn(waiting, "{0} person asks for an account through an invitation link.", "{0} people ask for an account through an invitation link.")} <button type="button" className="font-medium text-accent underline" onClick={() => setTab("invites")}>{tr("See the requests")}</button></Notice></div>}
      {tab === "devices" ? <AdminDevices /> : tab === "advanced" ? <PasswordPolicyPanel simple={simple} /> : tab === "invites" ? <InvitationsPanel onInvite={() => setInviting(true)} /> : tab === "users" ? (
        <Card pad={false} className="@container">
          {users.isLoading ? <Spinner /> : (
            <table className="table">
              <thead><tr><th>{tr("User")}</th><th className="hidden @md:table-cell">{tr("Role")}</th><th className="hidden @3xl:table-cell">{tr("Groups")}</th><th className="hidden @xl:table-cell">{tr("Folders")}</th>{!simple && <th className="hidden @4xl:table-cell">{tr("Access")}</th>}{!simple && <th className="hidden @5xl:table-cell">{tr("Created on")}</th>}<th className="w-0"><span className="sr-only">{tr("Actions")}</span></th></tr></thead>
              <tbody>
                {users.data?.map((u) => (
                  <tr key={u.username} data-user={u.username} className={u.disabled ? "opacity-60" : ""} onDoubleClick={() => setEditUser({ user: u })}>
                    <td>
                      <div className="flex items-center gap-3">
                        <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-accent to-accent-2 text-[12px] font-semibold text-white">{avatarInitial(u)}</span>
                        <div className="min-w-0">
                          <div className="font-medium">{u.username}{u.username === me.username && <span className="text-muted"> {tr("(you)")}</span>}</div>
                          <div className="truncate text-muted text-[12px]">{u.fullName || u.email}</div>
                          <div className="mt-0.5 flex gap-1 @md:hidden">{u.role === "admin" && <Badge tone="accent">{tr("Admin")}</Badge>}{u.disabled && <Badge tone="danger">{tr("Disabled")}</Badge>}</div>
                          {(u.mustChange || u.passwordState) && <div className="mt-0.5 flex gap-1" data-password-badge>{u.mustChange ? <Badge>{tr("New password asked")}</Badge> : u.passwordState === "expired" ? <Badge tone="danger">{tr("Password expired")}</Badge> : <Badge tone="warn">{tr("Password expires {0}", dateTime(u.passwordExpires ?? ""))}</Badge>}</div>}
                        </div>
                      </div>
                    </td>
                    <td className="hidden @md:table-cell">{u.role === "admin" ? <Badge tone="accent"><Shield size={11} /> {" "}{tr("Admin")}</Badge> : <Badge>{tr("User")}</Badge>}{u.disabled && <span className="ml-1"><Badge tone="danger">{tr("Disabled")}</Badge></span>}</td>
                    <td className="hidden text-[12.5px] @3xl:table-cell">{u.groups.join(", ") || <span className="text-muted">—</span>}</td>
                    <td className="hidden max-w-[16rem] text-[12.5px] @xl:table-cell">{(() => { const list = foldersOf(u); return list.length === 0 ? <span className="text-muted">{tr("None")}</span> : <span title={list.map((x) => `${x.sh.name} (${x.perm === "rw" ? tr("read and write") : tr("read only")})`).join(", ")}>{list.slice(0, 3).map((x) => x.sh.name).join(", ")}{list.length > 3 ? " " + trn(list.length - 3, "and {0} more", "and {0} more") : ""}</span>; })()}</td>
                    {!simple && <td className="hidden space-x-1 @4xl:table-cell">{u.source && <Badge tone="accent">{u.source === "ad" ? "Active Directory" : "LDAP"}</Badge>}{u.ssh && <Badge>SSH</Badge>}{u.docker && <Badge>{tr("Docker")}</Badge>}<Badge>SMB</Badge>{u.twoFactor && <Badge tone="ok">2FA</Badge>}{!!u.passkeys && <Badge tone="ok">{trn(u.passkeys, "{0} passkey", "{0} passkeys")}</Badge>}</td>}
                    {!simple && <td className="hidden text-muted text-[12.5px] @5xl:table-cell">{dateTime(u.createdAt)}</td>}
                    <td className="text-right whitespace-nowrap">
                      <RowMenu name={u.username}>
                        <MenuItem icon={<Edit3 size={15} />} onClick={() => setEditUser({ user: u })}>{tr("Edit")}</MenuItem>
                        <MenuItem icon={<KeyRound size={15} />} onClick={() => setEditUser({ user: u, tab: "folders" })}>{tr("Folder access")}</MenuItem>
                        <MenuItem icon={<Eye size={15} />} onClick={() => setViewer({ mode: "user", name: u.username })}>{tr("Permission viewer")}</MenuItem>
                        {u.twoFactor && u.username !== me.username && <MenuItem icon={<ShieldOff size={15} />} onClick={async () => { if (await confirm({ title: tr("Reset two-factor authentication for {0}?", u.username), text: tr("Use if the user has lost their phone and backup codes. They will be able to sign in with their password alone and then set it up again."), danger: true })) reset2fa.mutate(u.username); }}>{tr("Reset two-factor authentication")}</MenuItem>}
                        {!!u.passkeys && <MenuItem icon={<FingerprintPattern size={15} />} onClick={async () => { if (await confirm({ title: tr("Remove the passkeys of {0}?", u.username), text: tr("Use if a device was lost or stolen. The user signs in with their password (and two-factor code) and can add passkeys again."), danger: true })) delPasskeys.mutate(u.username); }}>{tr("Remove passkeys")}</MenuItem>}
                        {u.username !== me.username && <MenuItem danger icon={<Trash2 size={15} />} onClick={() => removeUser(u)}>{tr("Delete")}</MenuItem>}
                      </RowMenu>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </Card>
      ) : (
        <Card pad={false} className="@container">
          {groups.isLoading ? <Spinner /> : userGroups.length === 0 ? <Empty icon={<UsersIcon />} title={tr("No groups")} text={tr("Groups simplify permission management on shares.")} action={<Button variant="primary" icon={<Plus size={15} />} onClick={() => setEditGroup({ group: null })}>{tr("New group")}</Button>} /> : (
            <table className="table">
              <thead><tr><th>{tr("Group")}</th>{!simple && <th className="hidden @xl:table-cell">GID</th>}<th>{tr("Members")}</th><th className="w-0"><span className="sr-only">{tr("Actions")}</span></th></tr></thead>
              <tbody>
                {userGroups.map((g) => (
                  <tr key={g.name} data-group={g.name} onDoubleClick={() => setEditGroup({ group: g })}>
                    <td className="font-medium">{g.name}</td>{!simple && <td className="mono hidden text-muted @xl:table-cell">{g.gid}</td>}<td className="text-[12.5px]">{g.members.join(", ") || "—"}</td>
                    <td className="text-right">
                      <RowMenu name={g.name}>
                        <MenuItem icon={<Edit3 size={15} />} onClick={() => setEditGroup({ group: g })}>{tr("Edit")}</MenuItem>
                        <MenuItem icon={<KeyRound size={15} />} onClick={() => setEditGroup({ group: g, tab: "folders" })}>{tr("Folder access")}</MenuItem>
                        <MenuItem icon={<Eye size={15} />} onClick={() => setViewer({ mode: "group", name: g.name })}>{tr("Permission viewer")}</MenuItem>
                        <MenuItem danger icon={<Trash2 size={15} />} onClick={() => removeGroup(g)}>{tr("Delete")}</MenuItem>
                      </RowMenu>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </Card>
      )}
      {editUser !== undefined && <UserModal user={editUser.user} tab={editUser.tab} groups={userGroups} shares={shares.data ?? []} taken={(users.data ?? []).map((u) => u.username)} onClose={() => setEditUser(undefined)} />}
      {editGroup !== undefined && <GroupModal group={editGroup.group} tab={editGroup.tab} users={users.data ?? []} shares={shares.data ?? []} onClose={() => setEditGroup(undefined)} />}
      {importing && <UserImport taken={(users.data ?? []).map((u) => u.username)} groups={userGroups.map((g) => g.name)} onClose={() => setImporting(false)} />}
      {inviting && <InviteModal groups={userGroups.map((g) => g.name)} onClose={() => { setInviting(false); setTab("invites"); }} />}
      {viewer !== undefined && <PermissionViewer users={users.data ?? []} groups={userGroups} shares={shares.data ?? []} initial={viewer ?? undefined} onClose={() => setViewer(undefined)} />}
    </div>
  );
}
