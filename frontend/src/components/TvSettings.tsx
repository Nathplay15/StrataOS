import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bluetooth, CloudSun, Gamepad2, Keyboard, Mouse, Power, Radio, Search, Trash2, TvMinimal } from "lucide-react";
import { api, q } from "../lib/api";
import { useAction } from "../lib/hooks";
import { tr } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { Badge, Button, Card, ErrorBox, Field, IconButton, Input, Notice, Select, Switch, useUI } from "./ui";

/** GET /api/system/hdmi: the HDMI menu and the TV around it. */
export interface HdmiInfo {
  enabled: boolean; display: { connector: string; mode: string } | null; installed: boolean; active: boolean; browser: boolean; account: string; remote: string[];
  cecStatus: { installed: boolean; devices: string[]; tv: boolean; listening: boolean; error: string };
  tools: boolean;
  bluetooth: { installed: boolean; adapter: boolean };
  cec: { keys: boolean; wake: boolean; standbyMinutes: number };
  saver: { clock: boolean; clock12: boolean; weather: boolean; qr: boolean; place: string; lat: number; lon: number; fahrenheit: boolean; weatherUrl: string };
}

export const useHdmiInfo = () => useQuery({ queryKey: ["hdmi-settings"], queryFn: () => api.get<HdmiInfo>("/api/system/hdmi") });

/** The component that brings cec-ctl and BlueZ, installed from here. */
function InstallTools({ text }: { text: string }) {
  const install = useAction(() => api.post("/api/system/components/tv/install"));
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-lg bg-panel-2 px-3 py-2">
      <p className="min-w-0 flex-1 text-[12.5px]">{text}</p>
      <Button size="sm" loading={install.isPending} onClick={() => install.mutate()}>{tr("Install")}</Button>
      <ErrorBox error={install.error} />
    </div>
  );
}

/** Settings → the TV's own remote and power, through HDMI-CEC. */
export function TvCecCard() {
  const info = useHdmiInfo();
  const [c, setC] = useState({ keys: true, wake: false, standbyMinutes: 0 });
  useEffect(() => { if (info.data) setC(info.data.cec); }, [info.data]);
  const save = useAction(() => api.put("/api/system/hdmi", { cec: c }), { success: tr("Settings saved") });
  const test = useAction((action: "wake" | "standby") => api.post("/api/system/hdmi/cec/test", { action }), { success: tr("Sent to the TV") });
  const d = info.data;
  const st = d?.cecStatus;
  const ready = !!st?.installed && !!st.devices.length;
  return (
    <Card id="settings-tv-cec" title={<span className="flex items-center gap-2"><Radio size={16} /> {tr("TV remote (HDMI-CEC)")}</span>} actions={
      <Button size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    }>
      <div className="space-y-4">
        <p className="text-[12.5px] text-muted">{tr("Most TVs let the remote they came with drive the device plugged into them (Anynet+, Bravia Sync, SimpLink, EasyLink…). The arrows, OK, Back and the play keys then drive the menu of the NAS.")}</p>
        {d && !st?.installed && <InstallTools text={tr("The HDMI-CEC tools are not installed (small download, with Bluetooth).")} />}
        {st?.installed && !st.devices.length && <Notice>{tr("This NAS has no HDMI-CEC connection: most PCs do not have one (a Raspberry Pi does; a USB adapter such as Pulse-Eight adds one). The phone remote and Bluetooth remotes work without it.")}</Notice>}
        {ready && (st.tv ? <Badge tone="ok" dot>{tr("TV found on the HDMI-CEC connection")}</Badge> : <Badge tone="warn">{tr("No TV answers: is it plugged in, with HDMI-CEC turned on in its settings?")}</Badge>)}
        {st?.error && <p className="text-[12px] text-muted">{st.error}</p>}
        <Switch checked={c.keys} onChange={(v) => setC({ ...c, keys: v })} label={tr("The TV remote drives the menu")} disabled={!ready} />
        <Switch checked={c.wake} onChange={(v) => setC({ ...c, wake: v })} disabled={!ready} label={tr("Switch the TV on when the menu starts or a video is sent to it")}
          hint={tr("Off by default: after a power cut, the NAS would switch the TV on by itself, even at night.")} />
        <Field label={tr("Put the TV in standby")} hint={tr("After the screen saver has been showing for this long. Never while music plays.")}>
          <Select className="w-56" value={String(c.standbyMinutes)} disabled={!ready} onChange={(e) => setC({ ...c, standbyMinutes: parseInt(e.target.value) || 0 })}>
            <option value="0">{tr("Never")}</option>
            {[10, 30, 60, 120].map((m) => <option key={m} value={m}>{tr("After {0} minutes", m)}</option>)}
          </Select>
        </Field>
        {ready && (
          <div className="flex flex-wrap gap-2">
            <Button size="sm" icon={<TvMinimal size={14} />} loading={test.isPending} onClick={() => test.mutate("wake")}>{tr("Switch the TV on")}</Button>
            <Button size="sm" icon={<Power size={14} />} loading={test.isPending} onClick={() => test.mutate("standby")}>{tr("Put the TV in standby")}</Button>
          </div>
        )}
        <ErrorBox error={info.error ?? save.error ?? test.error} />
      </div>
    </Card>
  );
}

