import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, Bluetooth, CheckCircle2, CloudSun, Gamepad2, Hourglass, Keyboard, LayoutGrid, Lock, Mouse, Plus, Power, Radio, Search, ShieldCheck, Trash2, TvMinimal, Users, XCircle } from "lucide-react";
import { api, q } from "../lib/api";
import { useAction } from "../lib/hooks";
import { srv, tr, trn } from "../lib/i18n";
import { experimentalOn, simpleMode, useUILevel } from "../lib/uilevel";
import { ExperimentalBadge } from "./Experimental";
import { Badge, Button, Card, Checkbox, ErrorBox, Field, IconButton, Input, Modal, Notice, Select, Switch, useUI } from "./ui";
import { AppTile, appNotes, groupLabel, tvGroups, type TvApp } from "../pages/tv/TvApps";
import { cx, dateTime } from "../lib/format";
import { avatarColors, TvAvatar } from "../pages/tv/TvProfiles";

/** GET /api/system/hdmi: the HDMI menu and the TV around it. */
export interface HdmiInfo {
  enabled: boolean; display: { connector: string; mode: string } | null; installed: boolean; active: boolean; browser: boolean; xorg: boolean; account: string; remote: string[];
  cecStatus: { installed: boolean; devices: string[]; tv: boolean; listening: boolean; error: string };
  tools: boolean;
  bluetooth: { installed: boolean; adapter: boolean };
  cec: { keys: boolean; wake: boolean; standbyMinutes: number };
  saver: { clock: boolean; clock12: boolean; weather: boolean; qr: boolean; place: string; lat: number; lon: number; fahrenheit: boolean; weatherUrl: string };
  resolution: string; pairFromTv: boolean; remoteKeys: boolean;
}

export const useHdmiInfo = () => useQuery({ queryKey: ["hdmi-settings"], queryFn: () => api.get<HdmiInfo>("/api/system/hdmi") });

/** The component that brings cec-ctl and BlueZ (or another one), installed from here. */
export function InstallTools({ text, component = "tv" }: { text: string; component?: string }) {
  const install = useAction(() => api.post(`/api/system/components/${component}/install`));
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
        <TvAccessoryOptions />
        <ErrorBox error={bt.error ?? scan.error ?? pair.error ?? forget.error} />
      </div>
    </Card>
  );
}

