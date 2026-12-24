import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bluetooth, Gamepad2, Keyboard, Mouse, Radio, Search, Tv } from "lucide-react";
import QRCode from "qrcode";
import { api, ApiError } from "../../lib/api";
import { cx } from "../../lib/format";
import { srv, tr } from "../../lib/i18n";
import { useTvKeys } from "./keys";

/** GET /api/tv/setup: the TV before its setup (0.21). */
export type TvSetupInfo = { setUp: boolean; url: string; screen: { label: string } | null; remote: string };

export const useTvSetup = () =>
  useQuery({ queryKey: ["tv-setup"], queryFn: () => api.get<TvSetupInfo>("/api/tv/setup"), refetchInterval: (q) => (q.state.data?.setUp ? false : 10000), retry: false });

const remoteLine = (way: string) => ({
  cec: tr("Your TV's own remote drives this screen."),
  ir: tr("The infrared remote drives this screen."),
  remote: tr("Your remote drives this screen."),
  gamepad: tr("Your gamepad drives this screen."),
  keyboard: tr("Your keyboard drives this screen."),
} as Record<string, string>)[way] ?? tr("No remote found yet: pair a Bluetooth remote here, or use the phone remote.");

/** The welcome screen of a TV just plugged in: what was found, and the one
 * step left, done on a phone or a computer (QR code). OK opens the pairing
 * of a Bluetooth remote. */
export function TvWelcome({ info }: { info: TvSetupInfo }) {
  const [qr, setQr] = useState("");
  const [pairing, setPairing] = useState(false);
  useEffect(() => { if (info.url) QRCode.toDataURL(info.url, { margin: 1, width: 320 }).then(setQr).catch(() => setQr("")); else setQr(""); }, [info.url]);
  useTvKeys((k) => { if (k === "ok") { setPairing(true); return true; } }, !pairing);
  if (pairing) {
    return (
      <div className="fixed inset-0 z-[8700] overflow-auto bg-neutral-950 px-16 py-12 text-white">
        <TvAccessories active onExit={() => setPairing(false)} />
      </div>
    );
  }
  return (
    <div className="fixed inset-0 z-[8700] flex items-center justify-center bg-neutral-950 px-16 text-white" data-testid="tv-welcome">
      <div className="flex max-w-[1500px] items-center gap-16">
        <div className="flex-1 space-y-8">
          <div className="flex items-center gap-5 text-[52px] font-semibold"><Tv size={60} />{tr("Hello!")}</div>
          <p className="text-[32px] text-white/85">{info.screen ? tr("This TV ({0}) is connected to your NAS.", info.screen.label) : tr("This TV is connected to your NAS.")}</p>
          <p className="text-[28px] text-white/70">{remoteLine(info.remote)}</p>
          <p className="text-[28px] text-white/85">{tr("One last step: on a phone or a computer, open the TV settings of the NAS and press \"Set up the TV mode\". Scan the code to go there.")}</p>
          <p className="text-[24px] text-white/50">{tr("Press OK to pair a Bluetooth remote or gamepad.")}</p>
        </div>
        {qr && <img src={qr} alt="" className="h-[320px] w-[320px] shrink-0 rounded-2xl bg-white p-3" />}
      </div>
    </div>
  );
}

type BtDevice = { mac: string; name: string; type: string; paired: boolean; connected: boolean };
type BtStatus = { installed: boolean; adapter: boolean; scanning: boolean; devices: BtDevice[]; pairing: { mac: string; state: string; pin?: string; error?: string } | null; error: string; allowed: boolean };

const icon = (type: string) => type === "gamepad" ? <Gamepad2 size={40} /> : type === "keyboard" ? <Keyboard size={40} /> : type === "mouse" ? <Mouse size={40} /> : type === "remote" ? <Radio size={40} /> : <Bluetooth size={40} />;
const typeText = (type: string) => ({ gamepad: tr("Gamepad"), keyboard: tr("Keyboard"), mouse: tr("Mouse"), remote: tr("Remote control") } as Record<string, string>)[type] ?? tr("Device");

/** "Remotes and gamepads" on the TV: search and pair Bluetooth accessories
 * with the remote alone. Item 0 is the Search button. */