type BtDevice = { mac: string; name: string; type: string; paired: boolean; trusted: boolean; connected: boolean };
type BtStatus = { installed: boolean; adapter: boolean; scanning: boolean; devices: BtDevice[]; pairing: { mac: string; state: string; pin?: string; error?: string } | null; error: string };

const btIcon = (type: string) => type === "gamepad" ? <Gamepad2 size={16} /> : type === "keyboard" ? <Keyboard size={16} /> : type === "mouse" ? <Mouse size={16} /> : type === "remote" ? <Radio size={16} /> : <Bluetooth size={16} />;
const btType = (type: string) => ({ gamepad: tr("Gamepad"), keyboard: tr("Keyboard"), mouse: tr("Mouse"), remote: tr("Remote control") } as Record<string, string>)[type] ?? tr("Device");

/** Settings → Accessories: Bluetooth remotes, gamepads and keyboards for the TV menu. */
export function TvAccessoriesCard() {
  const ui = useUILevel();
  const { confirm } = useUI();
  const qc = useQueryClient();
  const [watch, setWatch] = useState(false);
  const bt = useQuery({
    queryKey: ["hdmi-bluetooth"], queryFn: () => api.get<BtStatus>("/api/system/hdmi/bluetooth"),
    refetchInterval: (qq) => (watch || qq.state.data?.scanning || qq.state.data?.pairing?.state === "pairing" || qq.state.data?.pairing?.state === "pin" ? 2000 : false),
  });
  const scan = useAction(() => api.post("/api/system/hdmi/bluetooth/scan"), { onDone: () => { setWatch(true); qc.invalidateQueries({ queryKey: ["hdmi-bluetooth"] }); } });
  const pair = useAction((mac: string) => api.post("/api/system/hdmi/bluetooth/pair", { mac }), { onDone: () => { setWatch(true); qc.invalidateQueries({ queryKey: ["hdmi-bluetooth"] }); } });
  const forget = useAction((mac: string) => api.post("/api/system/hdmi/bluetooth/remove", { mac }), { success: tr("Device forgotten") });
  const d = bt.data;
  useEffect(() => { if (watch && d && !d.scanning && d.pairing?.state !== "pairing" && d.pairing?.state !== "pin") setWatch(false); }, [watch, d]);
  // Simple mode: no adapter, nothing to offer.
  if (d && !d.adapter && simpleMode(ui)) return null;
  const p = d?.pairing;
  return (
    <Card id="settings-tv-accessories" title={<span className="flex items-center gap-2"><Bluetooth size={16} /> {tr("Accessories")}</span>} actions={
      d?.installed && d.adapter && <Button size="sm" icon={<Search size={14} />} loading={scan.isPending || d.scanning} disabled={d.scanning} onClick={() => scan.mutate()}>{d.scanning ? tr("Searching…") : tr("Search")}</Button>
    }>
      <div className="space-y-3">
        <p className="text-[12.5px] text-muted">{tr("Bluetooth remotes, gamepads and keyboards drive the menu on the TV. Put the device in pairing mode (see its manual), press Search, then Pair.")}</p>
        {d && !d.installed && <InstallTools text={tr("Bluetooth is not installed (small download, with the HDMI-CEC tools).")} />}
        {d?.installed && !d.adapter && <Notice>{tr("This NAS has no Bluetooth adapter. A small USB Bluetooth adapter adds one.")}</Notice>}
        {p && (p.state === "pairing" || p.state === "pin") && (
          <Notice tone={p.state === "pin" ? "warn" : "info"}>
            {p.state === "pin"
              ? <span>{tr("On the keyboard, type this code, then press Enter:")} <span className="mono ml-1 text-[18px] font-semibold tracking-widest">{p.pin}</span></span>
              : tr("Pairing… keep the device close to the NAS.")}
          </Notice>
        )}
        {p?.state === "failed" && <Notice tone="warn">{tr("Pairing failed: put the device in pairing mode again, then retry.")} <span className="text-muted">{p.error}</span></Notice>}
        {p?.state === "connected" && <Notice>{tr("Paired and connected: the device now drives the menu.")}</Notice>}
        {d?.error && <p className="text-[12px] text-muted">{d.error}</p>}
        <div className="space-y-1.5">
          {(d?.devices ?? []).map((x) => (
            <div key={x.mac} className="flex flex-wrap items-center gap-2 rounded-lg bg-panel-2 px-3 py-2 text-[13px]">
              <span className="text-muted">{btIcon(x.type)}</span>
              <span className="font-medium">{x.name || x.mac}</span>
              <span className="text-[12px] text-muted">{btType(x.type)}</span>
              <div className="flex-1" />
              {x.connected ? <Badge tone="ok" dot>{tr("Connected")}</Badge> : x.paired ? <Badge>{tr("Paired")}</Badge> : null}
              {!x.paired && <Button size="sm" loading={pair.isPending && p?.mac === x.mac} disabled={p?.state === "pairing" || p?.state === "pin"} onClick={() => pair.mutate(x.mac)}>{tr("Pair")}</Button>}
              {x.paired && <IconButton title={tr("Forget")} onClick={async () => (await confirm({ title: tr("Forget {0}?", x.name || x.mac), text: tr("It no longer drives the menu until it is paired again."), danger: true })) && forget.mutate(x.mac)}><Trash2 size={15} /></IconButton>}
            </div>
          ))}
          {d?.adapter && d.installed && !d.devices.length && !d.scanning && <p className="text-[12.5px] text-muted">{tr("No device yet: put yours in pairing mode, then press Search.")}</p>}
        </div>
        <ErrorBox error={bt.error ?? scan.error ?? pair.error ?? forget.error} />
      </div>
    </Card>
  );
}

