import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, Archive, AtSign, BrickWall, CheckCircle2, Copy, ExternalLink, FolderInput, Globe, Inbox, KeyRound, Lock, Mail as MailIcon, Plus, Send, Settings2, ShieldCheck, Trash2, Users } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import { copyText } from "../../lib/clipboard";
import { bytes } from "../../lib/format";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { Badge, Button, Card, Checkbox, ErrorBox, Field, Input, Modal, Notice, PageHeader, Progress, Select, Spinner, Switch, useUI } from "../../components/ui";
import { ComponentUninstallModal } from "../../components/Uninstall";
import { AppLink } from "../../components/AppLink";
import type { AppStoreData } from "../../lib/types";
import { RELAY_PRESETS, cleanDomain, dnsReady, firewallState, moveTargets, quotaLabel, recordPurpose, shownRecords, usedPct, validDomain, wizardConfig, type MailConfig, type MailRecord, type MailRelay, type MailState } from "./mail";

// The built-in mail server: Postfix, Dovecot and rspamd from Debian, the
// NAS accounts as mailboxes. A beginner goes through the assistant (domain,
// who gets an address, how mail goes out), then copies the DNS records;
// the expert settings (server name, volume, quotas, spam filter levels,
// POP3, catch-all, DKIM) show in advanced mode only.

function useSave() {
  return useAction((c: MailConfig) => api.put("/api/mail", c), { success: tr("Saved") });
}

function CopyValue({ value }: { value: string }) {
  const { toast } = useUI();
  return (
    <Button size="sm" variant="ghost" icon={<Copy size={13} />} aria-label={tr("Copy")} title={tr("Copy")}
      onClick={async () => { if (await copyText(value)) toast(tr("Copied")); }} />
  );
}

function Port25Test() {
  const [res, setRes] = useState<{ open: boolean; detail: string } | null>(null);
  const test = useAction(() => api.post<{ open: boolean; detail: string }>("/api/mail/port25"), { onDone: setRes });
  return (
    <div className="space-y-2" data-mail-port25>
      <Button size="sm" loading={test.isPending} onClick={() => test.mutate()}>{tr("Test my Internet connection")}</Button>
      {res && (res.open
        ? <p className="text-ok text-[12.5px]">{tr("Port 25 is open: this connection can send mail directly. A relay still helps your mail look trustworthy.")}</p>
        : <p className="text-warn text-[12.5px]">{tr("Port 25 is blocked by your Internet provider: choose \"Through my provider's server\" below.")}</p>)}
    </div>
  );
}

function Port25Warning() {
  return (
    <Notice tone="warn">
      <div className="space-y-1">
        <div className="font-medium">{tr("Home Internet connections often block mail")}</div>
        <div className="text-[12.5px]">{tr("Most Internet providers block port 25, the port mail servers use to talk to each other, and big mail services distrust mail sent from home addresses. The usual way around it: send through your provider's mail server (a \"relay\" or \"smarthost\"), with the account they give you. Receiving mail also needs port 25 open towards the NAS on your router.")}</div>
      </div>
    </Notice>
  );
}

