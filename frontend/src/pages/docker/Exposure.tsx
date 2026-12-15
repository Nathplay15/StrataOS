import { useState } from "react";
import { Cloud, Globe2, House } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import { cx } from "../../lib/format";
import type { AppExposure, ExposureMeta } from "../../lib/types";
import { Badge, Button, ErrorBox, Field, Input, Modal, Notice, Switch } from "../../components/ui";

/** How an app can be reached, at a glance on its card. */
export function ExposureBadge({ exposure }: { exposure?: AppExposure }) {
  if (!exposure || exposure.mode === "local") return <Badge>{tr("Local")}</Badge>;
  const broken = exposure.status !== "ok";
  return (
    <Badge tone={broken ? "warn" : "accent"} dot title={broken ? statusText(exposure.status) : undefined}>
      {exposure.mode === "tunnel" ? tr("Tunnel") : tr("Published")} · {exposure.host}
    </Badge>
  );
}

export function statusText(status: AppExposure["status"]) {
  return {
    ok: "",
    "proxy-off": tr("Published, but the app domains are not being served (reverse proxy off or ports 80/443 busy)."),
    "tunnel-down": tr("Published through Cloudflare Tunnel, but the tunnel is not connected."),
    "cert-error": tr("Published, but its Let's Encrypt certificate could not be obtained."),
  }[status];
}

/** The address clients open for a stack: its published HTTPS name when it
 *  has one (even broken: the status is shown, never a silent HTTP
 *  fallback), else its plain-HTTP local port. */
export function exposureUrl(exposure: AppExposure | undefined, host: string, port: string | number | undefined) {
  if (exposure && exposure.mode !== "local" && exposure.url) return exposure.url;
  return port ? `http://${host}:${port}` : undefined;
}

type Mode = AppExposure["mode"];

/** Internet-access choice of one installed app: local, NAS reverse proxy, or Cloudflare Tunnel. */
export function ExposureButton({ stack, name, exposure, meta }: { stack: string; name: string; exposure?: AppExposure; meta?: ExposureMeta }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="sm" variant="ghost" onClick={() => setOpen(true)}>{tr("Internet access")}</Button>
      {open && <ExposureModal stack={stack} name={name} exposure={exposure} meta={meta} onClose={() => setOpen(false)} />}
    </>
  );
}