/** Pairing from the TV and the remotes read by the NAS (0.21). */
function TvAccessoryOptions() {
  const ui = useUILevel();
  const info = useHdmiInfo();
  const qc = useQueryClient();
  const save = useAction((v: { pairFromTv?: boolean; remoteKeys?: boolean }) => api.put("/api/system/hdmi", v), { success: tr("Settings saved"), onDone: () => qc.invalidateQueries({ queryKey: ["hdmi-settings"] }) });
  const d = info.data;
  if (!d) return null;
  return (
    <div className="space-y-3 border-t border-line pt-3">
      <Switch checked={d.pairFromTv} onChange={(v) => save.mutate({ pairFromTv: v })} label={tr("Pair from the TV too")}
        hint={tr("On the TV, \"Remotes and gamepads\" searches and pairs with the remote alone. Turn off to pair from here only.")} />
      {!simpleMode(ui) && (
        <Switch checked={d.remoteKeys} onChange={(v) => save.mutate({ remoteKeys: v })} label={tr("The NAS reads the remotes itself")}
          hint={tr("Infrared, USB and Bluetooth remotes are read by the NAS with one key map: OK, Back, Home and the digits work on every remote, and their power key never switches the NAS off. Turn off only if a remote behaves strangely.")} />
      )}
      <ErrorBox error={save.error} />
    </div>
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

type WaydroidCheck = { id: string; ok: boolean; hardware: boolean; detail?: string };
/** GET /api/system/hdmi/apps: the apps row of the TV and what it needs. */
interface TvAppsAdmin {
  row: TvApp[]; catalog: TvApp[];
  widevine: { installed: boolean; version: string; method: string }; arch: string;
  kodi: boolean; xdotool: boolean; browser: string; native: Record<string, boolean>;
  updates: {
    auto: boolean; version: number; source: string; updated?: string; checked?: string; error: string; apps: number;
    widevine: { checked?: string; latest: string; updated?: string; error: string };
  };
  components: {
    checked?: string; error: string; auto: boolean;
    updates: { component: string; name: string; installed: string; candidate: string }[];
  };
  android: { enabled: boolean; checks: WaydroidCheck[]; ready: boolean; hardware: boolean; refusal: string; apps: { name: string; package: string }[] };
}
type RowEntry = { id: string; hidden: string[]; server: string };

const checkLabel = (c: WaydroidCheck) => ({
  arch: tr("64-bit processor ({0})", c.detail ?? ""),
  memory: tr("3 GB of memory or more ({0} GB here)", c.detail ?? ""),
  binder: tr("Kernel support for Android (binder)"),
  waydroid: tr("Waydroid installed"),
  compositor: tr("TV display for Android (cage, seatd)"),
  image: tr("Android image downloaded (without Google apps)"),
  gpu: tr("Graphics acceleration (without it Android is slow)"),
} as Record<string, string>)[c.id] ?? c.id;

/** Settings → Apps on the TV: the apps row of the TV home screen, per
 * account, protected video (Widevine), Kodi and Android (experimental). */
export function TvAppsCard() {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const info = useQuery({ queryKey: ["hdmi-apps"], queryFn: () => api.get<TvAppsAdmin>("/api/system/hdmi/apps") });
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<{ username: string; role: string }[]>("/api/users"), staleTime: 60000 });
  const [row, setRow] = useState<RowEntry[] | null>(null);
  const [add, setAdd] = useState("");
  const [apk, setApk] = useState("");
  useEffect(() => { if (info.data) setRow(info.data.row.map((a) => ({ id: a.id, hidden: a.hidden ?? [], server: a.server ?? "" }))); }, [info.data]);
  const done = () => qc.invalidateQueries({ queryKey: ["hdmi-apps"] });
  const save = useAction(() => api.put("/api/system/hdmi/apps", { row }), { success: tr("Settings saved"), onDone: done });
  const android = useAction((on: boolean) => api.put("/api/system/hdmi/apps", { android: on }), { onDone: done });
  const widevine = useAction(() => api.post("/api/system/hdmi/widevine/install"), { onDone: done });
  const unWidevine = useAction(() => api.del("/api/system/hdmi/widevine"), { success: tr("Protected video removed"), onDone: done });
  const queue = useAction(() => api.post("/api/system/hdmi/android/apk", { path: apk }), { success: tr("The app will be installed the next time Android starts on the TV"), onDone: () => setApk("") });
  const auto = useAction((on: boolean) => api.put("/api/system/hdmi/apps", { autoUpdate: on }), { onDone: done });
  const compCheck = useAction(() => api.post("/api/system/hdmi/components/check"), { onDone: done });
  const compUpdate = useAction(() => api.post("/api/system/hdmi/components/update", {}), { success: tr("The TV components are being updated (see the task)"), onDone: done });
  const autoComp = useAction((on: boolean) => api.put("/api/system/hdmi/apps", { autoComponents: on }), { onDone: done });
  const check = useAction(() => api.post<{ updated: boolean; added: number; error: string; apps: number }>("/api/tv/apps/check"), {
    success: (r) => r.error ? srv(r.error) : r.updated ? trn(r.added, "The list of apps was updated: {0} new app.", "The list of apps was updated: {0} new apps.", r.added) : tr("The list of apps is up to date ({0} apps).", r.apps),
    onDone: done,
  });
  const wvCheck = useAction(() => api.post("/api/system/hdmi/widevine/check"), { onDone: done });
  const ui = useUILevel();
  const d = info.data;
  if (!d || !row) return <Card id="settings-tv-apps" title={<span className="flex items-center gap-2"><LayoutGrid size={16} /> {tr("Apps on the TV")}</span>}><ErrorBox error={info.error} /></Card>;
  const all = [...d.catalog, ...d.row.filter((a) => !d.catalog.some((c) => c.id === a.id))];
  const app = (id: string) => all.find((a) => a.id === id);
  const move = (i: number, j: number) => { const r = [...row]; [r[i], r[j]] = [r[j], r[i]]; setRow(r); };
  const set = (i: number, e: Partial<RowEntry>) => setRow(row.map((x, k) => (k === i ? { ...x, ...e } : x)));
  const addable = all.filter((a) => !row.some((r) => r.id === a.id) && (a.kind !== "android" || d.android.enabled));
  const nativeWanted = [...new Set(row.map((r) => app(r.id)).filter((a): a is TvApp => !!a && a.kind === "native" && a.missing === "install").map((a) => a.component))];
  const wv = d.widevine;
  return (
    <Card id="settings-tv-apps" title={<span className="flex items-center gap-2"><LayoutGrid size={16} /> {tr("Apps on the TV")}</span>} actions={
      <Button size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    }>
      <div className="space-y-5">
        <p className="text-[12.5px] text-muted">{tr("The TV home screen shows these apps under the films, photos and music of the NAS, in this order. Each service opens full screen and keeps its sign-in; Home on the remote (or Back held down) comes back to the menu. The TV can also add and remove apps itself (Add apps).")}</p>
        <div className="space-y-2">
          {row.map((e, i) => {
            const a = app(e.id);
            if (!a) return null;
            return (
              <div key={e.id} className="rounded-lg bg-panel-2 px-3 py-2.5">
                <div className="flex flex-wrap items-center gap-3">
                  <AppTile app={a} small />
                  <div className="min-w-0 flex-1">
                    <div className="text-[13px] font-medium" title={appNotes(a).join(" ")}>{a.name}</div>
                    <div className="flex flex-wrap gap-1.5 text-[11.5px] text-muted">
                      {a.local && <Badge tone="ok">{tr("On this NAS")}</Badge>}
                      {a.drm && (wv.installed ? <Badge>{tr("Protected video, 720p at most")}</Badge> : <Badge tone="warn">{tr("Needs protected video")}</Badge>)}
                      {(a.missing === "install" || a.missing === "flatpak") && <Badge tone="warn">{tr("Not installed")}</Badge>}
                      {a.proprietary && <Badge tone="warn">{tr("Proprietary")}</Badge>}
                      {a.removed && <Badge tone="warn">{tr("No longer in the catalog")}</Badge>}
                      {a.notes?.includes("linux") && <Badge tone="warn">{tr("May refuse Linux")}</Badge>}
                      {a.gamepad && <Badge>{tr("Gamepad")}</Badge>}
                      {a.countries.length > 0 && <span>{a.countries.join(", ")}</span>}
                    </div>
                  </div>
                  <IconButton title={tr("Move up")} disabled={i === 0} onClick={() => move(i, i - 1)}><ArrowUp size={15} /></IconButton>
                  <IconButton title={tr("Move down")} disabled={i === row.length - 1} onClick={() => move(i, i + 1)}><ArrowDown size={15} /></IconButton>
                  <IconButton title={tr("Remove from the row")} onClick={() => setRow(row.filter((_, k) => k !== i))}><Trash2 size={15} /></IconButton>
                </div>
                {a.kind === "server" && !a.local && (
                  <Field label={tr("Server address")} className="mt-2" hint={e.id === "plex" ? tr("Empty: Plex's own web app, which finds your servers once signed in.") : tr("The NAS does not run this server: enter its address once.")}>
                    <Input className="mono max-w-80" value={e.server} placeholder="http://192.0.2.20:8096" onChange={(ev) => set(i, { server: ev.target.value })} />
                  </Field>
                )}
                {(users.data ?? []).length > 1 && (
                  <div className="mt-2 flex flex-wrap items-center gap-3 text-[12px]">
                    <span className="text-muted">{tr("Shown for")}</span>
                    {(users.data ?? []).map((u) => (
                      <label key={u.username} className="flex items-center gap-1.5">
                        <input type="checkbox" checked={!e.hidden.includes(u.username)}
                          onChange={(ev) => set(i, { hidden: ev.target.checked ? e.hidden.filter((x) => x !== u.username) : [...e.hidden, u.username] })} />
                        {u.username}
                      </label>
                    ))}
                  </div>
                )}
              </div>
            );
          })}
          {!row.length && <p className="text-[12.5px] text-muted">{tr("No app on the TV home screen.")}</p>}
        </div>
        <div className="flex flex-wrap items-end gap-2">
          <Field label={tr("Add an app")}>
            <Select className="w-64" value={add} onChange={(e) => setAdd(e.target.value)}>
              <option value="">{tr("Choose…")}</option>
              {tvGroups.map((g) => {
                const list = addable.filter((a) => a.group === g && !a.other);
                return list.length ? <optgroup key={g} label={groupLabel(g)}>{list.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</optgroup> : null;
              })}
              {addable.some((a) => a.other) && <optgroup label={tr("Other countries")}>{addable.filter((a) => a.other).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</optgroup>}
            </Select>
          </Field>
          <Button icon={<Plus size={14} />} disabled={!add} onClick={() => { setRow([...row, { id: add, hidden: [], server: "" }]); setAdd(""); }}>{tr("Add")}</Button>
        </div>
        <p className="text-[12px] text-muted">{tr("The TV shows the apps of the account chosen for it (HDMI output). Unticking an account hides the app when the TV shows that account's library.")}</p>
        {nativeWanted.map((c) => <InstallTools key={c} component={c} text={c === "kodi" ? tr("Kodi is not installed yet (about 100 MB from Debian).") : tr("RetroArch is not installed yet (about 60 MB from Debian, with free emulators for old consoles; the games are your own files).")} />)}

        <div className="space-y-2 rounded-lg border border-line p-3">
          <Switch checked={d.updates.auto} disabled={auto.isPending} onChange={(v) => auto.mutate(v)} label={tr("Update the app list automatically")}
            hint={tr("Every day, the NAS fetches the newest list of apps from the StrataOS website, signed by StrataOS and checked before use; new services appear in the TV's store without waiting for a StrataOS update.")} />
          <div className="flex flex-wrap items-center gap-2 text-[12.5px]">
            <span className="text-muted">{d.updates.source === "downloaded"
              ? tr("{0} apps, list updated on {1}", d.updates.apps, dateTime(d.updates.updated))
              : tr("{0} apps, list of this StrataOS version", d.updates.apps)}</span>
            {d.updates.checked && <span className="text-muted">· {tr("last check {0}", dateTime(d.updates.checked))}</span>}
            <div className="flex-1" />
            <Button size="sm" loading={check.isPending} onClick={() => check.mutate()}>{tr("Check for new apps")}</Button>
          </div>
          {d.updates.error && <Notice tone="warn">{srv(d.updates.error)}</Notice>}
          <p className="text-[12px] text-muted">{tr("The apps stay up to date by themselves: web services are always their latest version; media servers installed from the NAS Store update with the Store.")}</p>
          <div className="mt-2 space-y-2 border-t border-line pt-2">
            <div className="flex flex-wrap items-center gap-2 text-[12.5px]">
              <span className="text-muted">{tr("TV components (Kodi, RetroArch, Android):")}</span>
              {(d.components.updates ?? []).length === 0
                ? <span className="text-muted">{tr("up to date")}</span>
                : d.components.updates.map((u) => (
                  <Badge key={u.name} tone="warn">{u.component === "android" ? "Android" : u.component === "kodi" ? "Kodi" : "RetroArch"} {tr("{0} → {1}", u.installed, u.candidate)}</Badge>
                ))}
              {d.components.checked && <span className="text-muted">· {tr("last check {0}", dateTime(d.components.checked))}</span>}
              <div className="flex-1" />
              <Button size="sm" variant="ghost" loading={compCheck.isPending} onClick={() => compCheck.mutate()}>{tr("Check now")}</Button>
              {(d.components.updates ?? []).length > 0 && <Button size="sm" loading={compUpdate.isPending} onClick={() => compUpdate.mutate()}>{tr("Update now")}</Button>}
            </div>
            {d.components.error && <Notice tone="warn">{srv(d.components.error)}</Notice>}
            <Switch checked={d.components.auto} disabled={autoComp.isPending} onChange={(v) => autoComp.mutate(v)}
              label={tr("Update the TV components automatically")}
              hint={tr("Every day the NAS asks APT for newer packages of Kodi, RetroArch and Android (the Debian packages of the TV apps) and installs them by itself; they are also updated with the system updates (Updates page).")} />
          </div>
        </div>
        {!d.xdotool && <InstallTools text={tr("The TV remote drives the apps once the TV remote and accessories component is installed (small download).")} />}

        <div className="space-y-2 rounded-lg border border-line p-3">
          <div className="flex flex-wrap items-center gap-2">
            <ShieldCheck size={16} />
            <span className="text-[13px] font-medium">{tr("Protected video (Widevine)")}</span>
            {wv.installed ? <Badge tone="ok" dot>{tr("On, version {0}", wv.version)}</Badge> : <Badge>{tr("Off")}</Badge>}
            <div className="flex-1" />
            {wv.method && !wv.installed && <Button size="sm" loading={widevine.isPending} onClick={() => widevine.mutate()}>{tr("Turn on protected video")}</Button>}
            {wv.installed && <Button size="sm" variant="ghost" className="text-danger" loading={unWidevine.isPending}
              onClick={async () => (await confirm({ title: tr("Remove protected video?"), text: tr("Netflix, Prime Video, Disney+ and similar services will no longer play on the TV."), danger: true })) && unWidevine.mutate()}>{tr("Remove")}</Button>}
          </div>
          <p className="text-[12.5px] text-muted">{tr("Netflix, Prime Video, Disney+, Crunchyroll and France.tv only play protected video. It needs Google's Widevine module, which StrataOS does not include: turning it on downloads it from Google onto the NAS. Honest limit: in a browser on Linux, these services play at 720p at most (sometimes less), never in 4K.")}</p>
          {!wv.method && <Notice tone="warn">{tr("Google offers no Widevine for this NAS ({0}): protected services cannot play on its TV. YouTube, Twitch, Arte and the media servers work.", d.arch)}</Notice>}
          {wv.method === "apt" && !wv.installed && <p className="text-[12px] text-muted">{tr("On this Raspberry Pi, the module comes from the Raspberry Pi archive (libwidevinecdm0).")}</p>}
          {d.browser === "firefox" && <p className="text-[12px] text-muted">{tr("Firefox downloads its own copy from Google the first time a service asks for it.")}</p>}
          {wv.installed && wv.method === "google" && (
            <div className="flex flex-wrap items-center gap-2 text-[12px] text-muted">
              <span>{tr("Checked every week: a newer version from Google replaces it by itself, checked like the first download.")}</span>
              {d.updates.widevine.checked && <span>{tr("Last check {0}.", dateTime(d.updates.widevine.checked))}</span>}
              <Button size="sm" variant="ghost" loading={wvCheck.isPending} onClick={() => wvCheck.mutate()}>{tr("Check now")}</Button>
            </div>
          )}
          {wv.installed && wv.method === "apt" && <p className="text-[12px] text-muted">{tr("Updated with the system updates (libwidevinecdm0).")}</p>}
          {d.updates.widevine.error && wv.installed && <Notice tone="warn">{srv(d.updates.widevine.error)}</Notice>}
        </div>

        {(experimentalOn(ui) || d.android.enabled) && <div className="space-y-3 rounded-lg border border-line p-3">
          <Switch checked={d.android.enabled} disabled={android.isPending} onChange={(v) => android.mutate(v)} label={<span className="inline-flex flex-wrap items-center gap-2">{tr("Android apps")} <ExperimentalBadge /></span>}
            hint={tr("Android (LineageOS, without Google apps) in Waydroid, with F-Droid and APK files of the NAS. It only runs while an Android app is on the TV. Netflix, Prime Video, Disney+ and similar usually refuse to run there (uncertified device): use their web apps above instead.")} />
          {d.android.enabled && (
            <>
              <div className="space-y-1">
                {d.android.checks.map((c) => (
                  <div key={c.id} className="flex items-center gap-2 text-[12.5px]">
                    {c.ok ? <CheckCircle2 size={14} className="text-ok" /> : <XCircle size={14} className={c.id === "gpu" ? "text-muted" : "text-danger"} />}
                    {checkLabel(c)}
                  </div>
                ))}
              </div>
              {d.android.refusal && <Notice tone="warn">{srv(d.android.refusal)}</Notice>}
              {d.android.hardware && !d.android.ready && <InstallTools component="android" text={tr("Installs Waydroid and downloads Android without Google apps (about 1 GB).")} />}
              {d.android.ready && (
                <div className="flex flex-wrap items-end gap-2">
                  <Field label={tr("Install an APK file of the NAS")} hint={tr("Installed the next time Android starts on the TV, then shown in the list of apps to add.")}>
                    <Input className="mono w-80" value={apk} placeholder="/srv/strata/main/Downloads/app.apk" onChange={(e) => setApk(e.target.value)} />
                  </Field>
                  <Button loading={queue.isPending} disabled={!apk.trim()} onClick={() => queue.mutate()}>{tr("Install")}</Button>
                </div>
              )}
              <p className="text-[12px] text-muted">{tr("F-Droid updates its apps by itself (turned on at Android's first start). An APK file added from a NAS folder is installed again when a newer version of the same app is put in that folder.")}</p>
            </>
          )}
        </div>}
        <ErrorBox error={info.error ?? save.error ?? android.error ?? widevine.error ?? unWidevine.error ?? queue.error ?? auto.error ?? check.error ?? wvCheck.error} />
      </div>
    </Card>
  );
}

/** GET /api/system/hdmi/profiles: the family profiles of the TV. */
interface TvProfileAdmin {
  id: string; name: string; avatar: string; color: string; kids: boolean; pin: boolean; minutesLeft: number; timeUp: boolean;
  maxAge: number; allApps: boolean; apps: string[]; dailyMinutes: number; usedMinutes: number;
}
interface TvProfilesAdmin { profiles: TvProfileAdmin[]; active: string; avatars: string[]; colors: string[] }
type ProfileDraft = { id?: string; name: string; avatar: string; color: string; kids: boolean; maxAge: number; pin: string; hadPin: boolean; removePin: boolean; allApps: boolean; apps: string[]; dailyMinutes: number };

const kidsAges = [0, 6, 10, 12, 14, 16];
const ageLabel = (a: number) => (a === 0 ? tr("All audiences only") : tr("Up to {0} years", a));
const limitLabel = (m: number) => (m === 0 ? tr("No limit") : m % 60 === 0 ? trn(m / 60, "{0} hour a day", "{0} hours a day", m / 60) : m > 60 ? tr("{0} h {1} min a day", Math.floor(m / 60), m % 60) : tr("{0} minutes a day", m));

/** Settings → Family profiles on the TV: who watches, with their own apps,
 * "continue watching", age limits, PIN and screen time. */
export function TvProfilesCard() {
  const { confirm } = useUI();
  const qc = useQueryClient();
  const info = useQuery({ queryKey: ["hdmi-profiles"], queryFn: () => api.get<TvProfilesAdmin>("/api/system/hdmi/profiles") });
  const apps = useQuery({ queryKey: ["hdmi-apps"], queryFn: () => api.get<TvAppsAdmin>("/api/system/hdmi/apps") });
  const [draft, setDraft] = useState<ProfileDraft | null>(null);
  const [more, setMore] = useState("");
  const done = () => qc.invalidateQueries({ queryKey: ["hdmi-profiles"] });
  const save = useAction(() => {
    const d = draft!;
    const body = { name: d.name, avatar: d.avatar, color: d.color, kids: d.kids, maxAge: d.maxAge, allApps: d.allApps, apps: d.apps, dailyMinutes: d.dailyMinutes,
      pin: d.kids || d.removePin ? "" : d.pin ? d.pin : d.hadPin ? undefined : "" };
    return d.id ? api.put(`/api/system/hdmi/profiles/${d.id}`, body) : api.post("/api/system/hdmi/profiles", body);
  }, { success: tr("Profile saved"), onDone: () => { setDraft(null); done(); } });
  const del = useAction((id: string) => api.del(`/api/system/hdmi/profiles/${id}`), { success: tr("Profile deleted"), onDone: done });
  const reset = useAction((id: string) => api.post(`/api/system/hdmi/profiles/${id}/reset-time`), { success: tr("Screen time given back for today"), onDone: done });
  const d = info.data;
  const row = apps.data?.row ?? [];
  const catalog = apps.data?.catalog ?? [];
  const appName = (id: string) => catalog.find((a) => a.id === id)?.name ?? row.find((a) => a.id === id)?.name ?? id;
  const open = (p?: TvProfileAdmin) => setDraft(p
    ? { id: p.id, name: p.name, avatar: p.avatar, color: p.color, kids: p.kids, maxAge: p.maxAge, pin: "", hadPin: p.pin, removePin: false, allApps: p.allApps, apps: p.apps, dailyMinutes: p.dailyMinutes }
    : { name: "", avatar: d?.avatars[(d.profiles.length * 3) % d.avatars.length] ?? "cat", color: d?.colors[d.profiles.length % d.colors.length] ?? "blue", kids: false, maxAge: 10, pin: "", hadPin: false, removePin: false, allApps: true, apps: [], dailyMinutes: 0 });
  const set = (x: Partial<ProfileDraft>) => setDraft(draft && { ...draft, ...x });
  const pinBad = !!draft && !draft.kids && draft.pin !== "" && !/^[0-9]{4}$/.test(draft.pin);
  // The apps offered: those of the TV row, then those already chosen, then YouTube Kids.
  const offered = draft ? [...new Set([...row.map((a) => a.id), ...draft.apps, ...(draft.kids ? ["youtubekids"] : [])])].filter((id) => catalog.some((a) => a.id === id) || row.some((a) => a.id === id))
    // A kids profile: only the apps from Flathub marked for children.
    .filter((id) => !draft.kids || !id.startsWith("flatpak:") || !!catalog.find((a) => a.id === id)?.kids) : [];
  return (
    <Card id="settings-tv-profiles" title={<span className="flex items-center gap-2"><Users size={16} /> {tr("Family profiles on the TV")}</span>} actions={
      <Button size="sm" icon={<Plus size={14} />} disabled={!d} onClick={() => open()}>{tr("Add a profile")}</Button>
    }>
      <div className="space-y-3">
        <p className="text-[12.5px] text-muted">{tr("One profile per person: the TV asks \"Who is watching?\" and each one finds their own apps and their own \"Continue watching\". A kids profile only shows the films and series for its age and the apps you chose. Without any profile, the TV works as before.")}</p>
        {(d?.profiles ?? []).map((p) => (
          <div key={p.id} className="flex flex-wrap items-center gap-3 rounded-lg bg-panel-2 px-3 py-2.5">
            <TvAvatar avatar={p.avatar} color={p.color} size={40} />
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-2 text-[13px] font-medium">{p.name}{p.id === d?.active && <Badge tone="ok" dot>{tr("On the TV now")}</Badge>}</div>
              <div className="mt-0.5 flex flex-wrap gap-1.5 text-[11.5px] text-muted">
                {p.kids ? <Badge tone="accent">{tr("Kids")} · {ageLabel(p.maxAge)}</Badge> : <Badge>{tr("Adult")}</Badge>}
                {p.pin && <Badge><Lock size={11} className="mr-1 inline" />{tr("PIN")}</Badge>}
                <span>{p.allApps ? tr("All the apps of the TV") : p.apps.length ? p.apps.map(appName).join(", ") : tr("No app")}</span>
                {p.dailyMinutes > 0 && <span>· {limitLabel(p.dailyMinutes)} · {p.timeUp ? tr("used up today") : tr("{0} min used today", p.usedMinutes)}</span>}
              </div>
            </div>
            {p.dailyMinutes > 0 && p.usedMinutes > 0 && <Button size="sm" variant="ghost" icon={<Hourglass size={14} />} loading={reset.isPending} onClick={() => reset.mutate(p.id)}>{tr("Give the time back")}</Button>}
            <Button size="sm" variant="ghost" onClick={() => open(p)}>{tr("Edit")}</Button>
            <IconButton title={tr("Delete")} onClick={async () => (await confirm({ title: tr("Delete the profile {0}?", p.name), text: tr("Its \"Continue watching\" is forgotten. The films and the apps stay."), danger: true, confirm: tr("Delete") })) && del.mutate(p.id)}><Trash2 size={15} /></IconButton>
          </div>
        ))}
        {d && !d.profiles.length && <p className="text-[12.5px] text-muted">{tr("No profile yet: the TV shows the library of its account to everyone.")}</p>}
        <ErrorBox error={info.error ?? del.error ?? reset.error} />
      </div>
      <Modal open={!!draft} onClose={() => setDraft(null)} title={draft?.id ? tr("Edit the profile") : tr("New profile")} footer={<>
        <Button variant="ghost" onClick={() => setDraft(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" loading={save.isPending} disabled={!draft?.name.trim() || pinBad} onClick={() => save.mutate()}>{tr("Save")}</Button>
      </>}>
        {draft && d && (
          <div className="space-y-4">
            <div className="flex items-center gap-4">
              <TvAvatar avatar={draft.avatar} color={draft.color} size={64} />
              <Field label={tr("Name")} className="flex-1"><Input value={draft.name} maxLength={32} onChange={(e) => set({ name: e.target.value })} placeholder={tr("e.g. Léa")} /></Field>
            </div>
            <Field label={tr("Picture")}>
              <div className="flex flex-wrap gap-1.5">
                {d.avatars.map((a) => (
                  <button key={a} type="button" aria-label={a} onClick={() => set({ avatar: a })} className={cx("rounded-full p-0.5", draft.avatar === a && "ring-2 ring-accent")}>
                    <TvAvatar avatar={a} color={draft.color} size={34} />
                  </button>
                ))}
              </div>
              <div className="mt-2 flex flex-wrap gap-1.5">
                {d.colors.map((c) => (
                  <button key={c} type="button" aria-label={c} onClick={() => set({ color: c })} style={{ background: avatarColors[c] }}
                    className={cx("h-7 w-7 rounded-full", draft.color === c && "ring-2 ring-accent ring-offset-2 ring-offset-[var(--panel)]")} />
                ))}
              </div>
            </Field>
            <Switch checked={draft.kids} onChange={(v) => set({ kids: v, allApps: v ? false : draft.allApps, apps: v && !draft.apps.length ? ["youtubekids"] : draft.apps })} label={tr("Kids profile")}
              hint={tr("Only the films and series certified for this age (the ones without a certification are hidden), only the apps ticked below, no app store.")} />
            {draft.kids && (
              <Field label={tr("Films and series")}>
                <Select className="w-64" value={String(draft.maxAge)} onChange={(e) => set({ maxAge: parseInt(e.target.value) || 0 })}>
                  {kidsAges.map((a) => <option key={a} value={a}>{ageLabel(a)}</option>)}
                </Select>
              </Field>
            )}
            {!draft.kids && (
              <Field label={tr("PIN (optional)")} hint={draft.hadPin && !draft.removePin ? tr("A PIN is set. Type a new one to change it.") : tr("4 digits asked on the TV before this profile opens, so children cannot open it.")}>
                <div className="flex flex-wrap items-center gap-3">
                  <Input className="mono w-32" inputMode="numeric" autoComplete="off" maxLength={4} value={draft.pin} disabled={draft.removePin} onChange={(e) => set({ pin: e.target.value.replace(/\D/g, "") })} placeholder="••••" />
                  {draft.hadPin && <Checkbox checked={draft.removePin} onChange={(v) => set({ removePin: v, pin: "" })} label={tr("Remove the PIN")} />}
                </div>
                {pinBad && <p className="mt-1 text-[12px] text-danger">{tr("The PIN must have 4 digits.")}</p>}
              </Field>
            )}
            <Field label={tr("Apps")}>
              {!draft.kids && <Switch checked={draft.allApps} onChange={(v) => set({ allApps: v, apps: v ? [] : row.map((a) => a.id) })} label={tr("All the apps of the TV")} hint={tr("Off: this profile has its own apps row (it can also change it from the TV).")} />}
              {!draft.allApps && (
                <div className="mt-2 space-y-2">
                  <div className="flex flex-wrap gap-x-4 gap-y-2">
                    {offered.map((id) => <Checkbox key={id} checked={draft.apps.includes(id)} onChange={(v) => set({ apps: v ? [...draft.apps, id] : draft.apps.filter((x) => x !== id) })} label={appName(id)} />)}
                  </div>
                  <div className="flex flex-wrap items-end gap-2">
                    <Select className="w-64" value={more} onChange={(e) => setMore(e.target.value)} aria-label={tr("Another app")}>
                      <option value="">{tr("Another app…")}</option>
                      {catalog.filter((a) => !offered.includes(a.id) && a.kind !== "android" && (!draft.kids || a.kind !== "flatpak" || a.kids)).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
                    </Select>
                    <Button size="sm" icon={<Plus size={14} />} disabled={!more} onClick={() => { set({ apps: [...draft.apps, more] }); setMore(""); }}>{tr("Add")}</Button>
                  </div>
                  {draft.kids && <p className="text-[12px] text-muted">{tr("Films, photos and music of the NAS are always there (films filtered by age). Choose services made for children, such as YouTube Kids.")}</p>}
                </div>
              )}
            </Field>
            <Field label={tr("Screen time")} hint={tr("Counted while the TV shows something for this profile (not the screen saver). When it is used up, the TV says so kindly and closes the profile until tomorrow; you can give the time back here.")}>
              <Select className="w-64" value={String(draft.dailyMinutes)} onChange={(e) => set({ dailyMinutes: parseInt(e.target.value) || 0 })}>
                {[...new Set([0, 30, 60, 90, 120, 180, 240, draft.dailyMinutes])].sort((a, b) => a - b).map((m) => <option key={m} value={m}>{limitLabel(m)}</option>)}
              </Select>
            </Field>
            <ErrorBox error={save.error} />
          </div>
        )}
      </Modal>
    </Card>
  );
}