function RelayFields({ relay, onChange }: { relay: MailRelay; onChange: (r: MailRelay) => void }) {
  const preset = RELAY_PRESETS.find((p) => p.host === relay.host)?.id ?? "";
  return (
    <div className="grid gap-3 md:grid-cols-2" data-mail-relay>
      <Field label={tr("Provider")}>
        <Select value={preset} onChange={(e) => { const p = RELAY_PRESETS.find((x) => x.id === e.target.value); onChange(p ? { ...relay, host: p.host, port: p.port } : { ...relay }); }}>
          <option value="">{tr("Other (type its server)")}</option>
          {RELAY_PRESETS.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
        </Select>
      </Field>
      <Field label={tr("Outgoing server (SMTP)")}>
        <div className="flex gap-2">
          <Input className="mono" placeholder="smtp.example.net" value={relay.host ?? ""} onChange={(e) => onChange({ ...relay, host: e.target.value })} />
          <Select className="w-28" value={String(relay.port || 587)} onChange={(e) => onChange({ ...relay, port: Number(e.target.value) })}>
            <option value="587">587</option>
            <option value="465">465</option>
            <option value="25">25</option>
            <option value="2525">2525</option>
          </Select>
        </div>
      </Field>
      <Field label={tr("Account at the provider")}><Input value={relay.user ?? ""} autoComplete="off" onChange={(e) => onChange({ ...relay, user: e.target.value })} /></Field>
      <Field label={tr("Its password")} hint={tr("Often an \"app password\" made in the provider's security settings.")}>
        <Input type="password" autoComplete="new-password" value={relay.password ?? ""} onChange={(e) => onChange({ ...relay, password: e.target.value })} />
      </Field>
    </div>
  );
}

function NotInstalled() {
  const install = useAction(() => api.post("/api/system/components/mail/install"));
  return (
    <Card>
      <div className="space-y-3">
        <p className="text-[13px]">{tr("Your own e-mail addresses (you@your-family.com) with the mail kept on the NAS: one mailbox per NAS account, the spam filter, signatures that prove your mail is yours, and the settings to copy into your phone's mail app.")}</p>
        <p className="text-muted text-[12.5px]">{tr("You need your own domain name (bought from a registrar such as OVHcloud, Gandi, Cloudflare or IONOS) and access to its DNS settings.")}</p>
        <Port25Warning />
        <Button variant="primary" icon={<MailIcon size={14} />} loading={install.isPending} onClick={() => install.mutate()}>{tr("Install the mail server")}</Button>
      </div>
    </Card>
  );
}

function Wizard({ s }: { s: MailState }) {
  const [step, setStep] = useState(0);
  const [domain, setDomain] = useState("");
  const [users, setUsers] = useState<string[]>(() => s.accounts.map((a) => a.user));
  const [viaRelay, setViaRelay] = useState(true);
  const [relay, setRelay] = useState<MailRelay>({ port: 587 });
  const save = useSave();
  const d = cleanDomain(domain);
  const steps = [tr("Your domain"), tr("Mailboxes"), tr("Sending mail")];
  const finish = () => save.mutate(wizardConfig(s.config, d, users, viaRelay ? relay : null));
  return (
    <Card title={<span className="flex items-center gap-2"><MailIcon size={16} className="text-accent" />{tr("Set up your mail")}</span>}>
      <ol className="mb-4 flex flex-wrap gap-2 text-[12.5px]">
        {steps.map((x, i) => <li key={x}><Badge tone={i === step ? "accent" : i < step ? "ok" : "neutral"}>{i + 1}. {x}</Badge></li>)}
      </ol>
      {step === 0 && (
        <div className="space-y-3" data-mail-step="domain">
          <Field label={tr("Your domain name")} hint={tr("The part after the @ of your addresses, e.g. dupont-family.com.")}>
            <Input className="mono" placeholder="dupont-family.com" value={domain} onChange={(e) => setDomain(e.target.value)} />
          </Field>
          {domain && !validDomain(d) && <p className="text-danger text-[12.5px]">{tr("This is not a domain name (it looks like name.com).")}</p>}
          <p className="text-muted text-[12.5px]">{tr("No domain yet? Buy one from a registrar (a few euros a year), then come back.")}</p>
          <Button variant="primary" disabled={!validDomain(d)} onClick={() => setStep(1)}>{tr("Next")}</Button>
        </div>
      )}
      {step === 1 && (
        <div className="space-y-3" data-mail-step="accounts">
          <p className="text-[13px]">{tr("Each person chosen gets an address with their NAS account name, and signs in with their NAS password.")}</p>
          <div className="space-y-1.5">
            {s.accounts.map((a) => (
              <Checkbox key={a.user} checked={users.includes(a.user)} onChange={(v) => setUsers(v ? [...users, a.user] : users.filter((x) => x !== a.user))}
                label={<span className="text-[13px]">{a.fullName || a.user} <span className="mono text-muted">{a.user}@{d}</span></span>} />
            ))}
          </div>
          <div className="flex gap-2"><Button onClick={() => setStep(0)}>{tr("Back")}</Button><Button variant="primary" disabled={users.length === 0} onClick={() => setStep(2)}>{tr("Next")}</Button></div>
        </div>
      )}
      {step === 2 && (
        <div className="space-y-3" data-mail-step="sending">
          <Port25Warning />
          <Port25Test />
          <div className="space-y-2">
            <label className="flex items-center gap-2 text-[13px]"><input type="radio" checked={viaRelay} onChange={() => setViaRelay(true)} />{tr("Through my provider's server (recommended at home)")}</label>
            <label className="flex items-center gap-2 text-[13px]"><input type="radio" checked={!viaRelay} onChange={() => setViaRelay(false)} />{tr("Directly (port 25 open, fixed address with a reverse DNS name)")}</label>
          </div>
          {viaRelay && <RelayFields relay={relay} onChange={setRelay} />}
          <ErrorBox error={save.error} />
          <div className="flex gap-2">
            <Button onClick={() => setStep(1)}>{tr("Back")}</Button>
            <Button variant="primary" loading={save.isPending} disabled={viaRelay && !relay.host} onClick={finish}>{tr("Turn the mail server on")}</Button>
          </div>
        </div>
      )}
    </Card>
  );
}

function statusTone(st?: MailRecord["status"]) {
  return st === "ok" ? "ok" : st === "different" || st === "error" ? "danger" : "warn";
}

function statusLabel(st?: MailRecord["status"]) {
  switch (st) {
    case "ok": return tr("Published");
    case "different": return tr("Different value");
    case "error": return tr("Could not check");
    default: return tr("Not published yet");
  }
}

function DnsCard({ s }: { s: MailState }) {
  const simple = simpleMode(useUILevel());
  const [checked, setChecked] = useState<{ records: MailRecord[]; publicIP: string } | null>(null);
  const check = useAction(() => api.get<{ records: MailRecord[]; publicIP: string }>("/api/mail/dns?check=1"), { onDone: setChecked });
  const recs = shownRecords(checked?.records ?? s.records, simple);
  const domains = [...new Set(recs.map((r) => r.domain))];
  return (
    <Card id="mail-dns" title={<span className="flex items-center gap-2"><Globe size={16} className="text-accent" />{tr("DNS records to create")}</span>}
      actions={<Button size="sm" loading={check.isPending} onClick={() => check.mutate()}>{tr("Check them")}</Button>}>
      <p className="text-muted mb-3 text-[12.5px]">{tr("Create these records in the DNS settings of your domain (at the company you bought it from). Copy each value exactly. Changes can take an hour to be seen everywhere.")}</p>
      {checked && dnsReady(recs) && <Notice><span className="text-ok flex items-center gap-1.5"><CheckCircle2 size={14} />{tr("All the records are published.")}</span></Notice>}
      {!checked && <p className="text-muted mb-2 text-[12.5px]">{tr("The address record of the server appears once checked (it needs your public address).")}</p>}
      {domains.map((dom) => (
        <div key={dom} className="mb-4">
          <h3 className="mb-1 text-[13px] font-semibold">{dom}</h3>
          <div className="overflow-x-auto">
            <table className="w-full text-[12.5px]" data-mail-records={dom}>
              <thead><tr className="text-muted text-left"><th className="pr-3">{tr("Type")}</th><th className="pr-3">{tr("Name")}</th><th className="pr-3">{tr("Value")}</th>{checked && <th>{tr("State")}</th>}</tr></thead>
              <tbody>
                {recs.filter((r) => r.domain === dom).map((r) => (
                  <tr key={r.kind + r.name} className="border-t border-line align-top" data-mail-record={r.kind}>
                    <td className="py-1.5 pr-3 font-medium">{r.type}</td>
                    <td className="mono py-1.5 pr-3">{r.host}<CopyValue value={r.host} /></td>
                    <td className="py-1.5 pr-3">
                      <div className="mono break-all">{r.priority ? `${r.priority} ` : ""}{r.value}<CopyValue value={r.value} /></div>
                      <div className="text-muted text-[11.5px]">{recordPurpose(r.kind)}</div>
                      {r.found && <div className="text-danger text-[11.5px]">{tr("Found: {0}", r.found)}</div>}
                    </td>
                    {checked && <td className="py-1.5"><Badge tone={statusTone(r.status)}>{statusLabel(r.status)}</Badge></td>}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ))}
      <p className="text-muted text-[12px]">{tr("Also ask your Internet provider to set the reverse DNS name of your address to {0}, if it lets you.", s.config.hostname)}</p>
      {!simple && (
        <details className="mt-2"><summary className="cursor-pointer text-[12.5px]">{tr("Zone file lines")}</summary>
          <pre className="mono mt-2 overflow-x-auto rounded bg-panel-2 p-2 text-[11.5px]">{recs.map((r) => r.zone).join("\n")}</pre>
        </details>
      )}
    </Card>
  );
}

function ConnectCard({ s }: { s: MailState }) {
  const host = s.config.hostname;
  const rows: [string, string][] = [
    [tr("Incoming mail (IMAP)"), `${host} · ${tr("port {0}, SSL/TLS", "993")}`],
    [tr("Outgoing mail (SMTP)"), `${host} · ${tr("port {0}, SSL/TLS", "465")}${tr(" or ")}${tr("port {0}, STARTTLS", "587")}`],
    [tr("User name"), tr("the NAS account name (or the full address)")],
    [tr("Password"), tr("the NAS password")],
  ];
  if (s.config.pop3) rows.splice(1, 0, [tr("Incoming mail (POP3)"), `${host} · ${tr("port {0}, SSL/TLS", "995")}`]);
  return (
    <Card title={<span className="flex items-center gap-2"><Inbox size={16} className="text-accent" />{tr("Settings for mail apps")}</span>}>
      <table className="text-[13px]"><tbody>
        {rows.map(([k, v]) => <tr key={k}><td className="text-muted py-0.5 pr-4">{k}</td><td>{v}</td></tr>)}
      </tbody></table>
      {s.cert.covers && s.cert.letsEncrypt && (
        <p className="text-ok mt-2 flex items-center gap-1.5 text-[12.5px]" data-mail-cert="letsencrypt"><Lock size={13} />{tr("Let's Encrypt certificate for {0}: mail apps trust it, and it is renewed by itself.", host)}</p>
      )}
      {!s.cert.covers && (
        <Notice tone="warn">{s.cert.selfSigned
          ? tr("The NAS uses its own certificate: mail apps will warn about it. Get a certificate for {0} in Control Panel → Certificates.", host)
          : tr("The NAS certificate is not for {0}: mail apps will warn about it. Get one for this name in Control Panel → Certificates.", host)}</Notice>
      )}
    </Card>
  );
}

function MailboxesCard({ s }: { s: MailState }) {
  const simple = simpleMode(useUILevel());
  const save = useSave();
  const has = (u: string) => s.config.accounts.some((a) => a.user === u);
  const toggle = (u: string, on: boolean) => save.mutate({ ...s.config, accounts: on ? [...s.config.accounts, { user: u }] : s.config.accounts.filter((a) => a.user !== u) });
  const setQuota = (u: string, q: number) => save.mutate({ ...s.config, accounts: s.config.accounts.map((a) => (a.user === u ? { ...a, quotaMB: q } : a)) });
  return (
    <Card title={<span className="flex items-center gap-2"><Users size={16} className="text-accent" />{tr("Mailboxes")}</span>}>
      <div className="space-y-2">
        {s.accounts.map((a) => {
          const box = s.mailboxes.find((m) => m.user === a.user);
          const acc = s.config.accounts.find((x) => x.user === a.user);
          return (
            <div key={a.user} className="flex flex-wrap items-center gap-x-4 gap-y-1" data-mail-box={a.user}>
              <Switch checked={has(a.user)} onChange={(v) => toggle(a.user, v)} label={<span className="text-[13px]">{a.fullName || a.user}</span>} />
              {box && <span className="mono text-muted text-[12px]">{box.addresses.join(", ")}</span>}
              {box && (
                <span className="flex min-w-[160px] items-center gap-2 text-[12px]">
                  {box.quotaMB > 0 && <Progress className="w-24" value={usedPct(box.used, box.quotaMB)} tone={usedPct(box.used, box.quotaMB) > 90 ? "danger" : "accent"} />}
                  <span className="text-muted">{bytes(box.used)} / {quotaLabel(box.quotaMB)}</span>
                </span>
              )}
              {box && !simple && (
                <Select className="w-32" value={String(acc?.quotaMB ?? 0)} onChange={(e) => setQuota(a.user, Number(e.target.value))} aria-label={tr("Mailbox size")}>
                  <option value="0">{tr("Default size")}</option>
                  {[1024, 5120, 10240, 51200].map((q) => <option key={q} value={q}>{quotaLabel(q)}</option>)}
                  <option value="-1">{tr("no limit")}</option>
                </Select>
              )}
            </div>
          );
        })}
      </div>
    </Card>
  );
}

function AliasesCard({ s }: { s: MailState }) {
  const save = useSave();
  const [local, setLocal] = useState("");
  const [dom, setDom] = useState(s.config.domains[0]?.name ?? "");
  const [to, setTo] = useState<string[]>([]);
  const [outside, setOutside] = useState("");
  const boxes = s.mailboxes.map((m) => m.user);
  const add = () => {
    const targets = [...to, ...outside.split(/[\s,;]+/).filter(Boolean)];
    save.mutate({ ...s.config, aliases: [...s.config.aliases, { address: `${local.trim().toLowerCase()}@${dom}`, to: targets }] }, { onSuccess: () => { setLocal(""); setTo([]); setOutside(""); } });
  };
  return (
    <Card title={<span className="flex items-center gap-2"><AtSign size={16} className="text-accent" />{tr("Shared addresses (aliases)")}</span>}>
      <p className="text-muted mb-2 text-[12.5px]">{tr("An address that delivers to one or more mailboxes, like family@ or contact@. The people it delivers to can also send from it.")}</p>
      <ul className="mb-3 space-y-1 text-[13px]">
        {s.config.aliases.map((a) => (
          <li key={a.address} className="flex items-center gap-2" data-mail-alias={a.address}>
            <span className="mono">{a.address}</span><span className="text-muted">→ {a.to.join(", ")}</span>
            <Button size="sm" variant="ghost" icon={<Trash2 size={13} />} aria-label={tr("Delete")} onClick={() => save.mutate({ ...s.config, aliases: s.config.aliases.filter((x) => x.address !== a.address) })} />
          </li>
        ))}
        {s.config.aliases.length === 0 && <li className="text-muted">{tr("No shared address yet.")}</li>}
      </ul>
      <div className="space-y-2 rounded-lg border border-line p-3">
        <div className="flex flex-wrap items-center gap-1">
          <Input className="mono w-40" placeholder="family" value={local} onChange={(e) => setLocal(e.target.value)} aria-label={tr("Address")} />
          <span>@</span>
          <Select className="w-auto" value={dom} onChange={(e) => setDom(e.target.value)}>{s.config.domains.map((d) => <option key={d.name}>{d.name}</option>)}</Select>
        </div>
        <div className="flex flex-wrap gap-3">
          {boxes.map((u) => <Checkbox key={u} checked={to.includes(u)} onChange={(v) => setTo(v ? [...to, u] : to.filter((x) => x !== u))} label={<span className="text-[13px]">{u}</span>} />)}
        </div>
        <Input placeholder={tr("Outside addresses too (optional)")} value={outside} onChange={(e) => setOutside(e.target.value)} />
        <ErrorBox error={save.error} />
        <Button size="sm" icon={<Plus size={13} />} disabled={!local.trim() || (to.length === 0 && !outside.trim())} loading={save.isPending} onClick={add}>{tr("Add")}</Button>
      </div>
    </Card>
  );
}

function SendingCard({ s }: { s: MailState }) {
  const save = useSave();
  const [relay, setRelay] = useState<MailRelay>(s.config.relay);
  const [via, setVia] = useState(!!s.config.relay.host);
  return (
    <Card title={<span className="flex items-center gap-2"><Send size={16} className="text-accent" />{tr("Sending mail")}</span>}>
      <div className="space-y-3">
        <Port25Warning />
        <Port25Test />
        <Switch checked={via} onChange={setVia} label={tr("Send through my provider's server (relay)")} />
        {via && <RelayFields relay={relay} onChange={setRelay} />}
        {via && relay.host && !s.relaySPF && s.config.relay.host === relay.host && <p className="text-muted text-[12px]">{tr("Check your provider's help for the SPF record to use: the one shown allows its server by name.")}</p>}
        <ErrorBox error={save.error} />
        <Button size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate({ ...s.config, relay: via ? relay : {} })}>{tr("Save")}</Button>
      </div>
    </Card>
  );
}

function WebmailCard({ s }: { s: MailState }) {
  const apps = useQuery({ queryKey: ["apps"], queryFn: () => api.get<AppStoreData>("/api/apps"), enabled: s.docker && !s.webmail.installed });
  const install = useAction(() => {
    const app = apps.data?.apps.find((a) => a.id === "roundcube");
    if (!app) throw new Error(tr("The app list is not loaded yet"));
    return api.post("/api/apps/roundcube/install", { name: "roundcube", values: Object.fromEntries(app.vars.map((v) => [v.key, v.default ?? ""])) });
  });
  return (
    <Card title={<span className="flex items-center gap-2"><ExternalLink size={16} className="text-accent" />{tr("Webmail")}</span>}>
      {s.webmail.installed ? (
        <div className="space-y-2">
          <p className="text-[13px]">{tr("Roundcube reads and sends the mail in a browser, with the NAS accounts.")}</p>
          <a href={`http://${location.hostname}:${s.webmail.port}/`} target="_blank" rel="noreferrer"><Button variant="primary" icon={<ExternalLink size={14} />}>{tr("Open the webmail")}</Button></a>
        </div>
      ) : !s.docker ? (
        <p className="text-[13px]">{tr("The webmail (Roundcube) is an app of the App Center: install the App Center first.")} <AppLink to="/apps" className="text-accent underline">{tr("App Center")}</AppLink></p>
      ) : (
        <div className="space-y-2">
          <p className="text-[13px]">{tr("Read and send mail in a browser: Roundcube from the App Center, set up for this mail server.")}</p>
          <Button icon={<Plus size={14} />} loading={install.isPending} onClick={() => install.mutate()}>{tr("Install the webmail")}</Button>
        </div>
      )}
    </Card>
  );
}

function BackupCard({ s }: { s: MailState }) {
  return (
    <Card title={<span className="flex items-center gap-2"><Archive size={16} className="text-accent" />{tr("Backing up the mail")}</span>}>
      <p className="text-[13px]">{tr("The mail is kept on the NAS, in this folder: add it to a backup task (Backups → New task → the folder) to keep a copy elsewhere. The settings, domains and signature keys are in the encrypted part of the configuration backup.")}</p>
      <div className="mono mt-2 flex items-center gap-1 text-[12.5px]" data-mail-root>{s.root || tr("no volume yet")}{s.root && <CopyValue value={s.root} />}</div>
      <AppLink to="/system/backups" className="mt-2 inline-block"><Button size="sm">{tr("Backups")}</Button></AppLink>
      <MoveMail s={s} />
    </Card>
  );
}

/** Moving the mail to another volume: copied, checked, then used; the old copy stays until deleted. */
function MoveMail({ s }: { s: MailState }) {
  const { confirm } = useUI();
  const [open, setOpen] = useState(false);
  const targets = moveTargets(s);
  const [to, setTo] = useState("");
  const move = useAction((v: string) => api.post("/api/mail/move", { volume: v }), { onDone: () => setOpen(false) });
  const drop = useAction(() => api.del("/api/mail/old-copy"), { success: tr("Old copy deleted") });
  const remove = async () => {
    if (await confirm({ title: tr("Delete the old copy of the mail?"), text: tr("{0} ({1}) is deleted for good. The mail in use is not touched.", s.oldCopy ?? "", bytes(s.oldCopySize ?? 0)), danger: true, confirm: tr("Delete") })) drop.mutate();
  };
  return (
    <div className="mt-3 space-y-2 border-t border-line pt-3" data-mail-move>
      {s.oldCopy && (
        <Notice>
          <div className="space-y-1.5" data-mail-oldcopy>
            <div>{tr("The previous copy of the mail is still in {0} ({1}). Delete it once you have checked your mail in its new place.", s.oldCopy, bytes(s.oldCopySize ?? 0))}</div>
            <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={13} />} loading={drop.isPending} onClick={remove}>{tr("Delete the old copy")}</Button>
          </div>
        </Notice>
      )}
      {s.hasMail && targets.length > 0 && (
        <Button size="sm" icon={<FolderInput size={14} />} disabled={s.moving} onClick={() => { setTo(targets[0].path); setOpen(true); }}>{tr("Move the mail to another volume")}</Button>
      )}
      <Modal open={open} onClose={() => setOpen(false)} title={tr("Move the mail")} footer={
        <>
          <Button onClick={() => setOpen(false)}>{tr("Cancel")}</Button>
          <Button variant="primary" loading={move.isPending} disabled={!to} onClick={() => move.mutate(to)}>{tr("Move")}</Button>
        </>
      }>
        <div className="space-y-3">
          <p className="text-[13px]">{tr("The mail server stops while the mail is copied (mail sent to you meanwhile waits at the sender's and arrives afterwards). The copy is checked file by file, then the server starts again on the new volume. The old copy stays where it is until you delete it.")}</p>
          <Field label={tr("New volume")}>
            <Select value={to} onChange={(e) => setTo(e.target.value)}>
              {targets.map((v) => <option key={v.path} value={v.path}>{v.name} ({v.path})</option>)}
            </Select>
          </Field>
          <ErrorBox error={move.error} />
        </div>
      </Modal>
    </div>
  );
}

/** The mail ports in the NAS firewall: opened only on a click, closed again when the mail server is turned off. */
function FirewallBox({ s }: { s: MailState }) {
  const simple = simpleMode(useUILevel());
  const st = firewallState(s);
  const ports = (s.firewallPorts ?? [25, 465, 587, 993]).join(", ");
  const set = useAction(async (open: boolean) => { await api.post("/api/mail/firewall", { open }); return open; }, { success: (open) => (open ? tr("Mail ports opened") : tr("Mail ports closed")) });
  if (st === "off") return null;
  if (st === "open") {
    return (
      <div className="mt-3 flex flex-wrap items-center gap-2 text-[12.5px]" data-mail-firewall="open">
        <BrickWall size={14} className="text-ok" /><span>{tr("The mail ports are open in the NAS firewall ({0}).", ports)}</span>
        {!simple && <Button size="sm" variant="ghost" loading={set.isPending} onClick={() => set.mutate(false)}>{tr("Close them")}</Button>}
      </div>
    );
  }
  return (
    <div className="mt-3" data-mail-firewall={st}>
      <Notice tone="warn">
        <div className="space-y-2">
          <div>{st === "outdated"
            ? tr("A port the mail server now uses is not open in the NAS firewall yet ({0}).", ports)
            : tr("The NAS firewall is on: mail cannot come in, and mail apps cannot connect from outside, until the mail ports are open ({0}).", ports)}</div>
          <Button size="sm" variant="primary" loading={set.isPending} onClick={() => set.mutate(true)}>{st === "outdated" ? tr("Update the rule") : tr("Open the mail ports")}</Button>
          <ErrorBox error={set.error} />
        </div>
      </Notice>
    </div>
  );
}

function AdvancedCard({ s }: { s: MailState }) {
  const save = useSave();
  const [c, setC] = useState<MailConfig>(s.config);
  const [newDomain, setNewDomain] = useState("");
  const renew = useAction((d: string) => api.post(`/api/mail/domains/${encodeURIComponent(d)}/dkim`), { success: tr("New key made: publish its DNS record again") });
  const boxes = s.mailboxes.map((m) => m.user);
  return (
    <Card title={<span className="flex items-center gap-2"><Settings2 size={16} className="text-accent" />{tr("Expert settings")}</span>}>
      <div className="grid gap-3 md:grid-cols-2">
        <Field label={tr("Server name")} hint={tr("The name the MX records point to and the certificate is for.")}><Input className="mono" value={c.hostname} onChange={(e) => setC({ ...c, hostname: e.target.value })} /></Field>
        <Field label={tr("Volume holding the mail")}>
          <Select value={c.volume ?? ""} disabled={s.hasMail} title={s.hasMail ? tr("Use \"Move the mail to another volume\" in Backing up the mail") : undefined} onChange={(e) => setC({ ...c, volume: e.target.value })}>
            <option value="">{tr("The first volume")}</option>
            {s.volumes.map((v) => <option key={v.path} value={v.path}>{v.name} ({v.path})</option>)}
          </Select>
        </Field>
        <Field label={tr("Default mailbox size")}>
          <Select value={String(c.quotaMB ?? 0)} onChange={(e) => setC({ ...c, quotaMB: Number(e.target.value) })}>
            {[0, 1024, 2048, 5120, 10240, 51200].map((q) => <option key={q} value={q}>{quotaLabel(q)}</option>)}
          </Select>
        </Field>
        <Field label={tr("Largest message (MB)")}><Input type="number" min={1} max={200} value={c.maxMessageMB || 25} onChange={(e) => setC({ ...c, maxMessageMB: Number(e.target.value) })} /></Field>
        <Field label={tr("Spam filter")}>
          <Select value={c.spam.off ? "off" : c.spam.level || "normal"} onChange={(e) => setC({ ...c, spam: e.target.value === "off" ? { ...c.spam, off: true } : { ...c.spam, off: false, level: e.target.value as MailConfig["spam"]["level"] } })}>
            <option value="relaxed">{tr("Relaxed")}</option>
            <option value="normal">{tr("Normal")}</option>
            <option value="strict">{tr("Strict")}</option>
            <option value="off">{tr("Off")}</option>
          </Select>
        </Field>
        <Field label={tr("Postmaster (receives postmaster@ and abuse@)")}>
          <Select value={c.postmaster ?? ""} onChange={(e) => setC({ ...c, postmaster: e.target.value })}>
            <option value="">{tr("Automatic ({0})", s.postmaster || "—")}</option>
            {boxes.map((u) => <option key={u}>{u}</option>)}
          </Select>
        </Field>
      </div>
      <div className="mt-3 space-y-1.5">
        <Switch checked={!!c.spam.noReject} onChange={(v) => setC({ ...c, spam: { ...c.spam, noReject: v } })} label={tr("Never refuse spam: file it all in Junk")} />
        <Switch checked={!!c.spam.greylist || c.spam.level === "strict"} disabled={c.spam.level === "strict"} onChange={(v) => setC({ ...c, spam: { ...c.spam, greylist: v } })} label={tr("Greylisting (unknown senders wait a few minutes)")} />
        <Switch checked={!!c.pop3} onChange={(v) => setC({ ...c, pop3: v })} label={tr("POP3 (port 995)")} />
        <Switch checked={!!c.imap143} onChange={(v) => setC({ ...c, imap143: v })} label={tr("IMAP with STARTTLS (port 143)")} />
      </div>
      <h3 className="mt-4 mb-1 text-[13px] font-semibold">{tr("Domains")}</h3>
      <div className="space-y-2">
        {c.domains.map((d, i) => (
          <div key={d.name} className="flex flex-wrap items-center gap-2 text-[13px]" data-mail-domain={d.name}>
            <span className="mono min-w-[160px]">{d.name}</span>
            <Select className="w-auto" value={d.catchAll ?? ""} aria-label={tr("Catch-all")} onChange={(e) => setC({ ...c, domains: c.domains.map((x, j) => (j === i ? { ...x, catchAll: e.target.value } : x)) })}>
              <option value="">{tr("Unknown addresses refused")}</option>
              {boxes.map((u) => <option key={u} value={u}>{tr("Unknown addresses to {0}", u)}</option>)}
            </Select>
            <Button size="sm" variant="ghost" icon={<KeyRound size={13} />} loading={renew.isPending} onClick={() => renew.mutate(d.name)}>{tr("New DKIM key")}</Button>
            {c.domains.length > 1 && <Button size="sm" variant="ghost" icon={<Trash2 size={13} />} aria-label={tr("Delete")} onClick={() => setC({ ...c, domains: c.domains.filter((_, j) => j !== i), aliases: c.aliases.filter((a) => !a.address.endsWith("@" + d.name)) })} />}
          </div>
        ))}
        <div className="flex gap-2">
          <Input className="mono w-56" placeholder="other-domain.org" value={newDomain} onChange={(e) => setNewDomain(e.target.value)} />
          <Button size="sm" icon={<Plus size={13} />} disabled={!validDomain(cleanDomain(newDomain))} onClick={() => { setC({ ...c, domains: [...c.domains, { name: cleanDomain(newDomain) }] }); setNewDomain(""); }}>{tr("Add a domain")}</Button>
        </div>
      </div>
      <ErrorBox error={save.error} />
      <Button className="mt-3" variant="primary" loading={save.isPending} onClick={() => save.mutate(c)}>{tr("Save")}</Button>
    </Card>
  );
}

function Running({ s }: { s: MailState }) {
  const simple = simpleMode(useUILevel());
  const save = useSave();
  const [removing, setRemoving] = useState(false);
  const down = s.config.enabled ? Object.entries(s.services ?? {}).filter(([, on]) => !on).map(([n]) => n) : [];
  return (
    <div className="space-y-5">
      <Card>
        <div className="flex flex-wrap items-center gap-3" data-mail-status>
          <Switch checked={s.config.enabled} onChange={(v) => save.mutate({ ...s.config, enabled: v })} label={<span className="font-medium">{tr("Mail server")}</span>} />
          {s.config.enabled ? (down.length ? <Badge tone="danger" dot>{tr("Not running: {0}", down.join(", "))}</Badge> : <Badge tone="ok" dot>{tr("Running")}</Badge>) : <Badge>{tr("Off")}</Badge>}
          <span className="mono text-muted text-[12.5px]">{s.config.domains.map((d) => "@" + d.name).join(" ")}</span>
          <span className="ml-auto flex items-center gap-1.5 text-[12.5px]"><ShieldCheck size={14} className="text-ok" />{s.config.spam.off ? tr("Spam filter off") : tr("Spam goes to the Junk folder")}</span>
        </div>
        {!s.config.spam.off && <p className="text-muted mt-2 text-[12px]">{tr("To teach the spam filter, move a message into the Junk folder (it is spam) or out of it (it is not).")}</p>}
        {s.config.enabled && <FirewallBox s={s} />}
        {s.moving && <div className="mt-3"><Notice>{tr("The mail is being moved to another volume: the mail server starts again at the end.")}</Notice></div>}
        <ErrorBox error={save.error} />
      </Card>
      <DnsCard s={s} />
      <div className="grid gap-5 lg:grid-cols-2">
        <MailboxesCard s={s} />
        <ConnectCard s={s} />
      </div>
      <AliasesCard s={s} />
      <SendingCard key={JSON.stringify(s.config.relay)} s={s} />
      <div className="grid gap-5 lg:grid-cols-2">
        <WebmailCard s={s} />
        <BackupCard s={s} />
      </div>
      {!simple && <AdvancedCard key={JSON.stringify(s.config)} s={s} />}
      {simple && <p className="text-muted text-[12px]">{tr("Other domains, quotas, the spam filter level and POP3 are in advanced mode.")}</p>}
      <div className="flex justify-end">
        <Button variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={() => setRemoving(true)}>{tr("Uninstall")}</Button>
      </div>
      {removing && <ComponentUninstallModal id="mail" label={tr("Mail server")} onClose={() => setRemoving(false)} />}
    </div>
  );
}

export default function MailPage() {
  const { data, isLoading, error } = useQuery({ queryKey: ["mail"], queryFn: () => api.get<MailState>("/api/mail") });
  return (
    <div>
      <PageHeader title={tr("Mail server")} subtitle={tr("Your own e-mail addresses, kept on the NAS")} icon={<MailIcon size={20} />} />
      {isLoading ? <Spinner /> : error ? <ErrorBox error={error} /> : !data ? null : !data.installed ? <NotInstalled /> : data.config.domains.length === 0 ? <Wizard s={data} /> : <Running s={data} />}
      {data && !data.installed && data.hasMail && <div className="mt-3"><Notice tone="warn"><span className="flex items-center gap-1.5"><AlertTriangle size={14} />{tr("Mail from an earlier installation is still on the NAS: it is served again once installed.")}</span></Notice></div>}
    </div>
  );
}
