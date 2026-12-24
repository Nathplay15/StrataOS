import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArchiveRestore, ArrowDownToLine, ArrowRightLeft, Cpu, ExternalLink, Film, FolderLock, KeyRound, MonitorPlay, RefreshCw, Trash2, Users } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { Badge, Button, Card, Checkbox, ErrorBox, Field, Input, Modal, Notice, PageHeader, Spinner, Switch, useUI } from "../../components/ui";
import { FolderPicker } from "../../components/FolderPicker";
import { dateTime } from "../../lib/format";
import { ComponentUninstallModal, AppUninstallModal } from "../../components/Uninstall";
import { AppLink } from "../../components/AppLink";
import type { AppStoreData, User } from "../../lib/types";
import { KindBadge, LicenseBadge } from "./appKinds";
import { adviceText, folderChanges, libraryKindLabel, type MediaBackup, type MediaServer } from "./mediaServers";

// Jellyfin and Plex, integrated with the NAS: installed from their makers'
// own repositories (package) or as an App Center container, with the shared
// folders they see, their libraries, the graphics card, the accounts
// (Jellyfin) and the claim (Plex). Simple mode keeps the paths and the
// technical words out.

const ICONS = { jellyfin: { icon: Film, colors: ["#a855f7", "#0ea5e9"] }, plex: { icon: MonitorPlay, colors: ["#facc15", "#ca8a04"] } } as const;

function ServerIcon({ id, size = 44 }: { id: string; size?: number }) {
  const m = ICONS[id as keyof typeof ICONS] ?? ICONS.jellyfin;
  const I = m.icon;
  return <div className="flex shrink-0 items-center justify-center rounded-xl text-white" style={{ width: size, height: size, background: `linear-gradient(145deg, ${m.colors[0]}, ${m.colors[1]})` }}><I size={size * 0.5} /></div>;
}

/** The address users open (Plex's web app is under /web). */
const openURL = (m: MediaServer) => `http://${location.hostname}:${m.port}${m.id === "plex" ? "/web" : "/"}`;

/** Installs as a container with the App Center's defaults (data on the data volume, media shares). */
function useContainerInstall(id: string) {
  const apps = useQuery({ queryKey: ["apps"], queryFn: () => api.get<AppStoreData>("/api/apps") });
  return useAction(() => {
    const app = apps.data?.apps.find((a) => a.id === id);
    if (!app) throw new Error(tr("The app list is not loaded yet"));
    const values = Object.fromEntries(app.vars.map((v) => [v.key, v.default ?? ""]));
    return api.post(`/api/apps/${id}/install`, { name: id, values });
  });
}

function Install({ m }: { m: MediaServer }) {
  const simple = simpleMode(useUILevel());
  const native = useAction(() => api.post(`/api/system/components/${m.id}/install`));
  const container = useContainerInstall(m.id);
  const advised = m.advice.mode;
  const other = advised === "native" ? "container" : m.nativeSupported ? "native" : "";
  const run = (mode: string) => (mode === "native" ? native.mutate() : container.mutate());
  const label = (mode: string) => (mode === "native" ? tr("Install as a package") : tr("Install as an app (container)"));
  return (
    <div className="space-y-3">
      {m.license === "proprietary" && <Notice>{tr("Plex is proprietary software: you need a free Plex account, and some features (hardware transcoding, downloads) need a paid Plex Pass.")}</Notice>}
      <p className="text-[13px]">{adviceText(m.advice)}</p>
      <div className="flex flex-wrap gap-2">
        {advised && <Button variant="primary" loading={native.isPending || container.isPending} onClick={() => run(advised)}>{simple ? tr("Install") : label(advised)}</Button>}
        {other && !simple && <Button onClick={() => run(other)}>{label(other)}</Button>}
      </div>
      {other && simple && <p className="text-muted text-[12px]">{tr("Another way to install it is offered in advanced mode.")}</p>}
    </div>
  );
}

