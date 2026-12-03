import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Mail } from "lucide-react";
import { api, errorDetail } from "../../lib/api";
import type { Settings } from "../../lib/types";
import { tr } from "../../lib/i18n";
import { Button, Card, Field, Input, Notice, Select, useUI } from "../../components/ui";
import { TLSTrustField } from "../../components/TLSTrust";

// Settings → Notifications: alerts by e-mail, first and step by step. The
// common providers fill in the mail server; "Other" shows its fields.

type Provider = { id: string; name: string; host: string; port: number; security: string; domains: string[]; appPassword?: boolean };

/** Mail servers of common providers (submission with authentication). */
const PROVIDERS: Provider[] = [
  { id: "gmail", name: "Gmail", host: "smtp.gmail.com", port: 587, security: "starttls", domains: ["gmail.com", "googlemail.com"], appPassword: true },
  { id: "icloud", name: "iCloud", host: "smtp.mail.me.com", port: 587, security: "starttls", domains: ["icloud.com", "me.com", "mac.com"], appPassword: true },
  { id: "yahoo", name: "Yahoo", host: "smtp.mail.yahoo.com", port: 465, security: "tls", domains: ["yahoo.com", "yahoo.fr", "ymail.com"], appPassword: true },
  { id: "orange", name: "Orange", host: "smtp.orange.fr", port: 465, security: "tls", domains: ["orange.fr", "wanadoo.fr"] },
  { id: "free", name: "Free", host: "smtp.free.fr", port: 465, security: "tls", domains: ["free.fr"] },
  { id: "sfr", name: "SFR", host: "smtp.sfr.fr", port: 465, security: "tls", domains: ["sfr.fr", "neuf.fr"] },
  { id: "laposte", name: "La Poste", host: "smtp.laposte.net", port: 465, security: "tls", domains: ["laposte.net"] },
];

const providerOf = (host: string) => PROVIDERS.find((p) => p.host === host)?.id ?? (host ? "other" : "");

/** The mail server as an address for the certificate check (smtps: implicit TLS, smtp: STARTTLS). */
const smtpAddress = (s: Settings) => {
  const port = s.smtpPort || 587;
  const tls = s.smtpSecurity === "tls" || ((!s.smtpSecurity || s.smtpSecurity === "auto") && port === 465);
  return `${tls ? "smtps" : "smtp"}://${s.smtpHost.includes(":") ? `[${s.smtpHost}]` : s.smtpHost}:${port}`;
};

const Step = ({ n, title, children }: { n: number; title: string; children: React.ReactNode }) => (
  <li className="flex gap-3">
    <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-accent-soft text-[12px] font-semibold text-accent" aria-hidden>{n}</span>
    <div className="min-w-0 flex-1 space-y-3"><div className="text-[13.5px] font-medium">{title}</div>{children}</div>
  </li>
);

