import { useEffect, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, ChevronDown, ChevronLeft, ChevronRight, ChevronUp, House, Monitor, Music2, Pause, Play, SkipBack, SkipForward, Square, Tv, Undo2, Volume1, Volume2, VolumeX } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import { tr } from "../lib/i18n";
import { Badge, Button, Card, ErrorBox, Field, IconButton, Modal, Notice, Select, Switch } from "./ui";
import { InstallTools, useHdmiInfo } from "./TvSettings";
import { AppTile, type TvAppsInfo } from "../pages/tv/TvApps";
import { TvDetectedPanel } from "./TvDetected";

interface ConsoleInfo { enabled: boolean; recovery: boolean; graphical: boolean; installed: boolean; active: boolean }

/** Settings → Console screen: what the NAS shows on its own display (tty1). */
export function ApplianceConsoleCard() {
  const info = useQuery({ queryKey: ["console-settings"], queryFn: () => api.get<ConsoleInfo>("/api/system/console") });
  const [c, setC] = useState({ enabled: true, recovery: true });
  useEffect(() => { if (info.data) setC({ enabled: info.data.enabled, recovery: info.data.recovery }); }, [info.data]);
  const save = useAction(() => api.put("/api/system/console", c), { success: tr("Settings saved") });
  const d = info.data;
  return (
    <Card id="settings-console" title={<span className="flex items-center gap-2"><Monitor size={16} /> {tr("Console screen")}</span>} actions={<>
      {d?.installed && (d.active ? <Badge tone="ok" dot>{tr("On")}</Badge> : <Badge>{tr("Off")}</Badge>)}
      <Button size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <Switch checked={c.enabled} onChange={(v) => setC({ ...c, enabled: v })} label={tr("StrataOS screen on the NAS display")}
          hint={tr("A screen or TV plugged into the NAS shows its web address with a QR code, its health and a few local actions (network reset, restart). The first console (Alt+F1) shows it; the others (Alt+F2 to Alt+F6) and serial consoles keep a normal login prompt.")} />
        <Switch checked={c.recovery} disabled={!c.enabled} onChange={(v) => setC({ ...c, recovery: v })} label={tr("Administrator recovery codes from the screen")}
          hint={tr("Someone at the NAS can show a one-time code, valid 15 minutes, to reset an administrator password from the sign-in page (\"Forgot password?\"). Each code is logged and notified to administrators.")} />
        {d?.graphical && <Notice tone="warn">{tr("A graphical login is installed on this machine: it may use the first console too.")}</Notice>}
        {d && !d.installed && <p className="text-[12.5px] text-muted">{tr("This machine has no local console.")}</p>}
        <ErrorBox error={info.error ?? save.error} />
      </div>
    </Card>
  );
}

type NowPlaying = { kind: string; title: string; artist?: string; album?: string; at: number; duration: number; paused: boolean };
/** GET /api/hdmi/now; volume (0.17.2): where the volume keys go ("tv":
 * the TV's own volume through HDMI-CEC, "player": the menu's player). */
type TvNow = { connected: boolean; state: string; now: NowPlaying | null; app: string; volume?: "tv" | "player" };

const mmss = (t: number) => `${Math.floor(t / 60)}:${String(Math.floor(t % 60)).padStart(2, "0")}`;

/** The keys of a TV remote, sent to the menu shown on the HDMI output, and
 * what the TV is playing. */
export function TvRemotePad({ big }: { big?: boolean }) {
  const sendKey = useAction((key: string) => api.post("/api/hdmi/remote/key", { key }));
  const now = useQuery({ queryKey: ["hdmi-now"], queryFn: () => api.get<TvNow>("/api/hdmi/now"), refetchInterval: 3000, retry: false });
  const apps = useQuery({ queryKey: ["tv-apps"], queryFn: () => api.get<TvAppsInfo>("/api/tv/apps"), staleTime: 60000, retry: false });
  const open = useAction((id: string) => api.post("/api/hdmi/apps/launch", { id }));
  const n = now.data?.now;
  const sz = big ? 26 : 18;
  if (now.error instanceof ApiError && now.error.status === 403) return <Notice tone="warn">{tr("Your account is not allowed to use the TV remote. An administrator can allow it in the TV settings.")}</Notice>;
  const key = (k: string, title: string, icon: ReactNode) => (
    <IconButton title={title} className={big ? "!h-16 !w-16" : undefined} onClick={() => sendKey.mutate(k)}>{icon}</IconButton>
  );
  return (
    <div>
      {now.data && !now.data.connected && <Notice tone="warn">{tr("The TV menu is not running: is the TV on, with the NAS plugged into it?")}</Notice>}
      {!!now.data?.app && <div className="mb-3 rounded-lg bg-panel-2 px-3 py-2 text-[12.5px]">{tr("On the TV: {0}. The Menu key comes back to the TV menu.", now.data.app)}</div>}
      {n && !now.data?.app && (
        <div className="mb-3 rounded-lg bg-panel-2 px-3 py-2 text-[12.5px]">
          <div className="flex items-center gap-2 font-medium">{n.kind === "music" ? <Music2 size={14} /> : <Tv size={14} />}<span className="truncate">{n.title}</span></div>
          {(n.artist || n.album) && <div className="truncate text-muted">{[n.artist, n.album].filter(Boolean).join(" · ")}</div>}
          {n.duration > 0 && <div className="mt-1 flex items-center gap-2 text-[11.5px] text-muted"><span className="tabular-nums">{mmss(n.at)}</span><div className="h-1 flex-1 rounded bg-line"><div className="h-1 rounded bg-accent" style={{ width: `${Math.min(100, (n.at / n.duration) * 100)}%` }} /></div><span className="tabular-nums">{mmss(n.duration)}</span></div>}
        </div>
      )}
      <div className={`mx-auto grid grid-cols-3 gap-2 ${big ? "w-64" : "w-44"}`}>
        {key("home", tr("Menu"), <House size={sz} />)}
        {key("up", tr("Up"), <ChevronUp size={sz} />)}
        {key("back", tr("Back"), <Undo2 size={sz} />)}
        {key("left", tr("Left"), <ChevronLeft size={sz} />)}
        {key("ok", tr("OK"), <Check size={sz} />)}
        {key("right", tr("Right"), <ChevronRight size={sz} />)}
        {key("prev", tr("Previous"), <SkipBack size={sz} />)}
        {key("down", tr("Down"), <ChevronDown size={sz} />)}
        {key("next", tr("Next"), <SkipForward size={sz} />)}
        <span />
        {key("playpause", tr("Play or pause"), n?.paused || !n ? <Play size={sz} /> : <Pause size={sz} />)}
        {key("stop", tr("Stop"), <Square size={sz} />)}
        {!!now.data?.volume && <>
          {key("volumedown", tr("Volume down"), <Volume1 size={sz} />)}
          {key("mute", tr("Mute"), <VolumeX size={sz} />)}
          {key("volumeup", tr("Volume up"), <Volume2 size={sz} />)}
        </>}
      </div>
      {now.data?.volume === "player" && <p className="mt-2 text-center text-[11.5px] text-muted">{tr("Without HDMI-CEC, the volume keys change the sound of the TV menu, Kodi and Android apps, not the TV's own volume.")}</p>}
      {!!apps.data?.row.length && now.data?.connected && (
        <div className="mt-4 flex flex-wrap justify-center gap-2">
          {apps.data.row.filter((a) => !a.missing).map((a) => <AppTile key={a.id} app={a} small onClick={() => open.mutate(a.id)} />)}
        </div>
      )}
      <ErrorBox error={sendKey.error ?? now.error ?? open.error} />
    </div>
  );
}

export function TvRemoteModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  return (
    <Modal open={open} onClose={onClose} title={tr("Remote control")}>
      <p className="mb-3 text-[12.5px] text-muted">{tr("Send a key to the menu shown on the TV.")}</p>
      {open && <TvRemotePad />}
    </Modal>
  );
}

