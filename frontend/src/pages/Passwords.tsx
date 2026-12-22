import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import QRCode from "qrcode";
import { ArrowDownToLine, CheckCircle2, Copy, Download, ExternalLink, KeyRound, Power, ShieldAlert, Trash2, UserPlus } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { tr } from "../lib/i18n";
import { ago } from "../lib/format";
import { copyText } from "../lib/clipboard";
import { simpleMode, useUILevel } from "../lib/uilevel";
import type { Me } from "../lib/types";
import { AppLink } from "../components/AppLink";
import { AppUninstallModal } from "../components/Uninstall";
import { Badge, Button, Card, Empty, ErrorBox, Field, Input, Notice, PageHeader, Select, Spinner, Switch, useUI } from "../components/ui";
import { useApplyUpdate } from "./docker/updates";

/** Account state in the vault (api/h_pass.go). */
type PassState = "none" | "invited" | "active" | "disabled" | "unknown";

export interface PassMember {
  username: string;
  fullName?: string;
  email?: string;
  state: PassState;
  id?: string;
}

export interface PassStatus {
  installed: boolean;
  managed: boolean;
  running: boolean;
  url?: string;
  trusted: boolean;
  version?: string;
  me: { email?: string; state: PassState };
  admin?: {
    members: PassMember[];
    others: { id: string; email: string; state: PassState }[];
    error?: string;
    dataDir?: string;
    defaultDataDir: string;
    backups: { id: string; name: string; covers: boolean; addable: boolean }[];
    lastCopy?: string;
    published?: string;
    address: string;
    stale: boolean;
    image?: string;
    updateReady: boolean;
    httpsPort: number;
    dockerReady: boolean;
    dockerDormant: boolean;
    dockerProblems?: string;
  };
}

const STORES = [
  { label: "Android", href: "https://play.google.com/store/apps/details?id=com.x8bit.bitwarden" },
  { label: "iPhone / iPad", href: "https://apps.apple.com/app/bitwarden-password-manager/id1137397744" },
  { label: tr("Browser and computer"), href: "https://bitwarden.com/download/" },
];

function StateBadge({ state }: { state: PassState }) {
  switch (state) {
    case "active": return <Badge tone="ok" dot>{tr("Account created")}</Badge>;
    case "invited": return <Badge tone="accent" dot>{tr("Invited")}</Badge>;
    case "disabled": return <Badge tone="danger" dot>{tr("Disabled")}</Badge>;
    case "unknown": return <Badge>{tr("Unknown")}</Badge>;
    default: return <Badge>{tr("Not invited")}</Badge>;
  }
}

function CopyField({ value }: { value: string }) {
  const { toast } = useUI();
  return (
    <div className="flex items-center gap-2">
      <code className="mono min-w-0 flex-1 truncate rounded-lg bg-panel-2 px-3 py-2 text-[13px]" data-testid="pass-url">{value}</code>
      <Button size="sm" icon={<Copy size={14} />} onClick={async () => toast((await copyText(value)) ? tr("Copied") : tr("Copy failed"), "info")}>{tr("Copy")}</Button>
    </div>
  );
}

