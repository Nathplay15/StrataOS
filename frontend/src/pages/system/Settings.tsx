import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, Bell, Bot, Captions, Clock, Download, Gauge, Settings as Cog, Lock, Mic, Share2, Shield, Wrench } from "lucide-react";
import { SpeechToTextCard } from "../../components/SpeechToText";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { Me, NotifyChannel, NotifyChannelId, NotifyLevel, Settings, SystemInfo, User } from "../../lib/types";
import { AdvancedFeaturesCard } from "../../components/AdvancedFeatures";
import { ExperimentalBadge, ExperimentalFeaturesCard } from "../../components/Experimental";
import { Badge, Button, Card, ErrorBox, Field, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../../components/ui";
import { tr, locale, languages } from "../../lib/i18n";
import { ConfigBackupCard } from "./ConfigBackup";
import { OfficeSettingsCard } from "../../components/OfficeSettings";
import { TLSTrustField } from "../../components/TLSTrust";
import { ComponentUninstallModal, uninstallable } from "../../components/Uninstall";
import { ApplianceConsoleCard, HDMIOutputCard } from "../../components/ApplianceConsole";
import { TvAccessoriesCard, TvAppsCard, TvCecCard, TvProfilesCard, TvScreensaverCard } from "../../components/TvSettings";
import { TvFlathubCard } from "../../components/TvFlathub";
import { AdminTwoFactorPolicy } from "../../components/AdminTwoFactorPolicy";
import { SignInProviders } from "../../components/SignInProviders";
import { LoginBackgroundCard } from "../../components/LoginBackground";
import { AssistantProvidersCard } from "../../components/AssistantProviders";
import { recentReveal, revealElement } from "../../lib/intent";
import { AppLink } from "../../components/AppLink";
import { EmailCard } from "./EmailAlerts";
import { NotificationKinds } from "../../components/NotificationKinds";
import { SetupGuide } from "../../components/SetupGuide";
import { experimentalOn, useUILevel } from "../../lib/uilevel";
import { bytes } from "../../lib/format";
import { normalizeWebHttp, recommendedHttpsUrl, type WebHttpMode } from "../../lib/webAccess";

type CertInfo = { source: "self-signed" | "custom" | "letsencrypt" | "letsencrypt-dns"; subject: string; issuer: string; dnsNames: string[] | null; notAfter: string; active: boolean };

type AcmeForm = { domain: string; email: string; mode: "http" | "dns"; token: string; zoneId: string };

export function CertificatesCard() {
  const { confirm } = useUI();
  const { data } = useQuery({ queryKey: ["certs"], queryFn: () => api.get<{ certificates: CertInfo[]; acmeDomain: string; acmeEmail: string; acmeMode: string; dnsReady: boolean }>("/api/system/certificates") });
  const [imp, setImp] = useState<{ cert: string; key: string } | null>(null);
  const [acme, setAcme] = useState<AcmeForm | null>(null);
  const upload = useAction(() => api.put("/api/system/certificates/custom", imp), { success: tr("Certificate imported (active immediately)"), onDone: () => setImp(null) });
  const remove = useAction(() => api.del("/api/system/certificates/custom"), { success: tr("Imported certificate deleted") });
  const saveAcme = useAction((v: AcmeForm) => api.put("/api/system/certificates/acme", v), { success: tr("Let's Encrypt disabled"), onDone: () => setAcme(null) });
  const label = { "self-signed": tr("Self-signed"), custom: tr("Imported"), letsencrypt: "Let's Encrypt", "letsencrypt-dns": "Let's Encrypt (DNS)" };
  const readFile = (f: File | undefined, k: "cert" | "key") => f?.text().then((t) => setImp((p) => ({ cert: "", key: "", ...p, [k]: t })));
  return (
    <Card id="settings-https" title={<span className="flex items-center gap-2"><Lock size={16} /> {" "}{tr("HTTPS certificate")}</span>} className="@4xl:col-span-2" actions={<>
      <Button size="sm" onClick={() => setImp({ cert: "", key: "" })}>{tr("Import a certificate")}</Button>
      <Button size="sm" onClick={() => setAcme({ domain: data?.acmeDomain ?? "", email: data?.acmeEmail ?? "", mode: data?.acmeMode === "dns" ? "dns" : "http", token: "", zoneId: "" })}>{tr("Let's Encrypt")}</Button>
    </>}>
      <div className="space-y-2">
        {data?.certificates.map((c) => (
          <div key={c.source} className="flex flex-wrap items-center gap-3 rounded-xl bg-panel-2 px-4 py-2.5 text-[13px]">
            <Badge tone={c.active ? "ok" : "neutral"}>{label[c.source]}{c.active ? tr(" · used") : ""}</Badge>
            <span className="font-medium">{c.subject}</span>
            <span className="text-muted">{tr("issued by")}{" "}{c.issuer} {" "}{tr("· expires on")}{" "}{new Date(c.notAfter).toLocaleDateString(locale)}</span>
            {c.dnsNames && c.dnsNames.length > 0 && <span className="mono text-muted text-[11.5px]">{c.dnsNames.join(", ")}</span>}
            <div className="flex-1" />
            {c.source === "custom" && <Button size="sm" variant="ghost" className="text-danger" onClick={async () => { if (await confirm({ title: tr("Delete the imported certificate?"), text: tr("The self-signed certificate will be used again."), danger: true })) remove.mutate(); }}>{tr("Delete")}</Button>}
          </div>
        ))}
        {data?.acmeDomain && <div className="text-[12.5px] text-muted">{tr("Let's Encrypt active for")}{" "}<b>{data.acmeDomain}</b> {" "}{tr("(used when the NAS is accessed by this name; automatic renewal).")}</div>}
      </div>
      <Modal open={!!imp} onClose={() => setImp(null)} title={tr("Import a certificate")} wide footer={<>
        <Button onClick={() => setImp(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!imp?.cert || !imp?.key} loading={upload.isPending} onClick={() => upload.mutate()}>{tr("Import")}</Button>
      </>}>
        {imp && (
          <div className="space-y-4">
            <Field label={tr("Certificate (PEM, with intermediate chain)")} hint={<input type="file" accept=".pem,.crt,.cer" onChange={(e) => readFile(e.target.files?.[0], "cert")} />}><textarea className="input mono h-32" value={imp.cert} onChange={(e) => setImp({ ...imp, cert: e.target.value })} placeholder={tr("-----BEGIN CERTIFICATE-----")} /></Field>
            <Field label={tr("Private key (PEM)")} hint={<input type="file" accept=".pem,.key" onChange={(e) => readFile(e.target.files?.[0], "key")} />}><textarea className="input mono h-32" value={imp.key} onChange={(e) => setImp({ ...imp, key: e.target.value })} placeholder={tr("-----BEGIN PRIVATE KEY-----")} /></Field>
            <ErrorBox error={upload.error} />
          </div>
        )}
      </Modal>
      <Modal open={!!acme} onClose={() => setAcme(null)} title={tr("Let's Encrypt certificate")} footer={<>
        {data?.acmeDomain && <Button className="mr-auto" variant="danger" onClick={() => saveAcme.mutate({ domain: "", email: "", mode: "http", token: "", zoneId: "" })}>{tr("Disable")}</Button>}
        <Button onClick={() => setAcme(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!acme?.domain} loading={saveAcme.isPending} onClick={() => saveAcme.mutate(acme!)}>{tr("Enable")}</Button>
      </>}>
        {acme && (
          <div className="space-y-4">
            <Field label={tr("Challenge type")}>
              <Select value={acme.mode} onChange={(e) => setAcme({ ...acme, mode: e.target.value as "http" | "dns" })}>
                <option value="http">{tr("HTTP-01 (port 80 forwarded)")}</option>
                <option value="dns">{tr("DNS-01 (Cloudflare)")}</option>
              </Select>
            </Field>
            {acme.mode === "http" ? (
              <Notice>{tr("Prerequisites: a domain name (e.g. nas.mydomain.com) pointing to your public IP address, and the")}{" "}<b>{tr("port 80")}</b> {" "}{tr("on your router forwarded to the NAS. The certificate is obtained and then renewed automatically.")}</Notice>
            ) : (
              <Notice>{tr("Prerequisites: a domain name (e.g. nas.mydomain.com) pointing to your public IP address. The certificate is obtained and then renewed automatically; no port forwarding is needed.")}</Notice>
            )}
            <Field label={tr("Domain name")}><Input value={acme.domain} onChange={(e) => setAcme({ ...acme, domain: e.target.value })} /></Field>
            <Field label={tr("Email (expiration notice)")}><Input type="email" value={acme.email} onChange={(e) => setAcme({ ...acme, email: e.target.value })} /></Field>
            {acme.mode === "dns" && (
              <>
                <Field label={tr("Cloudflare API token (Zone DNS: edit)")} hint={data?.dnsReady ? tr("Leave empty to reuse the token of the Cloudflare dynamic DNS.") : undefined}><Input value={acme.token} onChange={(e) => setAcme({ ...acme, token: e.target.value })} /></Field>
                <Field label={tr("Cloudflare zone ID")} hint={data?.dnsReady ? tr("Leave empty to reuse the token of the Cloudflare dynamic DNS.") : undefined}><Input value={acme.zoneId} onChange={(e) => setAcme({ ...acme, zoneId: e.target.value })} /></Field>
              </>
            )}
            <ErrorBox error={saveAcme.error} />
          </div>
        )}
      </Modal>
    </Card>
  );
}

type Profile = { auto: boolean; reason: string; low: boolean; backgroundIndexing: boolean; memTotal: number };

/** Resource profile (low on small boards) and the background indexing it turns off. */
export function PerformanceCard({ s, set }: { s: Settings; set: <K extends keyof Settings>(k: K, v: Settings[K]) => void }) {
  const p = useQuery({ queryKey: ["system-profile"], queryFn: () => api.get<Profile>("/api/system/profile") });
  const auto = p.data ? (p.data.auto ? tr("low resources ({0})", p.data.reason === "raspberry-pi" ? tr("Raspberry Pi") : tr("{0} of RAM", bytes(p.data.memTotal))) : tr("normal")) : "…";
  const lowNow = s.resourceProfile === "low" || (!s.resourceProfile && !!p.data?.auto);
  return (
    <Card id="settings-performance" title={<span className="flex items-center gap-2"><Gauge size={16} /> {" "}{tr("Performance")}</span>}>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("Resource profile")} hint={tr("Low resources: compressed swap in memory, a smaller system journal, a tighter memory limit for the service, and no indexing in the background.")}>
          <Select value={s.resourceProfile ?? ""} onChange={(e) => set("resourceProfile", e.target.value as Settings["resourceProfile"])}>
            <option value="">{tr("Automatic: {0}", auto)}</option>
            <option value="low">{tr("Low resources")}</option>
            <option value="normal">{tr("Normal")}</option>
          </Select>
        </Field>
        <Field label={tr("Background indexing")} hint={tr("Full-text search and photos are indexed every 30 minutes. Off, they are indexed only when you ask.")}>
          <Select value={s.backgroundIndex ?? ""} onChange={(e) => set("backgroundIndex", e.target.value as Settings["backgroundIndex"])}>
            <option value="">{lowNow ? tr("Automatic: off") : tr("Automatic: on")}</option>
            <option value="on">{tr("On")}</option>
            <option value="off">{tr("Off")}</option>
          </Select>
        </Field>
      </div>
    </Card>
  );
}

export function MetricsCard({ enabled }: { enabled: boolean }) {
  const { toast } = useUI();
  const [token, setToken] = useState("");
  const toggle = useAction((on: boolean) => api.put<{ token: string }>("/api/metrics", { enabled: on }), { onDone: (r) => setToken(r.token) });
  const url = `${location.protocol}//${location.host}/metrics`;
  const yaml = `scrape_configs:\n  - job_name: strataos\n    scheme: ${location.protocol.replace(":", "")}\n    tls_config: { insecure_skip_verify: true }\n    authorization: { credentials: ${token || "<jeton>"} }\n    static_configs:\n      - targets: ["${location.host}"]`;
  const grafana = async () => {
    const d = await api.get<unknown>("/api/metrics/grafana");
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([JSON.stringify(d, null, 2)], { type: "application/json" }));
    a.download = "strataos-grafana.json";
    a.click();
  };
  return (
    <Card id="settings-monitoring" title={<span className="flex items-center gap-2"><Activity size={16} />{tr("Monitoring (Prometheus, Grafana)")}</span>}>
      <div className="space-y-4">
        <Switch checked={enabled || !!token} onChange={(v) => toggle.mutate(v)} label={tr("Publish metrics")} hint={tr("CPU, memory, network, disks, volumes, RAID/ZFS/SMART health, backups, UPS, security, in Prometheus format at {0}", url)} />
        {token && (
          <div className="space-y-2">
            <Notice tone="warn">{tr("Access token (shown only once): copy it into the Prometheus configuration.")}</Notice>
            <div className="flex gap-2"><Input readOnly className="mono" value={token} onFocus={(e) => e.target.select()} /><Button onClick={() => { navigator.clipboard?.writeText(token); toast(tr("Token copied")); }}>{tr("Copy")}</Button></div>
          </div>
        )}
        {(enabled || token) && <>
          <pre className="mono overflow-auto rounded-lg bg-panel-2 p-3 text-[11.5px]">{yaml}</pre>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" icon={<Download size={14} />} onClick={grafana}>{tr("Grafana dashboard")}</Button>
            {enabled && !token && <Button size="sm" onClick={() => toggle.mutate(true)}>{tr("New token")}</Button>}
          </div>
          <p className="text-muted text-[12px]">{tr("Prometheus and Grafana are installed from the App Center; import the dashboard into Grafana, then choose the Prometheus data source.")}</p>
        </>}
        <ErrorBox error={toggle.error} />
      </div>
    </Card>
  );
}

// Components whose key is not self-explanatory.
const componentLabel: Record<string, string> = { android: tr("Android apps"), lxc: tr("Containers (LXC)"), docpreview: tr("Document previews (≈ 400 MB)"), stt: tr("Speech to text"), photos: tr("Media tools (ffmpeg, libvips)"), detect: tr("Person and vehicle detection (local)"), faces: tr("Face recognition for the cameras (local)"), ocr: tr("Text recognition (OCR)"), tv: tr("TV remote and accessories (HDMI-CEC, Bluetooth)"), kiosk: tr("HDMI kiosk (browser and Xorg)"), wifiap: tr("WiFi access point (hostapd, dnsmasq)"), kodi: "Kodi", retroarch: tr("RetroArch (retro games)"), flatpak: tr("Apps from Flathub (Flatpak)") };

// Period of the health report; before 0.9.1 only the monthly switch existed.
const reportPeriod = (s: Settings) => (s.report === "weekly" || s.report === "monthly" ? s.report : s.report === "off" ? "" : s.monthlyReport ? "monthly" : "");


export type SetSetting = <K extends keyof Settings>(k: K, v: Settings[K]) => void;
type FormProps = { s: Settings; set: SetSetting };

/** The NAS settings form (GET/PUT /api/settings) the cards below edit: the
 *  classic Settings page and the Control Panel modules each hold one. */
export function useSettingsForm() {
  const { data, isLoading, error } = useQuery({ queryKey: ["settings"], queryFn: () => api.get<Settings>("/api/settings") });
  const [s, setS] = useState<Settings | null>(null);
  useEffect(() => { if (data) setS(data); }, [data]);
  const save = useAction(() => api.put("/api/settings", s), { success: tr("Settings saved") });
  const set: SetSetting = (k, v) => setS((p) => (p ? { ...p, [k]: v } : p));
  const dirty = !!data && !!s && JSON.stringify(data) !== JSON.stringify(s);
  return { data, s, setS, set, save, dirty, isLoading, error };
}

/** Settings → General: time zone (applies at once). */
export function TimeCard() {
  const info = useQuery({ queryKey: ["sysinfo"], queryFn: () => api.get<SystemInfo>("/api/system/info") });
  const tz = useQuery({ queryKey: ["timezones"], queryFn: () => api.get<string[]>("/api/system/timezones"), staleTime: Infinity });
  const [zone, setZone] = useState("");
  useEffect(() => { if (info.data) setZone(info.data.timezone); }, [info.data]);
  const setTime = useAction(() => api.put("/api/system/time", { timezone: zone, ntp: true }), { success: tr("Time zone updated") });
  return (
    <Card id="settings-time" title={<span className="flex items-center gap-2"><Clock size={16} /> {" "}{tr("Date and time")}</span>}>
      <div className="flex items-end gap-2">
        <Field label={tr("Time zone")} className="flex-1">
          <Select value={zone} onChange={(e) => setZone(e.target.value)}>{tz.data?.map((z) => <option key={z}>{z}</option>)}</Select>
        </Field>
        <Button loading={setTime.isPending} onClick={() => setTime.mutate()}>{tr("Apply")}</Button>
      </div>
      <p className="mt-3 text-[12.5px] text-muted">{tr("NTP synchronization enabled automatically.")}</p>
    </Card>
  );
}

export function SpeechToTextSettingsCard() {
  return (
    <Card id="settings-stt" title={<span className="flex items-center gap-2"><Mic size={16} /> {" "}{tr("Speech to text")}</span>}>
      <SpeechToTextCard />
    </Card>
  );
}

/** Settings → Notifications: other channels, delivery and the health report (saved with the form). */
export function NotificationsCard({ s, set, setS, saved }: FormProps & { setS: (s: Settings) => void; saved?: Settings }) {
  const data = saved;
  const test = useAction(() => api.post<{ sent: string[] }>("/api/settings/test-notification"), { success: (r) => tr("Notification sent ({0})", r.sent.join(", ")) });
  const report = useAction(() => api.post<{ report: string; warning?: string }>("/api/settings/report", { period: reportPeriod(s) || "weekly" }), { success: (r) => r.warning ?? tr("Report sent") });
  return (
    <Card id="settings-notifications" className="@4xl:col-span-2" title={<span className="flex items-center gap-2"><Bell size={16} /> {" "}{tr("Other channels and delivery")}</span>} actions={<Button size="sm" loading={test.isPending} onClick={() => test.mutate()}>{tr("Test")}</Button>}>
      <div className="grid gap-4 sm:grid-cols-2">
        <TelegramFields s={s} set={set} saved={data} />
        <Field label={tr("Push notifications (ntfy)")} className="sm:col-span-2" hint={tr("Install the ntfy app (Android, iPhone) and subscribe to this topic. A long, unguessable name protects your alerts on the public ntfy.sh server.")}>
          <div className="flex gap-2">
            <Input className="mono" value={s.ntfyUrl ?? ""} onChange={(e) => set("ntfyUrl", e.target.value)} placeholder="https://ntfy.sh/…" />
            <Button onClick={() => set("ntfyUrl", `https://ntfy.sh/strata-${Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(36).padStart(2, "0")).join("").slice(0, 20)}`)}>{tr("Generate")}</Button>
          </div>
        </Field>
        {s.ntfyUrl && <Field label={tr("ntfy access token (optional)")} hint={tr("For a protected ntfy server")}><Input type="password" value={s.ntfyToken ?? ""} onChange={(e) => set("ntfyToken", e.target.value)} /></Field>}
        {s.ntfyUrl && !s.ntfyUrl.startsWith("https://ntfy.sh/") && <div className="sm:col-span-2"><TLSTrustField address={s.ntfyUrl} value={s.ntfyTls ?? {}} onChange={(v) => set("ntfyTls", v)} /></div>}
        <Field label={tr("Webhook (Discord, Slack, ntfy, Gotify…)")} className="sm:col-span-2" hint={tr("Receives a JSON POST (title, message, text, content).")}><Input value={s.webhookUrl} onChange={(e) => set("webhookUrl", e.target.value)} /></Field>
        {s.webhookUrl && <div className="sm:col-span-2"><TLSTrustField address={s.webhookUrl} value={s.webhookTls ?? {}} onChange={(v) => set("webhookTls", v)} /></div>}
        <Field label={tr("Volume full alert (%)")} hint={tr("Alert and dashboard warning when a volume exceeds this fill level. 50 to 99, default 90.")}><Input type="number" min={50} max={99} value={s.volumeFullPct ?? 0} onChange={(e) => set("volumeFullPct", +e.target.value)} /></Field>
        <Field label={tr("CPU alert (%)")} hint={tr("Warning when the CPU stays above this level on average. 10 to 99, 0 disables.")}><Input type="number" min={0} max={99} value={s.cpuAlertPct ?? 0} onChange={(e) => set("cpuAlertPct", +e.target.value)} /></Field>
        <Field label={tr("Memory alert (%)")} hint={tr("Warning when the memory stays above this level on average. 10 to 99, 0 disables.")}><Input type="number" min={0} max={99} value={s.memAlertPct ?? 0} onChange={(e) => set("memAlertPct", +e.target.value)} /></Field>
        <Field label={tr("Remind me of a problem that stays")} hint={tr("A problem (a weakening disk, a full volume) is notified once. It is notified again only if it gets worse, or as a reminder at this interval.")}>
          <Select value={String(s.alertRemindDays ?? 0)} onChange={(e) => set("alertRemindDays", +e.target.value)}>
            <option value="1">{tr("Every day")}</option>
            <option value="0">{tr("Every week (recommended)")}</option>
            <option value="30">{tr("Every month")}</option>
            <option value="-1">{tr("Never: only when it gets worse")}</option>
          </Select>
        </Field>
        <Field label={tr("Language of the messages sent by the NAS")} hint={tr("Alerts and health report, on all channels")}>
          <Select value={s.notifyLang ?? ""} onChange={(e) => set("notifyLang", e.target.value)}>
            <option value="">{tr("Automatic: {0} (language of the first administrator)", languages.find((l) => l.id === (s.notifyLangAuto || "en"))?.name ?? "English")}</option>
            {languages.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
          </Select>
        </Field>
      </div>
      <NotificationKinds s={s} set={set} />
      <NotifyDelivery s={s} set={set} />
      <div className="mt-4 flex flex-wrap items-center gap-3 rounded-xl border border-line p-4">
        <Field label={tr("Health report")} className="flex-1" hint={tr("Disk health and trends, space and growth, backups, updates, security score, notable events. Weekly: Monday at 8 AM; monthly: the 1st at 8 AM.")}>
          <Select value={reportPeriod(s) || "off"} onChange={(e) => setS({ ...s, report: e.target.value, monthlyReport: e.target.value === "monthly" })}>
            <option value="off">{tr("Off")}</option>
            <option value="weekly">{tr("Weekly")}</option>
            <option value="monthly">{tr("Monthly")}</option>
          </Select>
        </Field>
        <Button size="sm" loading={report.isPending} onClick={() => report.mutate()}>{tr("Send a test report now")}</Button>
      </div>
      {report.data && <pre className="mono mt-3 max-h-72 overflow-auto whitespace-pre-wrap rounded-lg bg-panel-2 p-3 text-[12px]">{report.data.report}</pre>}
      <p className="mt-3 text-[12.5px] text-muted">{tr("Alerts sent: degraded RAID, ZFS pool error, failing or weakening disk (SMART), full volume, virus found, failed task, power outage.")}</p>
    </Card>
  );
}

/** Settings → Security: session and plain-HTTP access (saved with the form). */
export function SessionSecurityCard({ s, set }: FormProps) {
  // Opened over plain HTTP, the card recommends the HTTPS address; the
  // HTTP choice stays the administrator's.
  const httpsUrl = recommendedHttpsUrl(location.protocol, location.hostname);
  return (
    <Card id="settings-security" title={<span className="flex items-center gap-2"><Shield size={16} /> {" "}{tr("Security")}</span>}>
      <Field label={tr("Session duration (hours)")}><Input type="number" min={1} max={720} value={s.sessionHours} onChange={(e) => set("sessionHours", +e.target.value)} /></Field>
      <div className="mt-4">
        <Field label={tr("Plain HTTP access to the interface (port 7070)")} hint={tr("HTTPS on port 7443 always works. Plain HTTP is not encrypted: anyone on the path can read the password and the session.")}>
          <Select value={normalizeWebHttp(s.webHttp)} onChange={(e) => set("webHttp", e.target.value as WebHttpMode)}>
            <option value="local">{tr("Local network only (recommended)")}</option>
            <option value="https">{tr("HTTPS only: redirect HTTP to HTTPS")}</option>
            <option value="any">{tr("Everywhere, including the Internet (not recommended)")}</option>
          </Select>
        </Field>
      </div>
      {httpsUrl && <div className="mt-3"><Notice>{tr("Recommended: open StrataOS over HTTPS, so your password and session stay encrypted on the network:")} <a className="mono font-medium text-accent underline" href={httpsUrl}>{httpsUrl}</a><span className="mt-1 block">{tr("The browser may warn about the self-signed certificate the first time: that is expected on your own network. Plain HTTP stays available as chosen above.")}</span></Notice></div>}
      <p className="mt-3 text-[12.5px] text-muted">{tr("The interface is available over HTTPS on port 7443 (self-signed certificate generated on first boot). Do not expose it directly to the Internet: use a VPN.")}</p>
    </Card>
  );
}

/** Settings → Advanced: SMB (saved with the form). */
export function SmbCard({ s, set }: FormProps) {
  return (
    <Card id="settings-smb" title={<span className="flex items-center gap-2"><Share2 size={16} /> {" "}{tr("File sharing (SMB)")}</span>}>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("Workgroup")}><Input value={s.workgroup} onChange={(e) => set("workgroup", e.target.value)} /></Field>
        <Field label={tr("Server description")}><Input value={s.serverString} onChange={(e) => set("serverString", e.target.value)} /></Field>
        <Field label={tr("Minimum protocol")} hint={tr("SMB1 is disabled for security reasons.")}>
          <Select value={s.smbMinProtocol} onChange={(e) => set("smbMinProtocol", e.target.value)}>
            <option value="SMB2">SMB2</option><option value="SMB2_10">{tr("SMB 2.1")}</option><option value="SMB3">SMB3</option><option value="SMB3_11">{tr("SMB 3.1.1")}</option>
          </Select>
        </Field>
        <Field label={tr("Empty the recycle bin after (days)")} hint={tr("Files deleted via SMB, purged every night at 3:30 AM. 0 = never.")}><Input type="number" min={0} value={s.trashDays} onChange={(e) => set("trashDays", Math.max(0, +e.target.value))} /></Field>
      </div>
      <div className="mt-4">
        <Switch checked={!s.noNetbios} onChange={(v) => set("noNetbios", !v)} label={tr("NetBIOS name service")} hint={tr("Lets Windows 7 and older find the NAS by its name. Windows 10 and later, macOS and Linux find it without it.")} />
        <div className="mt-3">
          <Switch checked={!s.spotlightOff} onChange={(v) => set("spotlightOff", !v)} label={tr("Spotlight search from a Mac")} hint={tr("The Finder's search box finds files on the shared folders by their name and their contents (from the full-text index). Each person only finds what they may open.")} />
        </div>
      </div>
    </Card>
  );
}

/** Settings → Advanced: the assistant's providers and quotas (saved with the form). */
export function AssistantSettingsCard({ s, set, me }: FormProps & { me?: Me }) {
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<User[]>("/api/users"), enabled: me?.role === "admin" });
  // An assistant provider is ready (api/h_uilevel.go).
  const ui = useUILevel(me);
  const assistantReady = ui.assistant;
  // Account sign-in by OAuth device flow (Mistral): the NAS asks the
  // provider for a code, the admin approves it in a browser, the NAS polls.
  const qcSettings = useQueryClient();
  const oauthDisconnect = useAction(() => api.post("/api/assistant/oauth/disconnect"), { success: tr("Account disconnected"), onDone: () => qcSettings.invalidateQueries({ queryKey: ["settings"] }) });
  return (
    <Card id="settings-assistant" title={<span className="flex items-center gap-2"><Bot size={16} /> {" "}{tr("Assistant (AI)")}</span>} className="@4xl:col-span-2">
      {s.assistantProvider?.startsWith("oauth:") && (
        <div className="mb-4 space-y-3">
          <Notice tone="warn">{tr("The Mistral account sign-in was removed: its endpoints could not be confirmed. Choose the API endpoint and paste a Mistral API key.")}</Notice>
          <Button loading={oauthDisconnect.isPending} onClick={() => { oauthDisconnect.mutate(); set("assistantProvider", ""); }}>{tr("Disconnect")}</Button>
        </div>
      )}
      <SetupGuide configured={assistantReady} benefit={tr("Answers questions about this NAS in plain words and helps with the settings.")} steps={[
        experimentalOn(ui)
          ? tr("Choose where the answers come from: a local model (no account, slower on a small NAS), your ChatGPT account, or a service with an API key (Mistral, OpenAI…).")
          : tr("Choose where the answers come from: a local model (no account, slower on a small NAS) or a service with an API key (Mistral, OpenAI…)."),
        tr("Click its name below and paste its API key: the address and the model are filled in for you."),
        tr("Save the providers, then open the Assistant."),
      ]}>
        <AssistantProvidersCard />
      </SetupGuide>
      <p className="mt-3 text-[12.5px] text-muted">{tr("The assistant answers questions about this NAS in the interface. It only sees what the signed-in user can, and every modifying action requires an explicit confirmation.")}</p>
      <p className="mt-3 text-[12.5px] text-muted">{tr("Local models need no key. The provider and the model can also be chosen for each conversation on the assistant page.")}</p>
      {me?.role === "admin" && (
        <div className="mt-5 border-t border-line pt-4">
          <div className="text-[13px] font-medium">{tr("Monthly token quota")}</div>
          <p className="mt-1 text-[12.5px] text-muted">{tr("How many tokens the assistant may use per account and per month. 0 = unlimited. Each account's usage is shown in its Memory panel on the assistant page.")}</p>
          <div className="mt-3 grid gap-4 sm:grid-cols-2">
            <Field label={tr("Default quota (all accounts)")} hint={tr("Tokens per account and per month; 0 = unlimited")}>
              <Input type="number" min={0} step={1000} value={s.assistantQuotaDefault ?? 0}
                onChange={(e) => set("assistantQuotaDefault", Math.max(0, parseInt(e.target.value, 10) || 0))} />
            </Field>
            <Field label={tr("Per-account overrides")} hint={tr("Empty = the default quota; 0 = unlimited for this account")}>
              <div className="max-h-40 space-y-1.5 overflow-y-auto pr-1">
                {(users.data ?? []).map((u) => (
                  <div key={u.username} className="flex items-center gap-2">
                    <span className="flex-1 truncate text-[12.5px]">{u.username}</span>
                    <Input type="number" min={0} step={1000} className="!w-28" aria-label={tr("Quota for {0}", u.username)}
                      value={s.assistantQuotas?.[u.username] ?? ""}
                      onChange={(e) => {
                        const raw = e.target.value;
                        const q = s.assistantQuotas ?? {};
                        if (raw === "") { const rest = { ...q }; delete rest[u.username]; set("assistantQuotas", rest); }
                        else set("assistantQuotas", { ...q, [u.username]: Math.max(0, parseInt(raw, 10) || 0) });
                      }} />
                  </div>
                ))}
                {!users.data?.length && <span className="text-[12px] text-muted">{tr("No account yet")}</span>}
              </div>
            </Field>
          </div>
        </div>
      )}
    </Card>
  );
}