/** Settings → Console screen: the cinema menu on a TV plugged to the HDMI output. */
export function HDMIOutputCard() {
  const info = useHdmiInfo();
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<{ username: string; role: string }[]>("/api/users"), staleTime: 60000 });
  const [on, setOn] = useState(true);
  const [account, setAccount] = useState("");
  const [allowed, setAllowed] = useState<string[]>([]);
  const [remote, setRemote] = useState(false);
  useEffect(() => { if (info.data) { setOn(info.data.enabled); setAccount(info.data.account ?? ""); setAllowed(info.data.remote ?? []); } }, [info.data]);
  const save = useAction(() => api.put("/api/system/hdmi", { enabled: on, account, remote: allowed }), { success: tr("Settings saved") });
  const d = info.data;
  return (
    <Card id="settings-hdmi" title={<span className="flex items-center gap-2"><Tv size={16} /> {tr("HDMI output (TV)")}</span>} actions={<>
      {d?.installed && (d.active ? <Badge tone="ok" dot>{tr("On")}</Badge> : <Badge>{tr("Off")}</Badge>)}
      {d?.active && <Button size="sm" variant="ghost" onClick={() => setRemote(true)}>{tr("Remote control")}</Button>}
      <Button size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <Switch checked={on} onChange={setOn} label={tr("Show the media menu on a TV plugged to the HDMI output")}
          hint={tr("While a screen is connected to the HDMI output, the NAS runs a full-screen menu on it (films, series, photos, music), driven with the TV's own remote, a Bluetooth remote, a gamepad, a keyboard or the phone remote.")} />
        {d?.display
          ? <TvDetectedPanel users={users.data ?? []} />
          : <p className="text-[12.5px] text-muted">{tr("No TV detected")}</p>}
        {d && (!d.browser || !d.xorg) && (
          <InstallTools component="kiosk" text={tr("The HDMI menu runs in its own kiosk browser on a private display: one click installs them (chromium and Xorg). Until then, a TV plugged into the NAS shows the console screen — address, QR code, health — instead of the menu.")} />
        )}
        <Field label={tr("Library shown on the TV")} hint={tr("The TV shows, read-only, the films, series, photos and music this account can read, with its age limit. Nothing is shown until an account is chosen.")}>
          <Select value={account} onChange={(e) => setAccount(e.target.value)} className="w-56">
            <option value="">{tr("None")}</option>
            {(users.data ?? []).map((u) => <option key={u.username} value={u.username}>{u.username}</option>)}
          </Select>
        </Field>
        {(users.data ?? []).some((u) => u.username === account && u.role === "admin") && (
          <Notice tone="warn">{tr("This is an administrator account. The TV never gets administrator rights, so it only shows the shares that give this account access by name and may look empty. Choose an everyday account instead, or create one for the TV.")}</Notice>
        )}
        <div>
          <div className="text-[12.5px] font-medium">{tr("Accounts that may use the TV remote")}</div>
          <p className="text-[12px] text-muted">{tr("Administrators always can. The remote appears in their cinema page.")}</p>
          <div className="mt-1.5 flex flex-wrap gap-3">
            {(users.data ?? []).map((u) => (
              <label key={u.username} className="flex items-center gap-1.5 text-[12.5px]">
                <input type="checkbox" checked={allowed.includes(u.username)} onChange={(e) => setAllowed(e.target.checked ? [...allowed, u.username] : allowed.filter((x) => x !== u.username))} />
                {u.username}
              </label>
            ))}
          </div>
        </div>
        <ErrorBox error={info.error ?? save.error} />
      </div>
      <TvRemoteModal open={remote} onClose={() => setRemote(false)} />
    </Card>
  );
}