/** How a family member connects the Bitwarden apps to the NAS. */
function Guide({ st }: { st: PassStatus }) {
  const [qr, setQr] = useState("");
  useEffect(() => {
    if (st.url) QRCode.toDataURL(st.url, { margin: 1, width: 200 }).then(setQr).catch(() => setQr(""));
  }, [st.url]);
  const me = st.me;
  return (
    <Card title={tr("Install Bitwarden on your phone or browser")}>
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-2 text-[13px]">
          <span className="text-muted">{tr("Your vault:")}</span>
          <StateBadge state={me.email ? me.state : "none"} />
          {!me.email && <span className="text-muted">{tr("Your NAS account has no e-mail address: ask an administrator to invite you.")}</span>}
          {me.email && me.state === "none" && <span className="text-muted">{tr("An administrator has not invited you yet.")}</span>}
          {me.state === "invited" && <span>{tr("You are invited: create your account with {0}.", me.email ?? "")}</span>}
        </div>
        <ol className="space-y-4">
          <li>
            <div className="font-medium">1. {tr("Get the free Bitwarden app")}</div>
            <div className="mt-1.5 flex flex-wrap gap-2">
              {STORES.map((s) => (
                <a key={s.href} href={s.href} target="_blank" rel="noreferrer noopener"><Button size="sm" icon={<ExternalLink size={13} />}>{s.label}</Button></a>
              ))}
            </div>
          </li>
          <li>
            <div className="font-medium">2. {tr("On its sign-in screen, choose \"Self-hosted\" and enter this server address")}</div>
            <div className="mt-1.5 flex flex-col gap-3 sm:flex-row sm:items-start">
              <div className="min-w-0 flex-1 space-y-2">
                <CopyField value={st.url ?? ""} />
                <p className="text-[12.5px] text-muted">{tr("On a phone, you can scan the code with the camera instead of typing the address.")}</p>
                {st.url && <a className="inline-flex items-center gap-1 text-[12.5px] text-accent" href={st.url} target="_blank" rel="noreferrer noopener"><ExternalLink size={13} /> {tr("Open the vault in this browser")}</a>}
              </div>
              {qr && <img src={qr} alt={tr("QR code of the server address")} className="h-[150px] w-[150px] self-center rounded-lg bg-white p-1 sm:self-start" />}
            </div>
          </li>
          <li>
            <div className="font-medium">3. {tr("Create your account with your e-mail address and choose a master password")}</div>
            <p className="mt-1 text-[12.5px] text-muted">{tr("The master password unlocks your vault on every device. It is never sent to the NAS.")}</p>
          </li>
        </ol>
        <div className="flex gap-2 rounded-xl border border-danger/40 bg-danger/10 p-3 text-[13px]" role="note">
          <ShieldAlert size={18} className="mt-0.5 shrink-0 text-danger" />
          <div>
            <div className="font-medium">{tr("Nobody can recover a forgotten master password")}</div>
            <div className="text-muted">{tr("Not the NAS, not an administrator: your passwords are encrypted with it. Write it down on paper and keep it somewhere safe at home.")}</div>
          </div>
        </div>
        {!st.trusted && (
          <Notice tone="warn">
            <div className="space-y-1.5">
              <div>{tr("This address uses the NAS's own certificate, which phones and browsers do not trust yet: install it once on each device, or ask an administrator to give the vault a domain name.")}</div>
              <a className="inline-flex items-center gap-1 text-accent" href="/api/pass/certificate" download><Download size={13} /> {tr("Download the NAS certificate")}</a>
            </div>
          </Notice>
        )}
      </div>
    </Card>
  );
}

function InviteRow({ m }: { m: PassMember }) {
  const [email, setEmail] = useState("");
  const invite = useAction(() => api.post("/api/pass/invite", { username: m.username, email: m.email ? undefined : email }), { success: tr("Invitation ready: {0} can create an account", m.fullName || m.username) });
  const cancel = useAction(() => api.post("/api/pass/cancel", { id: m.id }), { success: tr("Invitation cancelled") });
  return (
    <tr className="border-t border-line" data-testid={`pass-member-${m.username}`}>
      <td className="py-2 pr-3"><div className="font-medium">{m.fullName || m.username}</div>{m.fullName && <div className="text-[12px] text-muted">{m.username}</div>}</td>
      <td className="py-2 pr-3">
        {m.email ? <span className="text-[13px]">{m.email}</span>
          : m.state === "none" ? <Input aria-label={tr("E-mail address")} type="email" placeholder={tr("E-mail address")} value={email} onChange={(e) => setEmail(e.target.value)} />
          : null}
      </td>
      <td className="py-2 pr-3"><StateBadge state={m.state} /></td>
      <td className="py-2 text-right">
        {m.state === "none" && <Button size="sm" variant="primary" icon={<UserPlus size={13} />} loading={invite.isPending} disabled={!m.email && !email.includes("@")} onClick={() => invite.mutate()}>{tr("Invite")}</Button>}
        {m.state === "invited" && m.id && <Button size="sm" variant="ghost" loading={cancel.isPending} onClick={() => cancel.mutate()}>{tr("Cancel the invitation")}</Button>}
      </td>
    </tr>
  );
}

function Members({ st }: { st: PassStatus }) {
  const ad = st.admin!;
  return (
    <Card title={tr("Family members")}>
      <p className="mb-3 text-[13px] text-muted">{tr("Invite the people of the NAS who should have a vault. Nobody else can create an account. Each person then follows the steps above on their own device.")}</p>
      {ad.error && <Notice tone="warn">{tr("The vault does not answer right now: the list of accounts is unavailable.")}</Notice>}
      <div className="overflow-x-auto">
        <table className="w-full text-left text-[13px]">
          <tbody>{ad.members.map((m) => <InviteRow key={m.username} m={m} />)}</tbody>
        </table>
      </div>
      {ad.others.length > 0 && (
        <div className="mt-3 text-[12.5px] text-muted">
          {tr("Other vault accounts:")}{" "}{ad.others.map((o) => o.email).join(", ")}
        </div>
      )}
    </Card>
  );
}

