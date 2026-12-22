import { useEffect, useState } from "react";
import { Bird, Car, Cat, Crown, Delete, Dog, Fish, Flower, Gamepad2, Ghost, Heart, Hourglass, Lock, Moon, Music, Rabbit, Rocket, Star, Sun, Turtle, UserRound } from "lucide-react";
import { api, errorDetail } from "../../lib/api";
import { cx } from "../../lib/format";
import { srv, tr, trn } from "../../lib/i18n";
import { useTvKeys } from "./keys";

/** A profile of the TV menu (GET /api/tv/profiles). */
export interface TvProfile { id: string; name: string; avatar: string; color: string; kids: boolean; pin: boolean; minutesLeft: number; timeUp: boolean }
export interface TvProfiles { profiles: TvProfile[]; active: string }

/** The pictures of the avatars, by their key (api/h_tv_profiles.go). */
export const avatarIcons: Record<string, typeof Cat> = {
  cat: Cat, dog: Dog, rabbit: Rabbit, bird: Bird, fish: Fish, turtle: Turtle, rocket: Rocket, star: Star,
  sun: Sun, moon: Moon, flower: Flower, ghost: Ghost, crown: Crown, gamepad: Gamepad2, music: Music, heart: Heart,
};
/** The background colours of the avatars (content colours, like the app tiles). */
export const avatarColors: Record<string, string> = {
  blue: "#3b6cf6", green: "#16a34a", orange: "#ea7a12", pink: "#e0479e", purple: "#8b5cf6", red: "#dc2626", teal: "#0d9488", yellow: "#d4a106",
};

/** The round picture of a profile. */
export function TvAvatar({ avatar, color, size = 160, selected }: { avatar: string; color: string; size?: number; selected?: boolean }) {
  const Icon = avatarIcons[avatar] ?? UserRound;
  return (
    <span style={{ background: avatarColors[color] ?? avatarColors.blue, width: size, height: size }}
      className={cx("flex shrink-0 items-center justify-center rounded-full text-white shadow-lg transition", selected && "scale-110 ring-[6px] ring-white")}>
      <Icon size={Math.round(size * 0.5)} strokeWidth={1.75} />
    </span>
  );
}

/** "Who is watching?": the first screen of the menu when there are profiles. */
export function WhoIsWatching({ data, note, onChosen, onBack }: { data: TvProfiles; note?: string; onChosen: () => void; onBack?: () => void }) {
  const list = data.profiles;
  const [sel, setSel] = useState(() => Math.max(0, list.findIndex((p) => p.id === data.active)));
  const [pinFor, setPinFor] = useState<TvProfile | null>(null);
  const [err, setErr] = useState("");
  const i = Math.min(sel, list.length - 1);
  const choose = async (p: TvProfile, pin = "") => {
    setErr("");
    if (p.timeUp) { setErr(tr("No screen time left today for {0}. See you tomorrow!", p.name)); return; }
    if (p.pin && !pin) { setPinFor(p); return; }
    try {
      await api.post("/api/tv/profile", { id: p.id, pin });
      setPinFor(null);
      onChosen();
    } catch (e) {
      const m = errorDetail(e) ?? "";
      setErr(m ? srv(m) : tr("This profile could not be opened."));
      if (pinFor) setPinFor({ ...p });
    }
  };
  useTvKeys((k) => {
    if (k === "left") { setSel(Math.max(0, i - 1)); return true; }
    if (k === "right") { setSel(Math.min(list.length - 1, i + 1)); return true; }
    if (k === "ok" && list[i]) { void choose(list[i]); return true; }
    if ((k === "back" || k === "home") && onBack) { onBack(); return true; }
    return true; // nothing else behind this screen
  }, !pinFor);
  useEffect(() => { if (!err) return; const t = setTimeout(() => setErr(""), 8000); return () => clearTimeout(t); }, [err]);
  return (
    <div className="fixed inset-0 z-[8700] flex flex-col items-center justify-center gap-14 bg-neutral-950 text-white">
      <h1 className="text-[52px] font-semibold">{tr("Who is watching?")}</h1>
      <div className="flex flex-wrap justify-center gap-14">
        {list.map((p, k) => (
          <button key={p.id} onClick={() => { setSel(k); void choose(p); }} className={cx("flex w-[220px] flex-col items-center gap-5", p.timeUp && "opacity-50")}>
            <TvAvatar avatar={p.avatar} color={p.color} size={180} selected={k === i} />
            <span className={cx("flex items-center gap-2 text-[30px]", k === i ? "font-semibold text-white" : "text-white/70")}>
              {p.name}{p.pin && <Lock size={24} className="text-white/60" />}
            </span>
            <span className="h-8 text-[22px] text-white/55">
              {p.timeUp ? tr("No time left today") : p.kids ? tr("Kids") : ""}
              {!p.timeUp && p.minutesLeft >= 0 && ` · ${minutesText(p.minutesLeft)}`}
            </span>
          </button>
        ))}
      </div>
      <p className="min-h-[40px] text-[26px] text-amber-300">{err || note}</p>
      {pinFor && <PinPad profile={pinFor} onCancel={() => setPinFor(null)} onPin={(pin) => void choose(pinFor, pin)} />}
    </div>
  );
}