function Folders({ m }: { m: MediaServer }) {
  const simple = simpleMode(useUILevel());
  const [chosen, setChosen] = useState(() => new Map(m.binds.map((b) => [b.src, !!b.rw])));
  const save = useAction(() => api.put(`/api/mediaservers/${m.id}/folders`, { folders: [...chosen].map(([src, rw]) => ({ src, rw })) }));
  // Shares, plus the folders it has that are not shares (a moved container's).
  const rows = [...m.shares.map((s) => ({ src: s.path, name: s.name })), ...m.binds.filter((b) => !m.shares.some((s) => s.path === b.src)).map((b) => ({ src: b.src, name: b.share || b.src }))];
  const changed = folderChanges(m.binds, chosen);
  return (
    <div>
      <h3 className="mb-1 flex items-center gap-2 text-[13px] font-semibold"><FolderLock size={15} className="text-accent" />{tr("Shared folders it can see")}</h3>
      <p className="text-muted mb-2 text-[12.5px]">{tr("Only these folders are visible to it, read-only unless you allow changes (deleting files, saving subtitles or artwork next to them).")}</p>
      <div className="space-y-1.5">
        {rows.map((r) => {
          const on = chosen.has(r.src);
          const bind = m.binds.find((b) => b.src === r.src);
          return (
            <div key={r.src} className="flex flex-wrap items-center gap-x-4 gap-y-1">
              <Checkbox checked={on} onChange={(v) => { const n = new Map(chosen); if (v) n.set(r.src, false); else n.delete(r.src); setChosen(n); }}
                label={<span className="text-[13px]">{r.name}{!simple && <span className="mono text-muted text-[11.5px]"> {r.src}{bind && bind.dst !== bind.src ? ` → ${bind.dst}` : ""}</span>}</span>} />
              {on && <Switch checked={!!chosen.get(r.src)} onChange={(v) => setChosen(new Map(chosen).set(r.src, v))} label={<span className="text-[12.5px]">{tr("May change files")}</span>} />}
            </div>
          );
        })}
        {rows.length === 0 && <p className="text-muted text-[12.5px]">{tr("No shared folder yet: create a \"Media\" (or Films, Music, Photos) shared folder first.")}</p>}
      </div>
      {changed && <Button className="mt-2" size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Apply (restarts it)")}</Button>}
    </div>
  );
}

function AdminPassword() {
  const [shown, setShown] = useState<{ user: string; password: string } | null>(null);
  const show = useAction(() => api.get<{ user: string; password: string }>("/api/mediaservers/jellyfin/admin"), { onDone: setShown });
  return shown ? (
    <span className="text-[13px]">{tr("Account {0}, password", shown.user)} <span className="mono rounded bg-panel-2 px-1.5 py-0.5" data-jellyfin-password>{shown.password}</span></span>
  ) : <Button size="sm" icon={<KeyRound size={13} />} loading={show.isPending} onClick={() => show.mutate()}>{tr("Show the administrator password")}</Button>;
}

function APIKey() {
  const [key, setKey] = useState("");
  const save = useAction(() => api.put("/api/mediaservers/jellyfin/apikey", { key }), { success: tr("Saved") });
  return (
    <Notice tone="warn">
      <div className="space-y-2">
        <div>{tr("Jellyfin was set up by hand: StrataOS cannot make its libraries until you give it an API key (in Jellyfin: Dashboard → API keys → +).")}</div>
        <div className="flex gap-2"><Input className="mono" value={key} placeholder={tr("API key")} onChange={(e) => setKey(e.target.value)} /><Button loading={save.isPending} disabled={key.trim().length < 16} onClick={() => save.mutate()}>{tr("Save")}</Button></div>
      </div>
    </Notice>
  );
}

type Account = { user: string; password?: string; existed?: boolean };

function AccountsModal({ m, onClose }: { m: MediaServer; onClose: () => void }) {
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<User[]>("/api/users") });
  const [chosen, setChosen] = useState<string[]>([]);
  const [made, setMade] = useState<Account[] | null>(null);
  const create = useAction(() => api.post<{ accounts: Account[] }>("/api/mediaservers/jellyfin/accounts", { users: chosen }), { onDone: (r) => setMade(r.accounts) });
  const list = (users.data ?? []).filter((u) => !u.disabled && u.username !== m.admin);
  return (
    <Modal open onClose={onClose} title={tr("Jellyfin accounts for the family")} footer={made ? <Button onClick={onClose}>{tr("Close")}</Button> : <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={chosen.length === 0} loading={create.isPending} onClick={() => create.mutate()}>{tr("Create the accounts")}</Button>
    </>}>
      {made ? (
        <div className="space-y-3" data-jellyfin-accounts>
          <Notice>{tr("Give each person their first password now: it is shown only once. They can change it in Jellyfin (their profile).")}</Notice>
          <table className="w-full text-[13px]"><tbody>
            {made.map((a) => <tr key={a.user}><td className="py-1 pr-4">{a.user}</td><td className="mono">{a.existed ? <span className="text-muted">{tr("already has an account")}</span> : a.password}</td></tr>)}
          </tbody></table>
        </div>
      ) : (
        <div className="space-y-3">
          <p className="text-[13px]">{tr("Each person chosen gets a Jellyfin account with the same name, able to watch every library.")}</p>
          {users.isLoading ? <Spinner /> : list.map((u) => (
            <div key={u.username}><Checkbox checked={chosen.includes(u.username)} onChange={(v) => setChosen(v ? [...chosen, u.username] : chosen.filter((x) => x !== u.username))} label={<span className="text-[13px]">{u.fullName || u.username}{m.accounts.includes(u.username) && <span className="text-muted"> · {tr("has an account")}</span>}</span>} /></div>
          ))}
          <ErrorBox error={create.error} />
        </div>
      )}
    </Modal>
  );
}

