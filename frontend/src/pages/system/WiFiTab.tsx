import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Lock, Radio, ScanSearch, Trash2, Wifi, WifiOff } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { Badge, Button, Card, ErrorBox, Field, Input, Modal, Notice, Select, Spinner, Switch, useUI } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { TrialModal, type APCfg, type Config, type Pending } from "./Network";

type WiFiLink = { connected: boolean; ssid?: string; signalDbm?: number; freqMhz?: number; state: string };
type SavedNet = { ssid: string; hidden?: boolean; enabled?: boolean; pskSet?: boolean; priority?: number; security?: string };
type WiFiIface = { name: string; status: WiFiLink; config: { configured: boolean; networks: SavedNet[] } };
type WiFiData = { ifaces: WiFiIface[]; ap: APCfg | null; wpaInstalled: boolean; iwInstalled: boolean; apInstalled: boolean; /** Why the hotspot does not run although it is on. */ apProblem?: "" | "stopped" | "firewall" };
type ScanNet = { ssid: string; bssid: string; signalDbm: number; freqMhz?: number; security: string };
type NetData = { config: Config; pending: Pending | null };

const secTone = (s: string) => (s === "open" ? "neutral" : s === "WEP" ? "danger" : "ok") as "neutral" | "danger" | "ok";

const SEC_OPTIONS: [string, string][] = [
  ["auto", tr("Automatic (WPA2 or WPA3)")],
  ["wpa2+wpa3", tr("WPA2 + WPA3 (recommended)")],
  ["wpa3", tr("WPA3 only")],
  ["wpa2", tr("WPA2 only")],
];

/** WiFi tab of the Network page: scan, saved networks (several per link, with
 *  priorities and WPA3), and the WiFi access point (hotspot on its own
 *  subnet, optionally isolated and with a captive portal). Every change goes
 *  through the same trial apply as any network configuration change. */