/** "1 h 20 min left" */
export function minutesText(m: number) {
  if (m >= 60 && m % 60 === 0) return tr("{0} h left", m / 60);
  if (m >= 60) return tr("{0} h {1} min left", Math.floor(m / 60), m % 60);
  return trn(m, "{0} minute left", "{0} minutes left", m);
}

const PAD = ["1", "2", "3", "4", "5", "6", "7", "8", "9", "del", "0", ""];

/** The 4 digits of an adult profile: the digit keys of the remote, or the
 * arrows on the keypad shown. */
function PinPad({ profile, onPin, onCancel }: { profile: TvProfile; onPin: (pin: string) => void; onCancel: () => void }) {
  const [pin, setPin] = useState("");
  const [sel, setSel] = useState(0);
  useEffect(() => { setPin(""); }, [profile]);
  const press = (d: string) => {
    if (d === "del") { setPin(pin.slice(0, -1)); return; }
    if (!d) return;
    const next = (pin + d).slice(0, 4);
    setPin(next);
    if (next.length === 4) { onPin(next); }
  };
  useTvKeys((k) => {
    if (/^[0-9]$/.test(k)) { press(k); return true; }
    if (k === "back") { if (pin) setPin(pin.slice(0, -1)); else onCancel(); return true; }
    if (k === "left") { setSel(sel % 3 ? sel - 1 : sel); return true; }
    if (k === "right") { setSel(sel % 3 < 2 ? sel + 1 : sel); return true; }
    if (k === "up") { setSel(sel >= 3 ? sel - 3 : sel); return true; }
    if (k === "down") { setSel(sel + 3 < PAD.length ? sel + 3 : sel); return true; }
    if (k === "ok") { press(PAD[sel]); return true; }
    return true;
  });
  return (
    <div className="fixed inset-0 z-[8750] flex flex-col items-center justify-center gap-10 bg-neutral-950">
      <TvAvatar avatar={profile.avatar} color={profile.color} size={120} />
      <p className="text-[32px]">{tr("PIN of {0}", profile.name)}</p>
      <div className="flex gap-6">
        {[0, 1, 2, 3].map((k) => <span key={k} className={cx("h-7 w-7 rounded-full border-[3px] border-white", k < pin.length && "bg-white")} />)}
      </div>
      <div className="grid grid-cols-3 gap-5">
        {PAD.map((d, k) => (
          <button key={k} onClick={() => { setSel(k); press(d); }} disabled={!d}
            className={cx("flex h-[90px] w-[120px] items-center justify-center rounded-2xl text-[38px] transition", !d ? "invisible" : k === sel ? "scale-110 bg-white text-black" : "bg-white/10")}>
            {d === "del" ? <Delete size={38} /> : d}
          </button>
        ))}
      </div>
      <p className="text-[22px] text-white/50">{tr("Type the 4 digits with the remote. Back to cancel.")}</p>
    </div>
  );
}

/** The day's screen time is over: said kindly, then "who is watching?". */
export function TimeUp({ name, onDone }: { name: string; onDone: () => void }) {
  useEffect(() => { const t = setTimeout(onDone, 12000); return () => clearTimeout(t); }, [onDone]);
  useTvKeys(() => true);
  return (
    <div className="fixed inset-0 z-[9000] flex flex-col items-center justify-center gap-8 bg-neutral-950 text-center text-white">
      <Hourglass size={96} className="text-amber-300" />
      <h1 className="text-[48px] font-semibold">{tr("That's all for today, {0}!", name)}</h1>
      <p className="max-w-[1100px] text-[28px] text-white/70">{tr("The screen time of today is used up. See you tomorrow!")}</p>
    </div>
  );
}

/** A camera alert (local detection): a small card in a corner, with the picture. */
export interface TvAlert { id: string; camera: string; kind: "person" | "vehicle"; at: string }
export function TvAlertCard({ alert }: { alert: TvAlert }) {
  const [img, setImg] = useState(true);
  return (
    <div className="fixed right-10 top-10 z-[9600] flex w-[560px] items-center gap-5 rounded-2xl bg-black/85 p-4 text-white shadow-2xl ring-2 ring-amber-400">
      {img ? <img src={`/api/tv/alerts/${encodeURIComponent(alert.id)}`} alt="" onError={() => setImg(false)} className="h-[120px] w-[200px] shrink-0 rounded-xl bg-white/10 object-cover" />
        : <span className="flex h-[120px] w-[120px] shrink-0 items-center justify-center rounded-xl bg-white/10">{alert.kind === "vehicle" ? <Car size={56} /> : <UserRound size={56} />}</span>}
      <div className="min-w-0">
        <div className="text-[28px] font-semibold leading-tight">{alert.kind === "vehicle" ? tr("A vehicle in front of {0}", alert.camera) : tr("Someone in front of {0}", alert.camera)}</div>
        <div className="mt-1 text-[20px] text-white/60">{new Date(alert.at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}</div>
      </div>
    </div>
  );
}