function Claim() {
  const [code, setCode] = useState("");
  const claim = useAction(() => api.post("/api/mediaservers/plex/claim", { code: code.trim() }));
  return (
    <Notice>
      <div className="space-y-2" data-plex-claim>
        <div className="font-medium">{tr("Last step: link Plex to your Plex account")}</div>
        <ol className="list-decimal space-y-1 pl-5">
          <li>{tr("Open")} <a className="text-accent underline" href="https://www.plex.tv/claim/" target="_blank" rel="noreferrer">plex.tv/claim</a> {tr("and sign in (the account is free).")}</li>
          <li>{tr("Copy the code shown (it starts with claim- and is valid for 4 minutes) and paste it here.")}</li>
        </ol>
        <div className="flex gap-2"><Input className="mono" placeholder="claim-…" value={code} onChange={(e) => setCode(e.target.value)} /><Button variant="primary" loading={claim.isPending} disabled={!code.trim().startsWith("claim-")} onClick={() => claim.mutate()}>{tr("Link")}</Button></div>
      </div>
    </Notice>
  );
}

/** Puts a backup made by a backup task back (settings, libraries, accounts, what was watched). */
function RestoreModal({ m, onClose }: { m: MediaServer; onClose: () => void }) {
  const { confirm } = useUI();
  const simple = simpleMode(useUILevel());
  const list = useQuery({ queryKey: ["mediaserver-backups", m.id], queryFn: () => api.get<MediaBackup[]>(`/api/mediaservers/${m.id}/backups`) });
  const [folder, setFolder] = useState("");
  const restore = useAction((b: { task?: string; point?: string; path: string }) => api.post(`/api/mediaservers/${m.id}/restore`, b), { onDone: onClose });
  const ask = async (b: { task?: string; point?: string; path: string }, when: string) => {
    if (await confirm({ title: tr("Restore {0}?", m.name), text: tr("{0} is stopped and its settings, libraries and accounts are replaced by the backup of {1}. Your films and music are not touched. If it does not start again, it is put back as it was.", m.name, when), danger: true, confirm: tr("Restore") })) restore.mutate(b);
  };
  return (
    <Modal open onClose={onClose} title={tr("Restore {0} from a backup", m.name)} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <div className="space-y-3">
        {list.isLoading && <Spinner />}
        {list.data && list.data.length === 0 && <Notice>{tr("No backup of {0} was found. Add it to a backup task (Backup → the task → Media servers), or choose the folder of a backup below.", m.name)}</Notice>}
        {list.data?.map((b) => (
          <div key={b.task + b.path} className="flex flex-wrap items-center gap-3 rounded-xl border border-line bg-panel-2 px-3 py-2.5">
            <div className="min-w-0 flex-1 text-[12.5px]">
              <div className="font-medium">{dateTime(b.date)}</div>
              <div className="text-muted text-[11.5px]">{tr("In “{0}”", b.taskName)}{!simple ? ` · ${b.path}` : ""}</div>
            </div>
            <Button size="sm" icon={<ArchiveRestore size={13} />} loading={restore.isPending && restore.variables?.path === b.path} onClick={() => ask({ task: b.task, point: b.point, path: b.path }, dateTime(b.date))}>{tr("Restore")}</Button>
          </div>
        ))}
        {!simple && (
          <Field label={tr("Or the folder of a backup on the NAS")} hint={tr("The folder mediaservers/{0} of a backup (restored first with Backup → Restore if needed).", m.id)}>
            <div className="flex gap-2">
              <div className="flex-1"><FolderPicker value={folder} onChange={setFolder} label={tr("Folder")} /></div>
              <Button disabled={!folder} onClick={() => ask({ path: folder }, folder)}>{tr("Restore")}</Button>
            </div>
          </Field>
        )}
        <ErrorBox error={list.error || restore.error} />
      </div>
    </Modal>
  );
}