type Place = { name: string; region?: string; country?: string; lat: number; lon: number };

/** Settings → the extras of the TV screen saver: clock, weather, QR code of the phone remote. */
export function TvScreensaverCard() {
  const ui = useUILevel();
  const info = useHdmiInfo();
  const [sv, setSv] = useState<HdmiInfo["saver"] | null>(null);
  const [query, setQuery] = useState("");
  const [places, setPlaces] = useState<Place[] | null>(null);
  const [coords, setCoords] = useState(false);
  useEffect(() => { if (info.data) setSv(info.data.saver); }, [info.data]);
  const save = useAction(() => api.put("/api/system/hdmi", { saver: sv }), { success: tr("Settings saved") });
  const search = useAction(() => api.get<{ places: Place[] }>(`/api/system/hdmi/weather/search${q({ q: query })}`), { onDone: (r) => setPlaces(r.places) });
  if (!sv) return null;
  return (
    <Card id="settings-tv-saver" title={<span className="flex items-center gap-2"><CloudSun size={16} /> {tr("TV screen saver")}</span>} actions={
      <Button size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    }>
      <div className="space-y-4">
        <p className="text-[12.5px] text-muted">{tr("After 5 minutes without a key, the TV shows a slow wall of posters. It can also show:")}</p>
        <Switch checked={sv.clock} onChange={(v) => setSv({ ...sv, clock: v })} label={tr("The clock and the date")} />
        {sv.clock && <Switch checked={!!sv.clock12} onChange={(v) => setSv({ ...sv, clock12: v })} label={tr("12-hour clock (AM/PM)")} hint={tr("Also for the clock of the TV menu. Off: 24-hour clock.")} />}
        <Switch checked={sv.qr} onChange={(v) => setSv({ ...sv, qr: v })} label={tr("A QR code that opens the phone remote")}
          hint={tr("Scanned with a phone, it opens the remote page of the NAS; the phone signs in as usual (the code holds no password).")} />
        <Switch checked={sv.weather} onChange={(v) => setSv({ ...sv, weather: v })} label={tr("The weather")}
          hint={tr("From Open-Meteo, free, refreshed every 30 minutes at most. Hidden when the NAS is offline.")} />
        {sv.weather && (
          <div className="space-y-3 rounded-lg bg-panel-2 p-3">
            <div className="text-[12.5px]">{sv.place ? tr("Place: {0}", sv.place) : tr("Choose the place of the weather.")}</div>
            {!coords ? (
              <div className="flex flex-wrap items-end gap-2">
                <Field label={tr("City")} className="min-w-48 flex-1">
                  <Input value={query} onChange={(e) => setQuery(e.target.value)} onKeyDown={(e) => e.key === "Enter" && query.trim() && search.mutate()} placeholder={tr("e.g. Lyon")} />
                </Field>
                <Button icon={<Search size={14} />} loading={search.isPending} disabled={!query.trim()} onClick={() => search.mutate()}>{tr("Search")}</Button>
                <Button variant="ghost" onClick={() => setCoords(true)}>{tr("Enter coordinates")}</Button>
              </div>
            ) : (
              <div className="flex flex-wrap items-end gap-2">
                <Field label={tr("Latitude")}><Input className="w-32" type="number" step="0.0001" value={sv.lat || ""} onChange={(e) => setSv({ ...sv, lat: parseFloat(e.target.value) || 0, place: "" })} /></Field>
                <Field label={tr("Longitude")}><Input className="w-32" type="number" step="0.0001" value={sv.lon || ""} onChange={(e) => setSv({ ...sv, lon: parseFloat(e.target.value) || 0, place: "" })} /></Field>
                <Button variant="ghost" onClick={() => setCoords(false)}>{tr("Search a city")}</Button>
              </div>
            )}
            {places && (places.length ? (
              <div className="flex flex-wrap gap-2">
                {places.map((p) => (
                  <Button key={`${p.lat},${p.lon}`} size="sm" variant={sv.lat === p.lat && sv.lon === p.lon ? "primary" : "secondary"}
                    onClick={() => setSv({ ...sv, place: p.name, lat: p.lat, lon: p.lon })}>
                    {[p.name, p.region, p.country].filter(Boolean).join(", ")}
                  </Button>
                ))}
              </div>
            ) : <p className="text-[12.5px] text-muted">{tr("No city found with this name.")}</p>)}
            <Switch checked={sv.fahrenheit} onChange={(v) => setSv({ ...sv, fahrenheit: v })} label={tr("Temperatures in °F")} />
            {!simpleMode(ui) && (
              <Field label={tr("Weather service address (advanced)")} hint={tr("Empty: Open-Meteo. Or the address of your own Open-Meteo server, e.g. http://192.0.2.10:8080/v1/forecast")}>
                <Input className="mono" value={sv.weatherUrl} onChange={(e) => setSv({ ...sv, weatherUrl: e.target.value })} placeholder="https://api.open-meteo.com/v1/forecast" />
              </Field>
            )}
          </div>
        )}
        <ErrorBox error={info.error ?? save.error ?? search.error} />
      </div>
    </Card>
  );
}