function Backups({ st }: { st: PassStatus }) {
  const ad = st.admin!;
  const covered = ad.backups.filter((b) => b.covers);
  const addable = ad.backups.filter((b) => !b.covers && b.addable);
  const [task, setTask] = useState("");
  const add = useAction((id: string) => api.post("/api/pass/backup", { task: id }), { success: tr("The vault is now in this backup") });
  const copy = useAction(() => api.post("/api/pass/copy"), { success: tr("Copy of the vault made") });
  return (
    <Card title={tr("Backup of the vault")}>
      <div className="space-y-3 text-[13px]">
        <p className="text-muted">{tr("Every night the NAS makes a copy of the vault in its folder; a backup of that folder keeps the copies safe elsewhere. They stay encrypted with each person's master password.")}</p>
        <div className="flex flex-wrap items-center gap-2">
          <span>{ad.lastCopy ? tr("Last copy: {0}", ago(ad.lastCopy)) : tr("No copy yet")}</span>
          <Button size="sm" loading={copy.isPending} disabled={!st.running} onClick={() => copy.mutate()}>{tr("Make a copy now")}</Button>
        </div>
        {covered.length > 0 ? (
          <div className="flex items-center gap-2 text-ok"><CheckCircle2 size={16} /> {tr("In the backup: {0}", covered.map((b) => b.name).join(", "))}</div>
        ) : (
          <Notice tone="warn">
            <div className="space-y-2">
              <div>{tr("The vault is not in any backup yet. If the NAS's disks fail, the family's passwords would be lost.")}</div>
              {addable.length > 0 ? (
                <div className="flex flex-wrap items-center gap-2">
                  <Select aria-label={tr("Backup")} value={task || addable[0].id} onChange={(e) => setTask(e.target.value)}>
                    {addable.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}
                  </Select>
                  <Button size="sm" variant="primary" loading={add.isPending} onClick={() => add.mutate(task || addable[0].id)}>{tr("Add the vault to this backup")}</Button>
                </div>
              ) : (
                <AppLink to="/backup" className="text-accent">{tr("Create a backup")}</AppLink>
              )}
            </div>
          </Notice>
        )}
        {ad.dataDir && <div className="text-[12px] text-muted">{tr("Folder of the vault:")}{" "}<span className="mono">{ad.dataDir}</span></div>}
      </div>
    </Card>
  );
}

function AdminToken() {
  const [shown, setShown] = useState<{ token: string; url: string } | null>(null);
  const reveal = useAction(() => api.get<{ token: string; url: string }>("/api/pass/admin-token"), { onDone: (r) => setShown(r) });
  return (
    <Field label={tr("Vaultwarden's own admin page")} hint={tr("For experts: every setting of the server. The NAS already keeps sign-ups closed.")}>
      {shown ? (
        <div className="space-y-2">
          <CopyField value={shown.token} />
          <a className="inline-flex items-center gap-1 text-[12.5px] text-accent" href={shown.url} target="_blank" rel="noreferrer noopener"><ExternalLink size={13} /> {shown.url}</a>
        </div>
      ) : <Button size="sm" icon={<KeyRound size={13} />} loading={reveal.isPending} onClick={() => reveal.mutate()}>{tr("Show the admin token")}</Button>}
    </Field>
  );
}

