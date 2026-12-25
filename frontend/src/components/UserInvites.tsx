// Users and groups › Add › Invite, the Invitations tab (links and the
// accounts waiting for approval) and the Advanced tab (password rules).
import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import QRCode from "qrcode";
import { Ban, Check, Copy, Download, KeyRound, Link2, MailPlus, Share2, UserCheck, UserX } from "lucide-react";
import { api } from "../lib/api";
import { copyText } from "../lib/clipboard";
import { dateTime } from "../lib/format";
import { useAction } from "../lib/hooks";
import { tr, trn } from "../lib/i18n";
import { inviteURL, type Application, type Invite } from "../lib/invites";

import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, Input, Modal, Notice, Select, Spinner, Switch, useUI } from "./ui";
import { AdvancedOptions } from "./AdvancedOptions";
import { ConfirmPassword, useNeedPassword } from "./ConfirmPassword";

export interface InvitesData { invites: Invite[]; applications: Application[] }

export function useInvites() {
  return useQuery({ queryKey: ["invites"], queryFn: () => api.get<InvitesData>("/api/accounts/invites"), refetchInterval: 60_000 });
}

const stateBadge = (v: Invite) =>
  v.state === "active" ? <Badge tone="ok">{tr("Valid")}</Badge>
    : v.state === "used" ? <Badge>{tr("Used up")}</Badge>
    : v.state === "revoked" ? <Badge tone="danger">{tr("Revoked")}</Badge>
    : <Badge>{tr("Expired")}</Badge>;

/** The link, shown once after it is made: QR code, copy, send, save. */
function InviteLink({ token, invite }: { token: string; invite: Invite }) {
  const url = inviteURL(location.origin, token);
  const [qr, setQr] = useState("");
  const [copied, setCopied] = useState(false);
  useEffect(() => { QRCode.toDataURL(url, { margin: 1, width: 320 }).then(setQr).catch(() => setQr("")); }, [url]);
  const share = typeof navigator !== "undefined" && "share" in navigator;
  return (
    <div className="flex flex-col items-center gap-4 text-center" data-invite-link>
      <p className="text-[13.5px]">{tr("Send this link to the person, or let them scan the code with their phone's camera.")}</p>
      {qr ? <img src={qr} alt={tr("QR code")} width={240} height={240} className="rounded-xl bg-white p-2" /> : <Spinner />}
      <code className="max-w-full break-all rounded-lg bg-panel-2 px-2 py-1 text-[12px]">{url}</code>
      <div className="flex flex-wrap justify-center gap-2">
        <Button icon={<Copy size={14} />} onClick={async () => setCopied(await copyText(url))}>{copied ? tr("Copied") : tr("Copy the link")}</Button>
        {share && <Button icon={<Share2 size={14} />} onClick={() => navigator.share({ title: tr("Invitation"), url }).catch(() => {})}>{tr("Send…")}</Button>}
        {qr && <a href={qr} download="invitation.png"><Button icon={<Download size={14} />}>{tr("Save the code")}</Button></a>}
      </div>
      <Notice tone="warn">{tr("This link is shown only now: copy it before closing. It works until {0}, {1}. Revoke it in the Invitations tab if it is lost.", dateTime(invite.expires), trn(invite.maxUses, "for {0} account", "for {0} accounts"))}</Notice>
      <p className="text-muted text-[12px]">{tr("The link opens only on your home network unless remote access is set up (Control Panel › Remote access). Before sending it to someone outside, check that it opens from a phone on mobile data.")}</p>
    </div>
  );
}

/** Users › Add › Invite: how long, how many accounts, their groups and
 *  quota, approval or not; then the link (shown once). */