/** Settings → Advanced: OpenSubtitles (saved with the form). */
export function SubtitlesCard({ s, set, saved }: FormProps & { saved?: Settings }) {
  const data = saved;
  return (
    <Card id="settings-subtitles" title={<span className="flex items-center gap-2"><Captions size={16} /> {" "}{tr("Subtitles (OpenSubtitles)")}</span>}>
      <SetupGuide configured={!!data?.osApiKey} benefit={tr("Finds subtitles for your films in your language: a Fetch subtitles button in the video player.")} steps={[
        tr("Create a free account on opensubtitles.com."),
        tr("In your profile, open API consumers and create one: it gives an API key."),
        tr("Paste the key, your user name and your password below, choose your languages, then Save."),
      ]}>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("API key")} className="sm:col-span-2" hint={tr("Your OpenSubtitles API key (opensubtitles.com): it enables the Fetch subtitles button in the video player.")}>
          <Input type="password" autoComplete="off" value={s.osApiKey ?? ""} onChange={(e) => set("osApiKey", e.target.value)} />
        </Field>
        <Field label={tr("Username")}><Input autoComplete="off" value={s.osUser ?? ""} onChange={(e) => set("osUser", e.target.value)} /></Field>
        <Field label={tr("Password")}><Input type="password" autoComplete="off" value={s.osPass ?? ""} onChange={(e) => set("osPass", e.target.value)} /></Field>
        <Field label={tr("Preferred languages")} className="sm:col-span-2" hint={tr("Comma separated language codes, most preferred first (e.g. fr,en)")}>
          <Input className="mono" value={s.subLangs ?? ""} onChange={(e) => set("subLangs", e.target.value)} placeholder="fr,en" />
        </Field>
      </div>
      <p className="mt-3 text-[12.5px] text-muted">{tr("Used by the Fetch subtitles button in the video player: the best match is downloaded next to the video as a .srt file.")}</p>
      </SetupGuide>
    </Card>
  );
}

