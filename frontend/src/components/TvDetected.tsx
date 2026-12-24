import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Gamepad2, Keyboard, MonitorCheck, Radio, Smartphone, Sparkles, Tv } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { tr } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { Badge, Button, Field, Select } from "./ui";

/** What the EDID of the screen says (GET /api/system/hdmi/detect). */
export type ScreenInfo = { maker: string; name: string; inches: number; hdmi: boolean; tv: boolean; cecAddress?: string };
type InputDevice = { name: string; kind: string; bus: string; keymap?: string; protocols?: string[] };
export type TvDetection = {
  screen: { connected: boolean; connector?: string; modes?: string[]; mode?: string; preferred?: string; screen?: ScreenInfo | null };
  resolution: string;
  cec: { adapter: boolean; tv: boolean; installed: boolean };
  inputs: { remotes: InputDevice[]; keyboards: InputDevice[]; gamepads: InputDevice[] };
  remote: "cec" | "ir" | "remote" | "gamepad" | "keyboard" | "phone";
  bluetooth: { installed: boolean; adapter: boolean };
  setUp: boolean; enabled: boolean;
};

export const useTvDetection = (watch = false) =>
  useQuery({ queryKey: ["hdmi-detect"], queryFn: () => api.get<TvDetection>("/api/system/hdmi/detect"), refetchInterval: watch ? 10000 : false });

/** "Samsung 55"" — how people call their TV. */
export function screenLabel(s?: ScreenInfo | null): string {
  if (!s) return tr("TV");
  const parts: string[] = [];
  if (s.maker) parts.push(s.maker);
  if (s.name && s.name.toLowerCase() !== s.maker.toLowerCase()) parts.push(s.name);
  if (s.inches > 0) parts.push(`${s.inches}"`);
  return parts.join(" ") || tr("TV");
}

/** The way the menu is driven, in plain words. */
export function remoteText(way: TvDetection["remote"]): string {
  switch (way) {
    case "cec": return tr("The TV's own remote (HDMI-CEC)");
    case "ir": return tr("An infrared remote (receiver plugged into the NAS)");
    case "remote": return tr("A USB or Bluetooth remote");
    case "gamepad": return tr("A gamepad");
    case "keyboard": return tr("A keyboard");
  }
  return tr("No remote found: use the phone remote, or pair a Bluetooth remote below");
}

const remoteIcon = (way: TvDetection["remote"]) => way === "gamepad" ? <Gamepad2 size={15} /> : way === "keyboard" ? <Keyboard size={15} /> : way === "phone" ? <Smartphone size={15} /> : <Radio size={15} />;

const modeText = (m: string) => {
  const [w, h] = m.split("x").map((x) => parseInt(x));
  if (w === 3840 && h === 2160) return `${m} (4K)`;
  if (w === 1920 && h === 1080) return `${m} (Full HD)`;
  if (w === 1280 && h === 720) return `${m} (HD)`;
  return m;
};

/** Settings → HDMI output: the TV and remotes the NAS found, the one-click
 * setup of the TV mode, and the resolution of the menu. */
export function TvDetectedPanel({ users }: { users: { username: string; role: string }[] }) {
  const ui = useUILevel();
  const qc = useQueryClient();
  const det = useTvDetection(true);
  const d = det.data;
  const everyday = users.filter((u) => u.role !== "admin");
  const [account, setAccount] = useState("");
  useEffect(() => { if (!account && users.length) setAccount((everyday[0] ?? users[0]).username); }, [users]); // eslint-disable-line react-hooks/exhaustive-deps
  const [res, setRes] = useState("");
  useEffect(() => { if (d) setRes(d.resolution); }, [d?.resolution]); // eslint-disable-line react-hooks/exhaustive-deps
  const refresh = () => { void qc.invalidateQueries({ queryKey: ["hdmi-detect"] }); void qc.invalidateQueries({ queryKey: ["hdmi-settings"] }); };
  const setup = useAction(() => api.post("/api/system/hdmi/setup", { account }), { success: tr("TV mode set up: the TV now shows the menu"), onDone: refresh });
  const saveRes = useAction((r: string) => api.put("/api/system/hdmi", { resolution: r }), { success: tr("Settings saved"), onDone: refresh });
  if (!d) return null;
  const sc = d.screen;
  if (!sc.connected) return null;
  const modes = sc.modes ?? [];
  return (
    <div className="space-y-3 rounded-xl border border-accent/30 bg-accent/5 p-4" data-testid="tv-detected">
      <div className="flex flex-wrap items-center gap-2 text-[13.5px] font-medium">
        <Tv size={16} className="text-accent" />{tr("TV found: {0}", screenLabel(sc.screen))}
        {d.setUp ? <Badge tone="ok" dot>{tr("TV mode on")}</Badge> : <Badge tone="warn">{tr("Waiting for its setup")}</Badge>}
      </div>
      <div className="flex items-center gap-2 text-[12.5px] text-muted">{remoteIcon(d.remote)}{remoteText(d.remote)}</div>
      {sc.mode && <div className="flex items-center gap-2 text-[12.5px] text-muted"><MonitorCheck size={15} />{tr("Picture: {0}", modeText(sc.mode))}</div>}
      {!d.setUp && (
        <div className="space-y-3 rounded-lg bg-panel p-3">
          <p className="text-[12.5px]">{tr("One last step: choose whose films, series, photos and music the TV shows (read-only). The resolution and the remote are already set.")}</p>
          <div className="flex flex-wrap items-end gap-3">
            <Field label={tr("Library shown on the TV")}>
              <Select value={account} onChange={(e) => setAccount(e.target.value)} className="w-56">
                {users.map((u) => <option key={u.username} value={u.username}>{u.username}</option>)}
              </Select>
            </Field>
            <Button variant="primary" icon={<Sparkles size={14} />} loading={setup.isPending} disabled={!account} onClick={() => setup.mutate()}>{tr("Set up the TV mode")}</Button>
          </div>
          {users.some((u) => u.username === account && u.role === "admin") && (
            <p className="text-[12px] text-muted">{tr("This is an administrator account. The TV never gets administrator rights, so it only shows the shares that give this account access by name and may look empty. Choose an everyday account instead, or create one for the TV.")}</p>
          )}
        </div>
      )}
      {(!simpleMode(ui) || res !== "") && modes.length > 1 && (
        <Field label={tr("Resolution of the menu")} hint={tr("Automatic: Full HD on a 4K TV (the TV enlarges it; text keeps its size and the NAS stays smooth).")}>
          <Select className="w-64" value={res} onChange={(e) => { setRes(e.target.value); saveRes.mutate(e.target.value); }}>
            <option value="">{tr("Automatic (recommended)")}</option>
            <option value="native">{tr("The TV's own: {0}", sc.preferred ?? "")}</option>
            {modes.filter((m) => !m.endsWith("i")).map((m) => <option key={m} value={m}>{modeText(m)}</option>)}
          </Select>
        </Field>
      )}
      {!simpleMode(ui) && (
        <div className="space-y-1 text-[12px] text-muted">
          {sc.screen?.cecAddress && <div>{tr("HDMI-CEC address: {0}", sc.screen.cecAddress)}</div>}
          {d.inputs.remotes.map((r) => (
            <div key={r.name}>{r.name}{r.keymap ? ` · ${tr("key map {0}", r.keymap)}` : ""}{r.protocols?.length ? ` · ${r.protocols.join(", ")}` : ""}</div>
          ))}
          {sc.connector && <div>{sc.connector}</div>}
        </div>
      )}
    </div>
  );
}