export function InviteModal({ groups, onClose }: { groups: string[]; onClose: () => void }) {
  const needPassword = useNeedPassword();
  const [days, setDays] = useState(7);
  const [uses, setUses] = useState(1);
  const [chosen, setChosen] = useState<string[]>([]);
  const [quota, setQuota] = useState("");
  const [approval, setApproval] = useState(true);
  const [note, setNote] = useState("");
  const [password, setPassword] = useState("");
  const [made, setMade] = useState<{ token: string; invite: Invite } | null>(null);
  const make = useAction(() => api.post<{ token: string; invite: Invite }>("/api/accounts/invites", {
    days, uses, groups: chosen, quotaGb: quota ? parseFloat(quota.replace(",", ".")) || 0 : 0, approval, note, password,
  }), { onDone: setMade });
  if (made) {
    return (
      <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Link2 size={16} />{tr("Invitation link")}</span>} footer={<Button variant="primary" onClick={onClose}>{tr("Close")}</Button>}>
        <InviteLink token={made.token} invite={made.invite} />
      </Modal>
    );
  }
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><MailPlus size={16} />{tr("Invite someone")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={make.isPending} disabled={needPassword && !password} onClick={() => make.mutate()}>{tr("Make the link")}</Button>
    </>}>
      <div className="space-y-4" data-invite-dialog>
        <p className="text-[13px] text-muted">{tr("The person opens the link, chooses a login name and a password, and gets an account with the groups below. The password rules of the NAS apply.")}</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("Valid for")}>
            <Select value={days} onChange={(e) => setDays(+e.target.value)}>
              {[1, 3, 7, 14, 30].map((d) => <option key={d} value={d}>{trn(d, "{0} day", "{0} days")}</option>)}
            </Select>
          </Field>
          <Field label={tr("Number of accounts")} hint={tr("The link stops working after that many accounts.")}>
            <Select value={uses} onChange={(e) => setUses(+e.target.value)}>
              {[1, 2, 3, 5, 10, 20, 50].map((n) => <option key={n} value={n}>{n}</option>)}
            </Select>
          </Field>
        </div>
        <Switch checked={approval} onChange={setApproval} label={tr("I approve each account myself")} hint={approval ? tr("The request waits in the Invitations tab; you get a notification.") : tr("The account is created at once, without your check.")} />
        {groups.length > 0 && (
          <div>
            <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Groups of the new accounts")}</div>
            <div className="flex flex-wrap gap-3">
              {groups.map((g) => <Checkbox key={g} checked={chosen.includes(g)} onChange={(v) => setChosen(v ? [...chosen, g] : chosen.filter((x) => x !== g))} label={g} />)}
            </div>
          </div>
        )}
        <AdvancedOptions summary={tr("Quota, note")}>
          <Field label={tr("Disk quota of each new account (GB)")} hint={tr("On every volume where quotas are on. Empty: no limit.")}>
            <Input inputMode="decimal" className="!w-32" placeholder={tr("unlimited")} value={quota} onChange={(e) => setQuota(e.target.value)} />
          </Field>
          <Field label={tr("Note (only for you)")}><Input value={note} maxLength={200} placeholder={tr("For example: the cousins")} onChange={(e) => setNote(e.target.value)} /></Field>
        </AdvancedOptions>
        <ConfirmPassword value={password} onChange={setPassword} />
        <ErrorBox error={make.error} />
      </div>
    </Modal>
  );
}