/** Settings → Advanced: optional components (install and uninstall at once). */
export function ComponentsCard() {
  const comps = useQuery({ queryKey: ["components"], queryFn: () => api.get<Record<string, boolean>>("/api/system/components") });
  const install = useAction((c: string) => api.post(`/api/system/components/${c}/install`));
  const [uninstall, setUninstall] = useState("");
  // Android apps are experimental: listed once turned on, or installed.
  const exp = experimentalOn(useUILevel());
  return (
    <Card id="settings-components" title={<span className="flex items-center gap-2"><Wrench size={16} /> {" "}{tr("Components")}</span>} className="@4xl:col-span-2">
      <div className="@container"><div className="grid gap-2 @xl:grid-cols-2 @3xl:grid-cols-5">
        {Object.entries(comps.data ?? {}).filter(([k, v]) => k !== "android" || v || exp).map(([k, v]) => (
          <div key={k} className="flex items-center justify-between rounded-xl bg-panel-2 px-3 py-2.5">
            <span className="flex flex-wrap items-center gap-1.5 font-medium capitalize">{componentLabel[k] ?? k}{k === "android" && <ExperimentalBadge />}</span>
            {v ? <span className="flex items-center gap-1.5"><Badge tone="ok" dot>{tr("Installed")}</Badge>{uninstallable.includes(k) && <Button size="sm" variant="ghost" className="text-danger" onClick={() => setUninstall(k)}>{tr("Uninstall")}</Button>}</span> : (k === "zfs" || k === "docker" || k === "docpreview" || k === "photos" || k === "ocr" || k === "stt" || k === "tv" || k === "kiosk" || k === "wifiap" || k === "kodi" || k === "retroarch" || k === "flatpak") ? <Button size="sm" loading={install.isPending} onClick={() => install.mutate(k)}>{tr("Install")}</Button> : <Badge tone="warn">{tr("Absent")}</Badge>}
          </div>
        ))}
      </div></div>
      {uninstall && <ComponentUninstallModal id={uninstall} label={componentLabel[uninstall] ?? uninstall} onClose={() => setUninstall("")} />}
    </Card>
  );
}