export function EmailCard({ s, update, saved, onSave }: { s: Settings; update: (p: Partial<Settings>) => void; saved: Settings; onSave: () => Promise<unknown> }) {
  const qc = useQueryClient();
  const { toast } = useUI();
  const configured = !!saved.smtpHost && !!saved.notifyEmail;
  const [editing, setEditing] = useState(false);
  const [provider, setProvider] = useState(() => providerOf(s.smtpHost));
  const [busy, setBusy] = useState(false);
  const p = PROVIDERS.find((x) => x.id === provider);

  const choose = (id: string) => {
    setProvider(id);
    const x = PROVIDERS.find((y) => y.id === id);
    if (x) update({ smtpHost: x.host, smtpPort: x.port, smtpSecurity: x.security });
  };
  // The address names the account, the sender and (by default) the recipient.
  const setAddress = (a: string) => {
    const patch: Partial<Settings> = { smtpUser: a, smtpFrom: a };
    if (!s.notifyEmail || s.notifyEmail === s.smtpUser) patch.notifyEmail = a;
    const dom = a.split("@")[1]?.toLowerCase();
    const x = dom ? PROVIDERS.find((y) => y.domains.includes(dom)) : undefined;
    if (x && provider === "") {
      setProvider(x.id);
      Object.assign(patch, { smtpHost: x.host, smtpPort: x.port, smtpSecurity: x.security });
    }
    update(patch);
  };
  const cancel = () => {
    update({ smtpHost: saved.smtpHost, smtpPort: saved.smtpPort, smtpSecurity: saved.smtpSecurity, smtpUser: saved.smtpUser, smtpPassword: saved.smtpPassword, smtpFrom: saved.smtpFrom, notifyEmail: saved.notifyEmail, smtpTls: saved.smtpTls });
    setProvider(providerOf(saved.smtpHost));
    setEditing(false);
  };
  const saveAndTest = async () => {
    setBusy(true);
    try {
      await onSave();
      await qc.invalidateQueries({ queryKey: ["settings"] });
      qc.invalidateQueries({ queryKey: ["ui-start"] });
      const r = await api.post<{ sent: string[] }>("/api/settings/test-notification");
      toast(tr("Notification sent ({0})", r.sent.join(", ")));
      setEditing(false);
    } catch (e) {
      toast((e as Error).message, "error", errorDetail(e));
    } finally {
      setBusy(false);
    }
  };
  const ready = !!s.smtpHost && !!s.notifyEmail && (provider !== "" || !!s.smtpHost);

  return (
    <Card id="settings-email" className="@4xl:col-span-2" title={<span className="flex items-center gap-2"><Mail size={16} /> {" "}{tr("Alerts by e-mail")}</span>}>
      {!editing ? (
        <div className="flex flex-wrap items-center gap-3">
          <p className="min-w-0 flex-1 text-[13px]">
            {configured ? tr("Alerts are sent to {0} through {1}.", saved.notifyEmail, saved.smtpHost) : tr("Get an e-mail when a disk fails, a backup stops or the NAS needs you.")}
          </p>
          <Button variant={configured ? "secondary" : "primary"} onClick={() => setEditing(true)}>{configured ? tr("Change") : tr("Set up e-mail alerts")}</Button>
        </div>
      ) : (
        <div className="space-y-5">
          <ol className="space-y-5">
            <Step n={1} title={tr("Your e-mail provider")}>
              <Select value={provider} onChange={(e) => choose(e.target.value)} aria-label={tr("Your e-mail provider")}>
                <option value="">{tr("Choose…")}</option>
                {PROVIDERS.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
                <option value="other">{tr("Other (mail server details)")}</option>
              </Select>
              {provider === "other" && (
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={tr("SMTP server")}><Input value={s.smtpHost} onChange={(e) => update({ smtpHost: e.target.value })} /></Field>
                  <Field label={tr("Port")}><Input type="number" value={s.smtpPort} onChange={(e) => update({ smtpPort: +e.target.value })} /></Field>
                  <Field label={tr("Encryption")}>
                    <Select value={s.smtpSecurity || "auto"} onChange={(e) => update({ smtpSecurity: e.target.value })}>
                      <option value="auto">{tr("Automatic (TLS on 465, otherwise STARTTLS)")}</option>
                      <option value="tls">{tr("Direct TLS (SSL)")}</option>
                      <option value="starttls">{tr("STARTTLS required")}</option>
                      <option value="none">{tr("None (local network only)")}</option>
                    </Select>
                  </Field>
                  <Field label={tr("SMTP user")}><Input value={s.smtpUser} onChange={(e) => update({ smtpUser: e.target.value })} /></Field>
                  <Field label={tr("Sender")} className="sm:col-span-2"><Input value={s.smtpFrom} onChange={(e) => update({ smtpFrom: e.target.value })} /></Field>
                  {s.smtpHost && s.smtpSecurity !== "none" && <div className="sm:col-span-2"><TLSTrustField address={smtpAddress(s)} value={s.smtpTls ?? {}} onChange={(v) => update({ smtpTls: v })} /></div>}
                </div>
              )}
            </Step>
            <Step n={2} title={tr("The address that sends the alerts")}>
              <div className="grid gap-3 sm:grid-cols-2">
                {provider !== "other" && <Field label={tr("E-mail address")}><Input type="email" autoComplete="off" value={s.smtpUser} onChange={(e) => setAddress(e.target.value)} placeholder="name@example.com" /></Field>}
                <Field label={tr("Password")} hint={p?.appPassword ? tr("{0} asks for an app password: create one in the security settings of your account (two-step verification must be on), then paste it here.", p.name) : undefined}>
                  <Input type="password" autoComplete="new-password" value={s.smtpPassword} onChange={(e) => update({ smtpPassword: e.target.value })} />
                </Field>
              </div>
            </Step>
            <Step n={3} title={tr("Who receives the alerts")}>
              <Field label={tr("Alert recipient")} hint={tr("The address where you usually read your mail.")}><Input value={s.notifyEmail} onChange={(e) => update({ notifyEmail: e.target.value })} /></Field>
            </Step>
            <Step n={4} title={tr("Save and check")}>
              <p className="text-muted text-[12.5px]">{tr("A test message is sent at once. If it does not arrive, look in the spam folder, then check the password.")}</p>
              <div className="flex flex-wrap gap-2">
                <Button variant="primary" loading={busy} disabled={!ready} onClick={saveAndTest}>{tr("Save and send a test")}</Button>
                <Button onClick={cancel} disabled={busy}>{tr("Cancel")}</Button>
              </div>
            </Step>
          </ol>
          {!configured && <Notice>{tr("Telegram, ntfy (phone notifications) and webhooks are below, and the StrataOS app on a phone receives the alerts too.")}</Notice>}
        </div>
      )}
    </Card>
  );
}