/** The Invitations tab: the accounts waiting for approval, then the links. */
export function InvitationsPanel({ onInvite }: { onInvite: () => void }) {
  const { confirm } = useUI();
  const q = useInvites();
  const approve = useAction((id: string) => api.post(`/api/accounts/applications/${id}/approve`), { success: tr("Account created") });
  const refuse = useAction((id: string) => api.del(`/api/accounts/applications/${id}`), { success: tr("Request refused") });
  const revoke = useAction((id: string) => api.del(`/api/accounts/invites/${id}`), { success: tr("Link revoked") });
  if (q.isLoading) return <Spinner />;
  const apps = q.data?.applications ?? [];
  const links = q.data?.invites ?? [];
  return (
    <div className="space-y-4" data-invitations>
      <ErrorBox error={q.error || approve.error || refuse.error || revoke.error} />
      <Card title={<span className="flex items-center gap-2"><UserCheck size={16} />{tr("Waiting for approval")}{apps.length > 0 && <Badge tone="accent">{apps.length}</Badge>}</span>} pad={false}>
        {apps.length === 0 ? <div className="px-4 py-5 text-muted text-[13px]">{tr("No request is waiting.")}</div> : (
          <ul className="divide-y divide-line">
            {apps.map((a) => (
              <li key={a.id} data-application={a.username} className="flex flex-wrap items-center gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <div className="font-medium">{a.username}{a.fullName && <span className="text-muted font-normal"> · {a.fullName}</span>}</div>
                  <div className="text-muted text-[12px]">{[a.email, dateTime(a.at), a.groups.length ? tr("groups: {0}", a.groups.join(", ")) : "", a.note].filter(Boolean).join(" · ")}</div>
                </div>
                <Button size="sm" variant="primary" icon={<Check size={14} />} loading={approve.isPending && approve.variables === a.id} onClick={() => approve.mutate(a.id)}>{tr("Approve")}</Button>
                <Button size="sm" icon={<UserX size={14} />} onClick={async () => { if (await confirm({ title: tr("Refuse the request of {0}?", a.username), text: tr("No account is created; the password they chose is erased."), danger: true })) refuse.mutate(a.id); }}>{tr("Refuse")}</Button>
              </li>
            ))}
          </ul>
        )}
      </Card>
      <Card title={<span className="flex items-center gap-2"><Link2 size={16} />{tr("Invitation links")}</span>} pad={false}>
        {links.length === 0 ? <Empty icon={<Link2 />} title={tr("No invitation link")} text={tr("A link lets someone make their own account, with the groups you choose.")} action={<Button variant="primary" icon={<MailPlus size={15} />} onClick={onInvite}>{tr("Invite someone")}</Button>} /> : (
          <ul className="divide-y divide-line">
            {links.map((v) => (
              <li key={v.id} data-invite={v.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2 font-medium">{v.note || tr("Invitation of {0}", dateTime(v.created))}{stateBadge(v)}{v.approval && <Badge>{tr("Approval")}</Badge>}</div>
                  <div className="text-muted text-[12px]">{[tr("{0} of {1} used", v.uses, v.maxUses), v.state === "active" ? tr("until {0}", dateTime(v.expires)) : "", v.groups.length ? tr("groups: {0}", v.groups.join(", ")) : "", v.quotaGb ? tr("quota {0} GB", v.quotaGb) : ""].filter(Boolean).join(" · ")}</div>
                </div>
                {v.state === "active" && <Button size="sm" variant="ghost" icon={<Ban size={14} />} onClick={async () => { if (await confirm({ title: tr("Revoke this link?"), text: tr("It stops working at once. Accounts already made stay."), danger: true })) revoke.mutate(v.id); }}>{tr("Revoke")}</Button>}
              </li>
            ))}
          </ul>
        )}
      </Card>
    </div>
  );
}

interface PolicyAdmin { policy: { minLength?: number; mixed?: boolean; noName?: boolean; noCommon?: boolean; expiryDays?: number; warnDays?: number }; warnDays: number; minLength: number }

/** The Advanced tab: the password rules of every account. */
export function PasswordPolicyPanel({ simple }: { simple: boolean }) {
  const q = useQuery({ queryKey: ["password-policy-admin"], queryFn: () => api.get<PolicyAdmin>("/api/accounts/password-policy") });
  const [f, setF] = useState<{ minLength: number; mixed: boolean; noName: boolean; noCommon: boolean; expiry: boolean; expiryDays: number; warnDays: number } | null>(null);
  useEffect(() => {
    if (q.data && !f) {
      const p = q.data.policy;
      setF({ minLength: q.data.minLength, mixed: !!p.mixed, noName: !!p.noName, noCommon: !!p.noCommon, expiry: !!p.expiryDays, expiryDays: p.expiryDays || 180, warnDays: q.data.warnDays });
    }
  }, [q.data, f]);
  const save = useAction(() => api.put("/api/accounts/password-policy", {
    minLength: f!.minLength, mixed: f!.mixed, noName: f!.noName, noCommon: f!.noCommon,
    expiryDays: f!.expiry ? f!.expiryDays : 0, warnDays: f!.expiry ? f!.warnDays : 0,
  }), { success: tr("Password rules saved") });
  if (q.isLoading || !f) return q.error ? <ErrorBox error={q.error} /> : <Spinner />;
  const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF({ ...f, [k]: v });
  return (
    <Card title={<span className="flex items-center gap-2"><KeyRound size={16} />{tr("Password rules")}</span>}>
      <div className="space-y-4" data-password-policy>
        <p className="text-[13px] text-muted">{tr("They apply each time a password is chosen: new accounts, imports, invitations, changes. Passwords already in use keep working.")}</p>
        <Field label={tr("Minimum length")} hint={tr("12 characters or more make a password much harder to guess. Several words in a row are long and easy to remember.")}>
          <Select className="!w-40" value={f.minLength} onChange={(e) => set("minLength", +e.target.value)}>
            {[8, 10, 12, 14, 16, 20].map((n) => <option key={n} value={n}>{trn(n, "{0} character", "{0} characters")}</option>)}
          </Select>
        </Field>
        <Checkbox checked={f.noCommon} onChange={(v) => set("noCommon", v)} label={tr("Refuse common passwords (like password1 or azertyuiop)")} />
        <Checkbox checked={f.noName} onChange={(v) => set("noName", v)} label={tr("Refuse passwords that contain the login name")} />
        <Checkbox checked={f.mixed} onChange={(v) => set("mixed", v)} label={tr("Ask for a mix: at least three kinds among lowercase letters, capital letters, digits, symbols")} />
        <div className="border-t border-line pt-4">
          <Switch checked={f.expiry} onChange={(v) => set("expiry", v)} label={tr("Passwords expire")} hint={tr("After the period, the person must choose a new password when they sign in. Off by default: changing passwords often does not make them safer.")} />
          {f.expiry && (
            <div className="mt-3 grid gap-4 sm:grid-cols-2">
              <Field label={tr("Valid for (days)")}><Input type="number" min={7} max={3650} value={f.expiryDays} onChange={(e) => set("expiryDays", +e.target.value)} /></Field>
              {!simple && <Field label={tr("Warn before (days)")}><Input type="number" min={0} max={60} value={f.warnDays} onChange={(e) => set("warnDays", +e.target.value)} /></Field>}
            </div>
          )}
          {f.expiry && <p className="mt-2 text-muted text-[12px]">{tr("Everyone gets a full period from the day this is turned on. Shared folders keep the old password until it is changed.")}</p>}
        </div>
        <ErrorBox error={save.error} />
        <div className="flex justify-end"><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button></div>
      </div>
    </Card>
  );
}