/** Settings → Security: link to the security advisor. */
function AdvisorLinkCard() {
  return (
    <Card title={<span className="flex items-center gap-2"><Shield size={16} /> {" "}{tr("Security advisor")}</span>}>
      <p className="text-[13px] text-muted">{tr("Checks the settings of the NAS and tells what to improve")}</p>
      <div className="mt-3"><AppLink to="/system/security" className="text-accent text-[13px]">{tr("Open the security advisor →")}</AppLink></div>
    </Card>
  );
}

type SettingsTab = "general" | "notifications" | "security" | "advanced";

/** The tab of each card (search results, links with #id). */
const TAB_OF: Record<string, SettingsTab> = {
  "settings-advanced-features": "general", "settings-experimental": "general", "settings-login-page": "general", "settings-time": "general", "settings-console": "general", "settings-configbackup": "general", "settings-stt": "general",
  "settings-hdmi": "general", "settings-tv-cec": "general", "settings-tv-accessories": "general", "settings-tv-saver": "general", "settings-tv-apps": "general", "settings-tv-profiles": "general",
  "settings-email": "notifications", "settings-notifications": "notifications",
  "settings-security": "security", "settings-2fa": "security",
  "settings-smb": "advanced", "settings-performance": "advanced", "settings-https": "advanced", "settings-sso": "advanced", "settings-monitoring": "advanced",
  "settings-assistant": "advanced", "settings-subtitles": "advanced", "settings-office": "advanced", "settings-components": "advanced",
};