function Settings({ st, simple }: { st: PassStatus; simple: boolean }) {
  const ad = st.admin!;
  const power = useAction((on: boolean) => api.post("/api/pass/power", { on }));
  const address = useAction(() => api.post("/api/pass/address"));
  const update = useApplyUpdate();
  const [removing, setRemoving] = useState(false);
  return (
    <Card title={tr("Settings")}>
      <div className="space-y-4 text-[13px]">
        <Switch checked={st.running} disabled={power.isPending} onChange={(v) => power.mutate(v)} label={tr("Vault turned on")} hint={tr("Turned off, the apps keep the passwords already on the devices but cannot sync.")} />
        <Field label={tr("Server address")} hint={ad.published ? tr("Published with a domain name: reachable from outside with a trusted certificate.") : tr("Port {0} of the NAS. To use the vault away from home with a trusted certificate, give it a domain name in the App Center (Vaultwarden, Internet access).", String(ad.httpsPort))}>
          <div className="mono">{st.url}</div>
        </Field>
        {ad.stale && (
          <Notice tone="warn">
            <div className="flex flex-wrap items-center gap-2">
              <span>{tr("The vault should now use {0}. Each device then needs the new address.", ad.address)}</span>
              <Button size="sm" loading={address.isPending} onClick={() => address.mutate()}>{tr("Use this address")}</Button>
            </div>
          </Notice>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-muted">{tr("Version")}</span> <span className="mono">{st.version}</span>
          {ad.updateReady && <Button size="sm" variant="primary" icon={<ArrowDownToLine size={13} />} loading={update.isPending} onClick={() => update.mutate({ stack: "vaultwarden" })}>{tr("Update")}</Button>}
        </div>
        {!simple && <AdminToken />}
        <div className="border-t border-line pt-3">
          <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={13} />} onClick={() => setRemoving(true)}>{tr("Uninstall the vault")}</Button>
        </div>
      </div>
      {removing && <AppUninstallModal stack="vaultwarden" name="Vaultwarden" onClose={() => setRemoving(false)} />}
    </Card>
  );
}

function Install({ st }: { st: PassStatus }) {
  const ad = st.admin!;
  const takeOver = st.installed && !st.managed;
  const [dir, setDir] = useState(ad.defaultDataDir);
  const install = useAction(() => api.post("/api/pass/install", { dataDir: takeOver ? undefined : dir }));
  const simple = simpleMode(useUILevel());
  return (
    <Card>
      <div className="space-y-4 text-[13px]">
        <div className="flex items-start gap-3">
          <KeyRound size={28} className="shrink-0 text-accent" />
          <div className="space-y-1.5">
            <div className="text-[15px] font-semibold">{tr("A password vault for the whole family")}</div>
            <p className="text-muted">{tr("Each person keeps their passwords in their own encrypted vault, on the NAS, and uses the free Bitwarden apps on their phone, computer and browser. Passwords can also be shared with the family.")}</p>
            <p className="text-muted">{tr("The NAS sets everything up: HTTPS, closed sign-ups, invitations of the NAS accounts, nightly copies for the backups and updates.")}</p>
          </div>
        </div>
        {takeOver && <Notice>{tr("Vaultwarden is already installed from the App Center. Setting it up here keeps its accounts and passwords, closes sign-ups and serves it over HTTPS.")}</Notice>}
        {!takeOver && !simple && (
          <Field label={tr("Folder of the vault")} hint={tr("A folder under /srv/strata, on a data disk.")}>
            <Input className="mono" value={dir} onChange={(e) => setDir(e.target.value)} />
          </Field>
        )}
        {ad.dockerProblems && <Notice tone="warn">{tr("The app engine is not installed: install it from the App Center first.")}</Notice>}
        <Button variant="primary" icon={<Power size={15} />} loading={install.isPending} disabled={!!ad.dockerProblems} onClick={() => install.mutate()}>{takeOver ? tr("Set up the vault (keeps its data)") : tr("Install the password vault")}</Button>
        <ErrorBox error={install.error} />
      </div>
    </Card>
  );
}

export default function PasswordsPage({ me }: { me?: Me }) {
  const ui = useUILevel(me);
  const { data: st, error, isLoading } = useQuery({ queryKey: ["pass"], queryFn: () => api.get<PassStatus>("/api/pass"), refetchInterval: 15000 });
  const admin = me?.role === "admin";
  return (
    <div className="space-y-4">
      <PageHeader title={tr("Passwords")} subtitle={tr("The family's password vault, with the Bitwarden apps")} icon={<KeyRound size={20} />} />
      {isLoading && <Spinner />}
      <ErrorBox error={error} />
      {st && !st.managed && (admin && st.admin ? <Install st={st} /> : (
        <Empty icon={<KeyRound size={28} />} title={tr("The password vault is not turned on")} text={tr("Ask an administrator of the NAS to install it.")} />
      ))}
      {st?.managed && (
        <>
          {!st.running && <Notice tone="warn">{tr("The vault is turned off: the apps cannot sync until an administrator turns it on.")}</Notice>}
          <Guide st={st} />
          {st.admin && (
            <>
              <Members st={st} />
              <div className="grid gap-4 lg:grid-cols-2">
                <Backups st={st} />
                <Settings st={st} simple={simpleMode(ui)} />
              </div>
            </>
          )}
        </>
      )}
    </div>
  );
}
