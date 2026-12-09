import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import QRCode from "qrcode";
import { Cloud, CloudDrizzle, CloudFog, CloudLightning, CloudRain, CloudSnow, CloudSun, Sun } from "lucide-react";
import { api } from "../../lib/api";
import { locale, tr } from "../../lib/i18n";
import { NowPlayingCard } from "./TvMusic";

type Weather = { temperature: number; unit: string; code: number; fetched: string };
export type SaverInfo = { clock: boolean; clock12?: boolean; weather: Weather | null; qr: string; place: string };

/** The WMO weather code (Open-Meteo) as an icon and a word. */
export function weatherLook(code: number): { icon: React.ReactNode; label: string } {
  const s = 64;
  if (code <= 1) return { icon: <Sun size={s} />, label: tr("Clear") };
  if (code === 2) return { icon: <CloudSun size={s} />, label: tr("Partly cloudy") };
  if (code === 3) return { icon: <Cloud size={s} />, label: tr("Cloudy") };
  if (code === 45 || code === 48) return { icon: <CloudFog size={s} />, label: tr("Fog") };
  if (code >= 51 && code <= 57) return { icon: <CloudDrizzle size={s} />, label: tr("Drizzle") };
  if ((code >= 61 && code <= 67) || (code >= 80 && code <= 82)) return { icon: <CloudRain size={s} />, label: tr("Rain") };
  if ((code >= 71 && code <= 77) || code === 85 || code === 86) return { icon: <CloudSnow size={s} />, label: tr("Snow") };
  if (code >= 95) return { icon: <CloudLightning size={s} />, label: tr("Thunderstorm") };
  return { icon: <Cloud size={s} />, label: "" };
}

type Poster = { path: string; tmdbId?: number };

/** The TV screen saver: a slow wall of posters with the clock, the weather,
 * the song playing and the QR code of the phone remote. */
export function TvScreensaver({ posters }: { posters: Poster[] }) {
  const info = useQuery({ queryKey: ["tv-saver"], queryFn: () => api.get<SaverInfo>("/api/hdmi/screensaver"), refetchInterval: 10 * 60 * 1000, retry: false });
  const [now, setNow] = useState(() => new Date());
  const [qr, setQr] = useState("");
  useEffect(() => { const t = setInterval(() => setNow(new Date()), 1000); return () => clearInterval(t); }, []);
  const d = info.data;
  useEffect(() => {
    if (!d?.qr) { setQr(""); return; }
    QRCode.toDataURL(d.qr, { margin: 1, width: 220 }).then(setQr).catch(() => setQr(""));
  }, [d?.qr]);
  const wall = useMemo(() => posters.filter((p) => p.tmdbId).slice(0, 36), [posters]);
  const w = d?.weather;
  const look = w ? weatherLook(w.code) : null;
  return (
    <div className="fixed inset-0 z-[9000] overflow-hidden bg-black text-white" role="dialog" aria-label={tr("Screensaver")}>
      {wall.length > 0 && (
        <div className="screensaver-wall absolute -inset-[25%] grid grid-cols-6 content-start gap-3" aria-hidden>
          {wall.map((i) => <img key={i.path} src={`/api/cinema/poster/${i.tmdbId}`} alt="" loading="lazy" className="aspect-[2/3] w-full rounded-lg object-cover opacity-70" />)}
        </div>
      )}
      <div className="absolute inset-0 bg-gradient-to-b from-black/30 via-black/50 to-black/80" />
      <div className="absolute inset-0 flex flex-col items-center justify-center">
        {(d?.clock ?? true) && (
          <>
            <div className="text-[150px] font-semibold leading-none tabular-nums text-white/95">{now.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit", hour12: !!d?.clock12 })}</div>
            <div className="mt-4 text-[40px] text-white/75 first-letter:uppercase">{now.toLocaleDateString(locale, { weekday: "long", day: "numeric", month: "long" })}</div>
          </>
        )}
        {w && look && (
          <div className="mt-10 flex items-center gap-5 text-white/90">
            {look.icon}
            <span className="text-[56px] font-medium tabular-nums">{Math.round(w.temperature)}{w.unit}</span>
            <span className="text-[30px] text-white/70">{[look.label, d?.place].filter(Boolean).join(" · ")}</span>
          </div>
        )}
      </div>
      <NowPlayingCard className="absolute bottom-10 left-10 max-w-[760px]" />
      {qr && (
        <div className="absolute bottom-10 right-10 flex items-end gap-4">
          <div className="max-w-[260px] text-right text-[20px] text-white/70">{tr("Scan with your phone to open the remote")}</div>
          <img src={qr} alt="" className="h-[180px] w-[180px] rounded-xl bg-white p-2" />
        </div>
      )}
      {w && <div className="absolute left-1/2 top-6 -translate-x-1/2 text-[14px] text-white/40">{tr("Weather data by Open-Meteo.com")}</div>}
    </div>
  );
}