/** The classic Settings page: every card, in four tabs. The desktop's
 *  Control Panel shows the same cards in its modules (pages/system/cp). */
export default function SettingsPage({ me }: { me?: Me }) {
  const { data, s, setS, set, save, isLoading, error } = useSettingsForm();
  // Opened from the security advisor (/system/settings#settings-2fa), the
  // search or the getting-started list: the tab holding the card.
  const [tab, setTab] = useState<SettingsTab>(() => TAB_OF[recentReveal() ?? location.hash.slice(1)] ?? "general");
  useEffect(() => {
    const h = (e: Event) => { const t = TAB_OF[(e as CustomEvent<string>).detail]; if (t) setTab(t); };
    window.addEventListener("strata:reveal", h);
    if (location.hash.length > 1) revealElement(location.hash.slice(1));
    return () => window.removeEventListener("strata:reveal", h);
  }, []);
  if (isLoading || !s) return <Spinner />;
  // Save applies the settings form (tabs Notifications, Security, Advanced);
  // the cards of General apply at once.
  const saveButton = tab !== "general" && <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>;
  return (
    <div>
      <PageHeader title={tr("Settings")} subtitle={tr("General NAS configuration")} icon={<Cog size={20} />} actions={saveButton} />
      <ErrorBox error={error} />
      <Tabs tabs={[
        { id: "general", label: tr("General") },
        { id: "notifications", label: tr("Notifications") },
        { id: "security", label: tr("Security") },
        { id: "advanced", label: tr("Advanced") },
      ]} value={tab} onChange={setTab} />
      <div className="@container"><div className="grid gap-5 @4xl:grid-cols-2">
        {tab === "general" && <>
          {me && <AdvancedFeaturesCard me={me} />}
          {me && <ExperimentalFeaturesCard me={me} />}
          {me?.role === "admin" && <LoginBackgroundCard />}
          <TimeCard />
          <ApplianceConsoleCard />
          <HDMIOutputCard />
          <TvAppsCard />
          <TvFlathubCard />
          <TvProfilesCard />
          <TvCecCard />
          <TvAccessoriesCard />
          <TvScreensaverCard />
          <ConfigBackupCard />
          <SpeechToTextSettingsCard />
        </>}
        {tab === "notifications" && <>
          <EmailCard s={s} update={(x) => setS({ ...s, ...x })} saved={data!} onSave={() => api.put("/api/settings", s)} />
          <NotificationsCard s={s} set={set} setS={setS} saved={data} />
        </>}
        {tab === "security" && <>
          <SessionSecurityCard s={s} set={set} />
          <AdminTwoFactorPolicy />
          <AdvisorLinkCard />
        </>}
        {tab === "advanced" && <>
          <SmbCard s={s} set={set} />
          <PerformanceCard s={s} set={set} />
          <CertificatesCard />
          <SignInProviders />
          <MetricsCard enabled={!!data?.metricsToken} />
          <AssistantSettingsCard s={s} set={set} me={me} />
          <SubtitlesCard s={s} set={set} saved={data} />
          <OfficeSettingsCard />
          <ComponentsCard />
        </>}
      </div></div>
    </div>
  );
}