function Installed({ m }: { m: MediaServer }) {
  const simple = simpleMode(useUILevel());
  const setup = useAction(() => api.post(`/api/mediaservers/${m.id}/setup`));
  const update = useAction(() => api.post(`/api/mediaservers/${m.id}/update`));
  const migrate = useAction(() => api.post(`/api/mediaservers/${m.id}/migrate`));
  const ldap = useAction(() => api.post("/api/mediaservers/jellyfin/ldap"));
  const [removing, setRemoving] = useState(false);
  const [accounts, setAccounts] = useState(false);
  const [restoring, setRestoring] = useState(false);
  const native = m.mode === "native";
  return (
    <div className="space-y-4">
      <p className="text-muted text-[12.5px]">{native
        ? tr("Installed as a package from its maker's repository: it runs on the NAS in a sandbox and is updated with the system updates.")
        : tr("Installed as an app (Docker container): updated from the App Center.")}</p>
      {m.problem && <Notice tone="warn"><div>{tr("Not everything could be set up:")} <span className="text-[12.5px]">{m.problem}</span></div></Notice>}
      {m.migratedFrom && <Notice>{tr("Its data was moved from the app \"{0}\", which is kept stopped. Once everything works, uninstall that app from the App Center to free space.", m.migratedFrom)}</Notice>}
      {m.id === "plex" && !m.claimed && <Claim />}
      {m.id === "jellyfin" && !m.connected && !m.admin && <APIKey />}
      {m.canMigrate && (
        <Notice>
          <div className="space-y-2">
            <div>{tr("This server can run from its maker's package instead of the container: less memory, the graphics card used directly. Libraries, accounts and what was watched are kept.")}</div>
            <Button size="sm" icon={<ArrowRightLeft size={13} />} loading={migrate.isPending} onClick={() => migrate.mutate()}>{tr("Move to the package")}</Button>
          </div>
        </Notice>
      )}
      <div className="grid gap-4 md:grid-cols-2">
        <Folders key={m.binds.map((b) => b.src + b.rw).join("|")} m={m} />
        <div className="space-y-3">
          <div>
            <h3 className="mb-1 flex items-center gap-2 text-[13px] font-semibold"><Film size={15} className="text-accent" />{tr("Libraries")}</h3>
            {m.plan.length === 0 ? <p className="text-muted text-[12.5px]">{tr("No media folder found among the folders it sees.")}</p> : (
              <ul className="space-y-0.5 text-[13px]">
                {m.plan.map((l) => <li key={l.name}>{l.name} <span className="text-muted text-[12px]">· {libraryKindLabel(l.kind)}{m.libraries.includes(l.name) ? "" : " · " + tr("not made yet")}</span></li>)}
              </ul>
            )}
          </div>
          <div>
            <h3 className="mb-1 flex items-center gap-2 text-[13px] font-semibold"><Cpu size={15} className="text-accent" />{tr("Video conversion")}</h3>
            <p className="text-[12.5px] text-muted">{m.hw ? tr("Uses the graphics card ({0}).", m.hw === "qsv" ? "Intel Quick Sync" : "VA-API") : m.gpu ? tr("A graphics card is present: set it up again to use it.") : tr("No graphics card for video here: the processor converts videos when needed.")}</p>
          </div>
          {m.id === "jellyfin" && (m.admin || m.connected) && (
            <div className="space-y-2">
              <h3 className="flex items-center gap-2 text-[13px] font-semibold"><Users size={15} className="text-accent" />{tr("Accounts")}</h3>
              {m.admin && <AdminPassword />}
              <div className="flex flex-wrap gap-2">
                <Button size="sm" onClick={() => setAccounts(true)}>{tr("Accounts for the family")}</Button>
                {m.directory && !m.ldap && <Button size="sm" loading={ldap.isPending} onClick={() => ldap.mutate()}>{tr("Sign in with the directory accounts")}</Button>}
              </div>
              {m.ldap && <p className="text-[12.5px] text-ok">{tr("The accounts of the directory sign in to Jellyfin.")}</p>}
            </div>
          )}
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2 border-t border-line pt-3">
        <a href={openURL(m)} target="_blank" rel="noreferrer"><Button variant="primary" icon={<ExternalLink size={14} />}>{tr("Open")}</Button></a>
        <Button icon={<RefreshCw size={14} />} loading={setup.isPending} onClick={() => setup.mutate()}>{tr("Set up again")}</Button>
        {native && <Button icon={<ArrowDownToLine size={14} />} loading={update.isPending} onClick={() => update.mutate()}>{tr("Update now")}</Button>}
        {native && <Button icon={<ArchiveRestore size={14} />} onClick={() => setRestoring(true)}>{tr("Restore a backup")}</Button>}
        {!simple && !native && <AppLink to="/docker/stacks"><Button variant="ghost">{tr("Manage")}</Button></AppLink>}
        <Button variant="ghost" className="ml-auto text-danger" icon={<Trash2 size={14} />} onClick={() => setRemoving(true)}>{tr("Uninstall")}</Button>
      </div>
      {removing && (native ? <ComponentUninstallModal id={m.id} label={m.name} onClose={() => setRemoving(false)} /> : <AppUninstallModal stack={m.stack!} name={m.name} onClose={() => setRemoving(false)} />)}
      {accounts && <AccountsModal m={m} onClose={() => setAccounts(false)} />}
      {restoring && <RestoreModal m={m} onClose={() => setRestoring(false)} />}
    </div>
  );
}