function ExposureModal({ stack, name, exposure, meta, onClose }: { stack: string; name: string; exposure?: AppExposure; meta?: ExposureMeta; onClose: () => void }) {
  const [mode, setMode] = useState<Mode>(exposure?.mode ?? "local");
  const [host, setHost] = useState(exposure?.host ?? "");
  // Publishing asks for the NAS sign-in by default when single sign-on is configured.
  const [sso, setSso] = useState(exposure && exposure.mode !== "local" ? !!exposure.sso : !!meta?.ssoConfigured);
  const [lanOnly, setLanOnly] = useState(!!exposure?.lanOnly);
  const [allowedIPs, setAllowedIPs] = useState((exposure?.allowedIPs ?? []).join(", "));
  const save = useAction(
    () => api.put(`/api/apps/exposure/${stack}`, {
      mode, host: host.trim(), sso, lanOnly,
      allowedIPs: allowedIPs.split(/[\s,]+/).filter(Boolean),
    }),
    { success: tr("Internet access saved"), onDone: onClose },
  );
  const test = useAction(() => api.post<{ verdict: string }>("/api/remote/check", { host: host.trim(), port: 443, ui: false, via: "tunnel" }));
  const card = (m: Mode, icon: React.ReactNode, title: string, text: string) => (
    <button
      type="button"
      onClick={() => setMode(m)}
      className={cx("flex w-full items-start gap-3 rounded-xl border p-3 text-left", mode === m ? "border-accent bg-accent/5" : "border-line hover:border-accent/50")}
      aria-pressed={mode === m}
    >
      <span className="mt-0.5 shrink-0 text-accent">{icon}</span>
      <span>
        <span className="block text-[13.5px] font-medium">{title}</span>
        <span className="block text-[12.5px] text-muted">{text}</span>
      </span>
      <span className={cx("ml-auto mt-1 h-3.5 w-3.5 shrink-0 rounded-full border", mode === m ? "border-accent bg-accent" : "border-line")} />
    </button>
  );
  return (
    <Modal
      open onClose={onClose} title={tr("Internet access of {0}", name)} wide
      footer={<>
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" loading={save.isPending} disabled={mode !== "local" && (!host.trim() || (mode === "tunnel" && !meta?.tunnelConfigured))} onClick={() => save.mutate()}>{tr("Save")}</Button>
      </>}
    >
      <div className="space-y-4">
        <ErrorBox error={save.error} />
        {exposure && exposure.mode !== "local" && exposure.status !== "ok" && <Notice tone="warn">{statusText(exposure.status)}</Notice>}
        <div className="space-y-2">
          {card("local", <House size={17} />, tr("Local only"),
            tr("Not published on the Internet. The app stays reachable on your local network, in plain HTTP if you open its port directly."))}
          {card("domain", <Globe2 size={17} />, tr("Reverse proxy of the NAS"),
            tr("Published under your domain through the NAS reverse proxy, with HTTPS. Needs a domain name, DNS pointing to your router and ports 80 and 443 forwarded to the NAS."))}
          {card("tunnel", <Cloud size={17} />, tr("Cloudflare Tunnel"),
            tr("Published through Cloudflare Tunnel, without opening any port. Needs a Cloudflare account and a domain managed by Cloudflare. Uploads are limited to 100 MB on the free plan."))}
        </div>
        {mode === "local" && exposure?.localUrl && (
          <div className="text-[12.5px] text-muted">{tr("Local address:")} <span className="mono">{exposure.localUrl}</span></div>
        )}
        {mode !== "local" && (
          <>
            <Field label={tr("Host name")} hint={mode === "domain"
              ? tr("Its DNS record must point to the public address of your router (ports 80 and 443 forwarded to the NAS).")
              : tr("The public hostname of the tunnel, in your Cloudflare domain.")}>
              <Input className="mono" value={host} onChange={(e) => setHost(e.target.value.trim())} placeholder="jellyfin.example.com" />
            </Field>
            <Switch
              checked={sso && !!meta?.ssoConfigured}
              onChange={setSso}
              disabled={!meta?.ssoConfigured}
              label={tr("Require StrataOS sign-in")}
              hint={meta?.ssoConfigured
                ? tr("Visitors sign in to the NAS before reaching the app.")
                : tr("Single sign-on is not configured on this NAS.")}
            />
            <details>
              <summary className="cursor-pointer text-[12.5px] text-muted">{tr("Advanced")}</summary>
              <div className="mt-3 space-y-4">
                {mode === "domain" && (
                  <Switch checked={lanOnly} onChange={setLanOnly} label={tr("Local network only")}
                    hint={tr("Visitors from the Internet are refused (local, VPN and Tailscale addresses are allowed).")} />
                )}
                <Field label={tr("Restrict to addresses (optional)")}
                  hint={tr("IP addresses or networks (CIDR), separated by commas: 192.168.1.0/24, 100.64.0.5. Leave empty to allow everyone.")}>
                  <Input className="mono" value={allowedIPs} onChange={(e) => setAllowedIPs(e.target.value)} placeholder="192.168.1.0/24, 100.64.0.5" />
                </Field>
              </div>
            </details>
          </>
        )}
        {mode === "tunnel" && !meta?.tunnelConfigured && (
          <Notice tone="warn">{tr("Cloudflare Tunnel is not configured yet: set it up in Remote access first.")}</Notice>
        )}
        {mode === "tunnel" && meta?.tunnelConfigured && host.trim() && (
          <div className="space-y-3">
            <Notice>
              {tr("In the Cloudflare dashboard, add the public hostname {0} to your tunnel and point it to https://localhost:443 with \"No TLS Verify\". The NAS reverse proxy then applies sign-in and restrictions; do not point it at the app port directly.", host.trim())}
            </Notice>
            <div className="flex items-center gap-3">
              <Button size="sm" loading={test.isPending} onClick={() => test.mutate()}>{tr("Test")}</Button>
              {test.data && (test.data.verdict === "reachable"
                ? <Badge tone="ok" dot>{tr("Reachable from outside")}</Badge>
                : test.data.verdict === "partial"
                  ? <Badge tone="warn" dot>{tr("Reachable, with a problem")}</Badge>
                  : test.data.verdict === "unreachable"
                    ? <Badge tone="danger" dot>{tr("Not reachable from outside")}</Badge>
                    : <Badge dot>{tr("Could not be confirmed from the NAS")}</Badge>)}
            </div>
            <ErrorBox error={test.error} />
          </div>
        )}
      </div>
    </Modal>
  );
}