function TelegramFields({ s, set, saved }: { s: Settings; set: <K extends keyof Settings>(k: K, v: Settings[K]) => void; saved?: Settings }) {
  const chats = useAction(() => api.post<{ id: string; name: string; type: string }[]>("/api/settings/telegram-chats", { token: s.telegramToken }));
  return (
    <div className="space-y-3 rounded-xl border border-line p-4 sm:col-span-2">
      <div className="font-medium text-[13px]">{tr("Telegram bot")}</div>
      <SetupGuide configured={!!saved?.telegramToken && !!saved?.telegramChatId} benefit={tr("The alerts arrive as Telegram messages on your phone, free of charge.")} steps={[
        tr("In Telegram, open a chat with @BotFather, send /newbot and answer its two questions: it gives you a token."),
        tr("Paste the token below."),
        tr("Send any message to your new bot (or add it to a group)."),
        tr("Click \"Find the chat\", choose it, then Save and click Test."),
      ]}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("Bot token")}><Input type="password" autoComplete="off" value={s.telegramToken ?? ""} onChange={(e) => set("telegramToken", e.target.value)} placeholder="123456789:AA…" /></Field>
        <Field label={tr("Chat ID")}>
          <div className="flex gap-2">
            <Input className="mono" value={s.telegramChatId ?? ""} onChange={(e) => set("telegramChatId", e.target.value)} />
            <Button disabled={!s.telegramToken} loading={chats.isPending} onClick={() => chats.mutate()}>{tr("Find the chat")}</Button>
          </div>
        </Field>
      </div>
      {chats.data && (chats.data.length === 0 ? <Notice tone="warn">{tr("The bot has not received any message: send it a message first, then try again.")}</Notice> : (
        <div className="flex flex-wrap gap-2">
          {chats.data.map((c) => <Button key={c.id} size="sm" variant={s.telegramChatId === c.id ? "primary" : "secondary"} onClick={() => set("telegramChatId", c.id)}>{c.name || c.id} <span className="text-muted">({c.type})</span></Button>)}
        </div>
      ))}
      </SetupGuide>
    </div>
  );
}