export function WiFiTab() {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const wifi = useQuery({ queryKey: ["network-wifi"], queryFn: () => api.get<WiFiData>("/api/system/network/wifi"), refetchInterval: 5000 });
  const net = useQuery({ queryKey: ["network"], queryFn: () => api.get<NetData>("/api/system/network") });
  const [scanIface, setScanIface] = useState<string | null>(null);
  const [scanRes, setScanRes] = useState<ScanNet[] | null>(null);
  const [target, setTarget] = useState<{ iface: string; ssid: string; security: string } | null>(null);
  const [psk, setPsk] = useState("");
  const [trial, setTrial] = useState<Pending | null>(null);
  // Access point editor.
  const [ap, setAp] = useState<APCfg>({});
  const [apOpen, setApOpen] = useState(false);
  const scan = useAction((iface: string) => api.post<{ networks: ScanNet[] }>("/api/system/network/wifi/scan", { iface }), {
    onDone: (r) => setScanRes(r.networks),
  });
  const apply = useAction((cfg: Config) => api.put<Pending>("/api/system/network/config", { config: cfg, timeout: 120 }), {
    onDone: (p) => setTrial(p),
  });
  const installAP = useAction(() => api.post("/api/system/components/wifiap/install"));

  useEffect(() => { if (wifi.data?.ap) setAp(wifi.data.ap); }, [wifi.data?.ap]);

  const openScan = (iface: string) => {
    setScanIface(iface);
    setScanRes(null);
    scan.mutate(iface);
  };

  const applyCfg = async (cfg: Config, text?: string) => {
    if (await confirm({ title: tr("Apply network configuration?"), text: text ?? tr("The change is applied on trial for 2 minutes, like any network change: if the NAS becomes unreachable, the previous configuration comes back."), confirm: tr("Apply on trial") })) {
      apply.mutate(cfg);
    }
  };

  // Save (or update) one network on a link: several profiles per link now.
  const connect = async () => {
    if (!target || !net.data) return;
    const cfg = structuredClone(net.data.config);
    const list = (cfg.wifi ?? []).filter((w) => !(w.name === target.iface && w.ssid === target.ssid));
    list.push({ name: target.iface, ssid: target.ssid, psk: target.security === "open" ? "" : psk, enabled: true });
    cfg.wifi = list;
    if (!cfg.interfaces.some((i) => i.name === target.iface)) {
      cfg.interfaces = [...cfg.interfaces, { name: target.iface, mode: "dhcp" as const }].sort((a, b) => a.name.localeCompare(b.name));
    }
    setTarget(null);
    setPsk("");
    await applyCfg(cfg, tr("The WiFi change is applied on trial for 2 minutes, like any network change: if the NAS becomes unreachable, the previous configuration comes back."));
  };

  const forget = async (iface: string, ssid: string) => {
    if (!net.data) return;
    if (!(await confirm({ title: tr("Forget this network"), text: tr("The saved credentials of {0} on {1} are removed; the link will not connect to it automatically anymore.", ssid, iface), danger: true }))) return;
    const cfg = structuredClone(net.data.config);
    cfg.wifi = (cfg.wifi ?? []).filter((w) => !(w.name === iface && w.ssid === ssid));
    await applyCfg(cfg);
  };

  const toggleNet = async (iface: string, ssid: string, enabled: boolean) => {
    if (!net.data) return;
    const cfg = structuredClone(net.data.config);
    cfg.wifi = (cfg.wifi ?? []).map((w) => (w.name === iface && w.ssid === ssid ? { ...w, enabled } : w));
    await applyCfg(cfg);
  };

  const saveAP = async () => {
    if (!net.data) return;
    const cfg = structuredClone(net.data.config);
    cfg.ap = ap.enabled ? ap : undefined;
    setApOpen(false);
    await applyCfg(cfg, tr("The access point is applied on trial for 2 minutes, like any network change: if the NAS becomes unreachable, the previous configuration comes back."));
  };

  const removeAP = async () => {
    if (!net.data) return;
    if (!(await confirm({ title: tr("Turn the access point off"), text: tr("The hotspot stops and its clients are disconnected."), danger: true }))) return;
    const cfg = structuredClone(net.data.config);
    cfg.ap = undefined;
    await applyCfg(cfg);
  };

  if (wifi.isLoading || net.isLoading) return <Spinner />;
  const data = wifi.data;
  const apActive = !!data?.ap?.enabled;
  const apPsk = ap.psk === "********" ? "" : ap.psk ?? "";
  return (
    <div className="mt-5 space-y-5">
      <ErrorBox error={wifi.error || net.error || scan.error || apply.error || installAP.error} />
      {data && !data.wpaInstalled && (
        <Notice tone="warn">{tr("WiFi needs the wpasupplicant and iw packages on the NAS (apt install wpasupplicant iw).")}</Notice>
      )}
      {data && data.ifaces.length === 0 && (
        <Card title={<span className="flex items-center gap-2"><Wifi size={16} /> {tr("Wireless links")}</span>}>
          <Notice>{tr("No wireless interface detected on this NAS.")}</Notice>
        </Card>
      )}
      {data?.ifaces.map((f) => (
        <Card key={f.name} title={<span className="flex items-center gap-2"><Wifi size={16} /> <span className="mono">{f.name}</span></span>}
          actions={<Button size="sm" icon={<ScanSearch size={14} />} loading={scan.isPending && scanIface === f.name} disabled={!data.iwInstalled} onClick={() => openScan(f.name)}>{tr("Scan for networks")}</Button>}>
          <div className="flex flex-wrap items-center gap-2 text-[13px]">
            {f.status.connected ? (
              <Badge tone="ok"><Wifi size={12} /> {tr("Connected to {0}", f.status.ssid || "")}</Badge>
            ) : (
              <Badge tone="neutral"><WifiOff size={12} /> {tr("Not connected")}</Badge>
            )}
            <Badge tone="neutral">{tr("State")}: {f.status.state}</Badge>
            {f.status.connected && f.status.signalDbm !== undefined && <Badge tone="neutral">{tr("Signal: {0} dBm", f.status.signalDbm)}</Badge>}
          </div>
          <div className="mt-3">
            <div className="mb-1.5 text-[12px] font-medium">{tr("Saved networks")}</div>
            {f.config.networks.length === 0 ? (
              <p className="text-[12.5px] text-muted">{tr("No saved network yet: scan and choose one.")}</p>
            ) : (
              <div className="divide-y divide-line rounded-lg bg-panel-2">
                {f.config.networks.map((n) => (
                  <div key={n.ssid} className="flex flex-wrap items-center gap-2 px-3 py-2 text-[12.5px]">
                    {n.pskSet && <Lock size={12} className="text-muted" />}
                    <span className="min-w-0 flex-1 truncate font-medium">{n.ssid}</span>
                    {n.security && n.security !== "auto" && <Badge tone="neutral">{n.security}</Badge>}
                    {!!n.priority && <Badge tone="neutral">{tr("Priority {0}", n.priority)}</Badge>}
                    <Switch checked={!!n.enabled} onChange={(v) => toggleNet(f.name, n.ssid, v)} label={tr("Connect")} />
                    <Button size="sm" variant="ghost" icon={<Trash2 size={13} />} onClick={() => forget(f.name, n.ssid)}>{tr("Forget")}</Button>
                  </div>
                ))}
              </div>
            )}
          </div>
        </Card>
      ))}

      {data && data.ifaces.length > 0 && (
        <Card title={<span className="flex items-center gap-2"><Radio size={16} /> {tr("WiFi access point (hotspot)")}</span>}
          actions={<>
            {apActive && (data.apProblem ? <Badge tone="danger" dot>{tr("Not running")}</Badge> : <Badge tone="ok" dot>{tr("Active on {0}", data.ap?.iface ?? "")}</Badge>)}
            {data.apInstalled ? (
              <>
                {apActive && <Button size="sm" variant="ghost" onClick={removeAP}>{tr("Turn off")}</Button>}
                <Button size="sm" variant="primary" onClick={() => setApOpen(true)}>{apActive ? tr("Edit") : tr("Set up")}</Button>
              </>
            ) : (
              <Button size="sm" loading={installAP.isPending} onClick={() => installAP.mutate()}>{tr("Install hostapd and dnsmasq")}</Button>
            )}
          </>}>
          <p className="text-[12.5px] text-muted">
            {apActive
              ? tr("The NAS is a hotspot named {0} on {1} (subnet {2}, DHCP and DNS included).", data.ap?.ssid ?? "", data.ap?.iface ?? "", "10.99.0.0/24")
              : tr("Turn this NAS into a WiFi hotspot for the objects around it, on its own subnet (10.99.0.0/24) with DHCP and DNS. Applied on trial like any network change.")}
          </p>
          {apActive && data.apProblem === "firewall" && <div className="mt-2"><Notice tone="warn">{tr("The hotspot is off: the rules that keep guests away from your network could not be set. Save it again; if this message stays, send the logs of the NAS (Help).")}</Notice></div>}
          {apActive && data.apProblem === "stopped" && <div className="mt-2"><Notice tone="warn">{tr("The hotspot is set up but not running: this Wi-Fi chip may not accept the chosen channel or security. Try channel 6 and WPA2 only.")}</Notice></div>}
          {data && !data.apInstalled && <Notice tone="warn">{tr("The access point needs hostapd and dnsmasq on the NAS: one click installs them (the WiFi access point component).")}</Notice>}
        </Card>
      )}

      <Modal open={scanIface !== null} onClose={() => setScanIface(null)} title={tr("Networks in range") + (scanIface ? ` (${scanIface})` : "")} wide>
        {scan.error && scanRes === null ? <div className="p-2 text-[13px] text-danger">{String((scan.error as Error).message || scan.error)}</div> : scan.isPending || scanRes === null ? <div className="p-2 text-[13px] text-muted">{tr("Scanning…")}</div> : (
          scanRes.length === 0 ? <div className="p-2 text-[13px] text-muted">{tr("No network found.")}</div> : (
            <div className="divide-y divide-line">
              {scanRes.map((n) => (
                <div key={n.bssid + n.ssid} className="flex flex-wrap items-center gap-2 px-2 py-2.5 text-[13px]">
                  {n.security !== "open" && <Lock size={13} className="text-muted" />}
                  <span className="min-w-0 flex-1 truncate font-medium">{n.ssid}</span>
                  <Badge tone="neutral">{tr("Signal: {0} dBm", n.signalDbm)}</Badge>
                  <Badge tone={secTone(n.security)}>{n.security === "open" ? tr("Open") : n.security}</Badge>
                  <Button size="sm" variant="primary" onClick={() => { setTarget({ iface: scanIface!, ssid: n.ssid, security: n.security }); setScanIface(null); setScanRes(null); }}>{tr("Connect")}</Button>
                </div>
              ))}
            </div>
          )
        )}
      </Modal>

      <Modal open={target !== null} onClose={() => { setTarget(null); setPsk(""); }} title={target ? tr("Connect to {0}", target.ssid) : ""}>
        {target && (
          <div className="space-y-4 p-1">
            <div className="text-[13px] text-muted">{target.iface} · <Badge tone={secTone(target.security)}>{target.security === "open" ? tr("Open") : target.security}</Badge></div>
            {target.security !== "open" && (
              <Field label={tr("WiFi password (WPA, 8 to 63 characters):")}>
                <Input type="password" autoComplete="off" value={psk} onChange={(e) => setPsk(e.target.value)} />
              </Field>
            )}
            <div className="flex justify-end gap-2">
              <Button variant="ghost" onClick={() => { setTarget(null); setPsk(""); }}>{tr("Cancel")}</Button>
              <Button variant="primary" disabled={target.security !== "open" && (psk.length < 8 || psk.length > 63)} loading={apply.isPending} onClick={connect}>{tr("Connect")}</Button>
            </div>
          </div>
        )}
      </Modal>

      <Modal open={apOpen} onClose={() => setApOpen(false)} title={tr("WiFi access point")} wide>
        <div className="space-y-4 p-1">
          <Switch checked={!!ap.enabled} onChange={(v) => setAp({ ...ap, enabled: v })} label={tr("The NAS is a WiFi hotspot")}
            hint={tr("On the chosen wireless link, with its own subnet (10.99.0.0/24), DHCP and DNS. Applied on trial like any network change.")} />
          <Field label={tr("Wireless link")}>
            <Select value={ap.iface ?? ""} onChange={(e) => setAp({ ...ap, iface: e.target.value })} className="w-56">
              <option value="">{tr("Choose…")}</option>
              {(data?.ifaces ?? []).map((f) => <option key={f.name} value={f.name}>{f.name}</option>)}
            </Select>
          </Field>
          <Field label={tr("Hotspot name (SSID)")}>
            <Input value={ap.ssid ?? ""} onChange={(e) => setAp({ ...ap, ssid: e.target.value })} className="w-72" placeholder="StrataOS" />
          </Field>
          <Field label={tr("Password (8 to 63 characters):")} hint={tr("A hotspot without a password is never offered.")}>
            <Input type="password" autoComplete="off" value={apPsk} onChange={(e) => setAp({ ...ap, psk: e.target.value })} className="w-72" />
          </Field>
          <div className="flex flex-wrap gap-4">
            <Field label={tr("Channel")}>
              <Select value={String(ap.channel ?? 0)} onChange={(e) => setAp({ ...ap, channel: parseInt(e.target.value) || 0 })} className="w-40">
                <option value="0">{tr("Automatic")}</option>
                {[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11].map((c) => <option key={c} value={c}>{c}</option>)}
                {[36, 40, 44, 48, 149, 153, 157, 161, 165].map((c) => <option key={c} value={c}>{c} (5 GHz)</option>)}
              </Select>
            </Field>
            <Field label={tr("Security")}>
              <Select value={ap.security ?? "wpa2+wpa3"} onChange={(e) => setAp({ ...ap, security: e.target.value })} className="w-56">
                {SEC_OPTIONS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
              </Select>
            </Field>
          </div>
          <Switch checked={!!ap.hidden} onChange={(v) => setAp({ ...ap, hidden: v })} label={tr("Hide the hotspot name")} />
          <Switch checked={!!ap.guest} onChange={(v) => setAp({ ...ap, guest: v })} label={tr("Guest network: Internet only")}
            hint={tr("Hotspot clients get the Internet (NAT) but cannot reach the local network nor the NAS, apart from DHCP and DNS.")} />
          <Switch checked={!!ap.portal} onChange={(v) => setAp({ ...ap, portal: v })} disabled={!ap.guest} label={tr("Captive portal")}
            hint={tr("Every name resolves to the NAS and clients are redirected to its web page, to sign in or just to be told they are on the guest network. Needs the guest network.")} />
          {ap.guest && ap.portal && <Notice tone="warn">{tr("With the captive portal, guests do not get the Internet: every address leads to the NAS. Leave it off to share your connection.")}</Notice>}
          <div className="flex justify-end gap-2">
            <Button variant="ghost" onClick={() => setApOpen(false)}>{tr("Cancel")}</Button>
            <Button variant="primary" loading={apply.isPending} disabled={!ap.enabled || !ap.iface || !ap.ssid || apPsk.length < 8 || apPsk.length > 63} onClick={saveAP}>{tr("Save and apply on trial")}</Button>
          </div>
        </div>
      </Modal>

      {trial && <TrialModal pending={trial} newURLs={[]} onClose={() => { setTrial(null); qc.invalidateQueries({ queryKey: ["network"] }); qc.invalidateQueries({ queryKey: ["network-wifi"] }); }} onConfirmed={() => { qc.invalidateQueries({ queryKey: ["network"] }); qc.invalidateQueries({ queryKey: ["network-wifi"] }); }} />}
    </div>
  );
}