export function TvAccessories({ active, onExit, title = true }: { active: boolean; onExit: () => void; title?: boolean }) {
  const qc = useQueryClient();
  const [sel, setSel] = useState(0);
  const [err, setErr] = useState("");
  const st = useQuery({
    queryKey: ["tv-bluetooth"], queryFn: () => api.get<BtStatus>("/api/tv/bluetooth"),
    refetchInterval: (q) => (q.state.data?.scanning || q.state.data?.pairing?.state === "pairing" || q.state.data?.pairing?.state === "pin" ? 1500 : 5000),
  });
  const d = st.data;
  const devices = d?.devices ?? [];
  const busy = d?.pairing?.state === "pairing" || d?.pairing?.state === "pin";
  const refs = useRef(new Map<number, HTMLElement>());
  useEffect(() => { refs.current.get(sel)?.scrollIntoView({ block: "nearest" }); }, [sel]);
  const run = (p: Promise<unknown>) => { setErr(""); p.then(() => qc.invalidateQueries({ queryKey: ["tv-bluetooth"] })).catch((e) => setErr(e instanceof ApiError ? srv(e.message) : String(e))); };
  const usable = !!d?.installed && !!d.adapter && d.allowed;
  useTvKeys((k) => {
    if (k === "back" || k === "home") { onExit(); return true; }
    if (k === "up") { setSel((i) => Math.max(0, i - 1)); return true; }
    if (k === "down") { setSel((i) => Math.min(devices.length, i + 1)); return true; }
    if (k === "ok" && usable) {
      if (sel === 0) { if (!d?.scanning) run(api.post("/api/tv/bluetooth/scan")); }
      else { const x = devices[sel - 1]; if (x && !x.paired && !busy) run(api.post("/api/tv/bluetooth/pair", { mac: x.mac })); }
      return true;
    }
  }, active);
  const p = d?.pairing;
  return (
    <div className="space-y-8" data-testid="tv-accessories">
      {title && <div className="text-[34px] font-semibold">{tr("Remotes and gamepads")}</div>}
      <p className="max-w-[1300px] text-[24px] text-white/70">{tr("Put the remote, gamepad or keyboard in pairing mode (see its manual), choose Search, then choose it in the list and press OK.")}</p>
      {d && !d.installed && <p className="text-[26px] text-amber-300">{tr("Bluetooth is not installed yet: an administrator installs it from the TV settings (web interface).")}</p>}
      {d?.installed && !d.adapter && <p className="text-[26px] text-amber-300">{tr("This NAS has no Bluetooth adapter. A small USB Bluetooth adapter adds one.")}</p>}
      {d && !d.allowed && <p className="text-[26px] text-amber-300">{tr("Pairing from the TV is turned off: an administrator pairs from the web interface.")}</p>}
      {p?.state === "pin" && <p className="text-[30px]">{tr("On the keyboard, type this code, then press Enter:")} <span className="ml-3 font-mono text-[44px] font-semibold tracking-widest">{p.pin}</span></p>}
      {p?.state === "pairing" && <p className="text-[28px] text-white/80">{tr("Pairing… keep the device close to the NAS.")}</p>}
      {p?.state === "failed" && <p className="text-[26px] text-amber-300">{tr("Pairing failed: put the device in pairing mode again, then retry.")}</p>}
      {p?.state === "connected" && <p className="text-[28px] text-emerald-300">{tr("Paired and connected: the device now drives the menu.")}</p>}
      {(err || d?.error) && <p className="text-[22px] text-white/50">{err || d?.error}</p>}
      {usable && (
        <div className="max-w-[1300px] space-y-4">
          <button ref={(el) => { if (el) refs.current.set(0, el); }} onClick={() => run(api.post("/api/tv/bluetooth/scan"))}
            className={cx("flex w-full items-center gap-5 rounded-2xl px-8 py-5 text-left text-[28px] transition", sel === 0 ? "scale-[1.02] bg-white text-black" : "bg-white/10")}>
            <Search size={36} />{d?.scanning ? tr("Searching…") : tr("Search")}
          </button>
          {devices.map((x, i) => (
            <button key={x.mac} ref={(el) => { if (el) refs.current.set(i + 1, el); }}
              className={cx("flex w-full items-center gap-5 rounded-2xl px-8 py-5 text-left text-[28px] transition", sel === i + 1 ? "scale-[1.02] bg-white text-black" : "bg-white/10")}>
              {icon(x.type)}
              <span className="flex-1 truncate">{x.name || x.mac}<span className="ml-4 text-[22px] opacity-60">{typeText(x.type)}</span></span>
              <span className="text-[22px] opacity-70">{x.connected ? tr("Connected") : x.paired ? tr("Paired") : tr("Press OK to pair")}</span>
            </button>
          ))}
          {!devices.length && !d?.scanning && <p className="text-[24px] text-white/50">{tr("No device yet: put yours in pairing mode, then choose Search.")}</p>}
        </div>
      )}
      <p className="text-[22px] text-white/45">{tr("Back to come back.")}</p>
    </div>
  );
}