// Per-channel switch and minimum level, and quiet hours.
function NotifyDelivery({ s, set }: { s: Settings; set: <K extends keyof Settings>(k: K, v: Settings[K]) => void }) {
  const channels: { id: NotifyChannelId; name: string; configured: boolean }[] = [
    { id: "email", name: tr("Email"), configured: !!s.smtpHost && !!s.notifyEmail },
    { id: "telegram", name: "Telegram", configured: !!s.telegramToken && !!s.telegramChatId },
    { id: "ntfy", name: "ntfy", configured: !!s.ntfyUrl },
    { id: "webhook", name: tr("Webhook"), configured: !!s.webhookUrl },
    // Paired phones of administrators (account menu → Mobile devices); always listed.
    { id: "mobile", name: tr("StrataOS app (phones)"), configured: true },
  ];
  const prefs = s.notifyChannels ?? {};
  const setChannel = (id: NotifyChannelId, v: NotifyChannel) => set("notifyChannels", { ...prefs, [id]: { ...prefs[id], ...v } });
  const q = s.quietHours ?? {};
  const setQuiet = (v: Partial<typeof q>) => set("quietHours", { start: "22:00", end: "07:00", ...q, ...v });
  return (
    <div className="mt-4 space-y-4 rounded-xl border border-line p-4">
      <div className="font-medium text-[13px]">{tr("Delivery")}</div>
      <div className="space-y-2">
        {channels.map((c) => {
          const p = prefs[c.id] ?? {};
          return (
            <div key={c.id} className="flex flex-wrap items-center gap-3 rounded-lg bg-panel-2 px-3 py-2">
              <div className="min-w-32 flex-1"><Switch checked={!p.disabled} onChange={(v) => setChannel(c.id, { disabled: !v })} label={c.name} hint={c.configured ? undefined : tr("Not configured")} /></div>
              <Select className="w-56" value={p.minLevel ?? ""} disabled={p.disabled} onChange={(e) => setChannel(c.id, { minLevel: e.target.value as NotifyLevel })}>
                <option value="">{tr("Everything (information and above)")}</option>
                <option value="warning">{tr("Warnings and errors")}</option>
                <option value="error">{tr("Errors only")}</option>
              </Select>
            </div>
          );
        })}
      </div>
      <div className="space-y-3 border-t border-line pt-4">
        <Switch checked={!!q.enabled} onChange={(v) => setQuiet({ enabled: v })} label={tr("Quiet hours")} hint={tr("During this time only errors are sent. Other notifications are dropped, not sent later (they stay in the event log).")} />
        {q.enabled && (
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("From")}><Input type="time" value={q.start ?? ""} onChange={(e) => setQuiet({ start: e.target.value })} /></Field>
            <Field label={tr("To")} hint={tr("NAS local time; may end the next day")}><Input type="time" value={q.end ?? ""} onChange={(e) => setQuiet({ end: e.target.value })} /></Field>
            <div className="sm:col-span-2"><Switch checked={!!q.silenceAll} onChange={(v) => setQuiet({ silenceAll: v })} label={tr("Silence everything, errors included")} /></div>
          </div>
        )}
      </div>
      <p className="text-[12px] text-muted">{tr("The Test button and the health report ignore levels and quiet hours, but not a disabled channel.")}</p>
    </div>
  );
}