export default function MediaServers() {
  const { data, isLoading, error } = useQuery({ queryKey: ["mediaservers"], queryFn: () => api.get<MediaServer[]>("/api/mediaservers") });
  return (
    <div>
      <PageHeader title={tr("Media servers")} subtitle={tr("Jellyfin and Plex, set up with your shared folders")} icon={<Film size={20} />} actions={<AppLink to="/apps"><Button>{tr("App Center")}</Button></AppLink>} />
      {isLoading ? <Spinner /> : error ? <ErrorBox error={error} /> : (
        <div className="space-y-5">
          {(data ?? []).map((m) => (
            <Card key={m.id} id={`mediaserver-${m.id}`}>
              <div className="mb-4 flex items-start gap-4" data-mediaserver={m.id}>
                <ServerIcon id={m.id} />
                <div className="min-w-0">
                  <h2 className="text-[16px] font-semibold">{m.name}</h2>
                  <span className="flex flex-wrap items-center gap-1.5">
                    {m.mode && <KindBadge kind={m.mode === "native" ? "package" : "container"} />}
                    <LicenseBadge license={m.license} />
                    {m.mode ? <Badge tone={m.running ? "ok" : "warn"} dot>{m.running ? tr("Running") : tr("Stopped")}</Badge> : <Badge>{tr("Not installed")}</Badge>}
                  </span>
                </div>
              </div>
              {m.mode ? <Installed m={m} /> : <Install m={m} />}
            </Card>
          ))}
        </div>
      )}
    </div>
  );
}

