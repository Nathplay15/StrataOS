import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, ChevronLeft, ChevronRight, Delete, Download, Gamepad2, Globe2, Lock, Plus, RefreshCw, Search, ShieldAlert, Trash2, X } from "lucide-react";
import { api } from "../../lib/api";
import { cx } from "../../lib/format";
import { locale, srv, tr, trn } from "../../lib/i18n";
import { dialogOpen, useTvKeys } from "./keys";

/** An app of the TV home screen (GET /api/tv/apps). */
export interface TvApp {
  id: string; name: string; kind: string; color: string; text: string; drm: boolean; countries: string[];
  inRow: boolean; hidden: string[]; server: string; local: boolean; missing: string; package: string;
  group: string; notes: string[]; gamepad: boolean; other: boolean; removed: boolean; component: string;
  /** Apps from Flathub (0.19.1): its id, closed source, for kids profiles,
   * a keyboard helps, install/update/uninstall in progress, a newer
   * version, the TV's store may install it. */
  flatpak?: string; proprietary?: boolean; kids?: boolean; keyboard?: boolean; busy?: string; update?: boolean; tvInstall?: boolean;
}
export interface TvAppsInfo { row: TvApp[]; catalog: TvApp[]; widevine: boolean; android: boolean; app: string; store?: boolean }
/** The answer to "Check for new apps". */
export interface TvCheckResult { version: number; updated: boolean; added: number; error: string; apps: number }

/** The sections of the store, in order (the catalog's groups). */
export const tvGroups = ["films", "channels", "video", "music", "sport", "games", "servers", "native", "android", "flathub"] as const;
export const groupLabel = (g: string) => ({
  films: tr("Films and series"), channels: tr("TV channels and replay"), video: tr("Video"), music: tr("Music and podcasts"),
  sport: tr("Sport"), games: tr("Cloud games"), servers: tr("Media servers"), native: tr("Programs"), android: "Android", flathub: tr("Apps from Flathub"),
} as Record<string, string>)[g] ?? g;

let regionNames: Intl.DisplayNames | null | undefined;
/** The name of a country in the interface's language. */
export function countryName(cc: string) {
  if (regionNames === undefined) { try { regionNames = new Intl.DisplayNames([locale], { type: "region" }); } catch { regionNames = null; } }
  return regionNames?.of(cc) ?? cc;
}

/** The honest notes of an app, said plainly. */
export function appNotes(a: Pick<TvApp, "notes" | "countries" | "gamepad" | "removed">): string[] {
  const out: string[] = [];
  if (a.removed) out.push(tr("No longer in the catalog: it keeps working on the home screen until it is removed."));
  if (a.notes?.includes("linux")) out.push(tr("This service may refuse browsers on Linux: it may not play on the TV of the NAS."));
  if (a.notes?.includes("geo") && a.countries?.length) out.push(tr("Plays only from: {0}.", a.countries.slice(0, 6).map(countryName).join(", ") + (a.countries.length > 6 ? "…" : "")));
  if (a.gamepad) out.push(tr("Needs a gamepad (USB or Bluetooth)."));
  return out;
}

/** The tile of an app: its name on its own colours (no logo is shipped). */
export function AppTile({ app, selected, small, onClick }: { app: Pick<TvApp, "name" | "color" | "text" | "kind">; selected?: boolean; small?: boolean; onClick?: () => void }) {
  return (
    <button onClick={onClick} style={{ background: app.color, color: app.text }}
      className={cx("relative flex shrink-0 items-center justify-center overflow-hidden rounded-2xl font-semibold tracking-tight shadow-lg transition",
        small ? "h-[54px] w-[96px] rounded-lg text-[13px]" : "h-[150px] w-[266px] text-[34px]",
        selected ? "z-10 scale-110 ring-4 ring-white" : "opacity-90")}>
      <span className={cx("px-3 text-center leading-tight", !small && app.name.length > 14 && "text-[26px]")}>{app.name}</span>
      {app.kind === "android" && !small && <span className="absolute bottom-2 right-3 text-[14px] font-medium opacity-70">Android</span>}
      {app.kind === "flatpak" && !small && <span className="absolute bottom-2 right-3 text-[14px] font-medium opacity-70">Flathub</span>}
    </button>
  );
}

/** What a DRM service needs, said plainly on the TV. */
export const drmNote = (widevine: boolean) => widevine
  ? tr("Protected video is on: in a browser this service plays at 720p at most.")
  : tr("This service needs protected video (Widevine), which is off: it may not play. An administrator can turn it on in TV settings.");

/** What OK offers on an app of the store: moving or removing an app of
 * the row; for an app from Flathub also installing, updating and
 * uninstalling it (when the TV may). Empty: OK adds it to the row. */
export function appActions(a: TvApp): string[] {
  if (a.kind !== "flatpak") return a.inRow ? ["left", "right", "remove"] : [];
  if (a.busy) return [];
  const manage = a.tvInstall ? [...(a.update ? ["update"] : []), "uninstall"] : [];
  if (a.missing === "install") return a.inRow ? ["left", "right", "remove"] : [];
  if (a.missing === "flatpak") return [...(a.inRow ? ["left", "right", "remove"] : []), ...(a.tvInstall ? ["install"] : [])];
  return a.inRow ? ["left", "right", "remove", ...manage] : ["add", ...manage];
}

/** The permissions of an app from Flathub, said plainly (flatpak.Permissions). */
export const permLabel = (p: string) => ({
  internet: tr("Uses the Internet"),
  sound: tr("Plays sound"),
  gamepads: tr("Gamepads and other input devices"),
  devices: tr("All devices (gamepads, USB, webcams…)"),
  bluetooth: tr("Bluetooth"),
  "files-own": tr("Its own folders (music, videos, downloads)"),
  "files-home": tr("All the files of the TV account"),
  "files-all": tr("Every file and disk the TV account can read"),
  services: tr("System services (disks, power…)"),
  programs: tr("Other programs of the TV session"),
} as Record<string, string>)[p] ?? p;

const busyLabel = (b: string) => b === "install" ? tr("Installing…") : b === "update" ? tr("Updating…") : tr("Removing…");

/** What the TV says about an app from Flathub: closed source, keyboard,
 * and what its sandbox lets it reach (read from Flathub). */
function TvFlatpakNotes({ app }: { app: TvApp }) {
  const id = app.flatpak ?? "";
  const perms = useQuery({
    queryKey: ["tv-flatpak-perms", id], enabled: !!id, staleTime: 600_000, retry: false,
    queryFn: () => api.get<{ items: string[]; weak: boolean }>(`/api/tv/flatpak/${encodeURIComponent(id)}/permissions`),
  });
  return (
    <>
      {app.proprietary && <p className="mt-1">{tr("Proprietary app: its code is not public, it comes from its publisher under their own terms.")}</p>}
      {app.keyboard && <p className="mt-1">{tr("A keyboard and a mouse help with this app.")}</p>}
      {app.missing === "flatpak" && !app.tvInstall && <p className="mt-1">{tr("Not installed yet: an administrator installs it from TV settings.")}</p>}
      {perms.data && (
        <p className="mt-1">{perms.data.items.length ? tr("It can access: {0}.", perms.data.items.map(permLabel).join(", ")) : tr("Nothing beyond its own window: no Internet, no files.")}</p>
      )}
      {perms.data?.weak && <p className="mt-1 text-amber-300">{tr("Its sandbox is weak: install it only if you trust it.")}</p>}
    </>
  );
}

const LETTERS = [..."ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", "del", "clear"];
const norm = (s: string) => s.normalize("NFD").replace(/[̀-ͯ]/g, "").toLowerCase();
const COLS = 5;

type Zone = "letters" | "chips" | "grid";
type Sec = { key: string; title: string; apps: TvApp[] };

/** The TV's own app store: sections (films, channels, music…), the services
 * of the NAS's country first and the others under "Other countries"; a
 * search typed with the remote's letters (or a keyboard); OK adds or
 * removes an app from the home row, ← → move an app of the row. */
export function TvStore({ info, active, onExit, send, onCheck, checkResult }: {
  info: TvAppsInfo | undefined; active: boolean; onExit: () => void; send: (op: string, id: string) => void;
  onCheck: () => void; checkResult: TvCheckResult | null;
}) {
  const all = useMemo(() => info?.catalog ?? [], [info]);
  const [query, setQuery] = useState("");
  const [zone, setZone] = useState<Zone>("grid");
  const [letter, setLetter] = useState(0);
  const [chip, setChip] = useState(0);
  const [filter, setFilter] = useState("all");
  const [pos, setPos] = useState<[number, number]>([0, 0]);
  const [menu, setMenu] = useState<number>(-1); // the actions of an app of the row
  const [checking, setChecking] = useState(false);
  const [checkMsg, setCheckMsg] = useState("");
  const refs = useRef(new Map<string, HTMLElement>());

  const present = tvGroups.filter((g) => all.some((a) => a.group === g && !a.other));
  const chips = ["all", ...present, ...(all.some((a) => a.other) ? ["other"] : []), "check"];
  const chipLabel = (c: string) => c === "all" ? tr("All") : c === "other" ? tr("Other countries") : c === "check" ? (checking ? tr("Checking…") : tr("Check for new apps")) : groupLabel(c);

  const sections: Sec[] = useMemo(() => {
    const q = norm(query.trim());
    const pass = (a: TvApp) => (!q || norm(a.name).includes(q)) && (filter === "all" || (filter === "other" ? a.other : a.group === filter && !a.other));
    const shown = all.filter(pass);
    if (q) return shown.length ? [{ key: "results", title: tr("Results for “{0}”", query.trim()), apps: shown }] : [];
    const out: Sec[] = [];
    for (const g of tvGroups) {
      const apps = shown.filter((a) => a.group === g && !a.other);
      if (apps.length) out.push({ key: g, title: groupLabel(g), apps });
    }
    const other = shown.filter((a) => a.other);
    if (other.length) out.push({ key: "other", title: tr("Other countries"), apps: other });
    return out;
  }, [all, query, filter]);

  const [si, ii] = pos;
  const cur = zone === "grid" ? sections[si]?.apps[ii] : undefined;
  const actions = cur ? appActions(cur) : [];
  const [sure, setSure] = useState(false); // "uninstall" asked once: OK again confirms
  useEffect(() => setSure(false), [cur?.id, menu]);
  useEffect(() => { if (menu >= actions.length) setMenu(actions.length ? actions.length - 1 : -1); }, [menu, actions.length]);
  useEffect(() => { if (si >= sections.length || ii >= (sections[si]?.apps.length ?? 0)) setPos([0, 0]); }, [sections, si, ii]);
  useEffect(() => {
    if (zone === "grid" && cur) refs.current.get(cur.id)?.scrollIntoView({ block: "nearest" });
    if (zone !== "grid") refs.current.get("top")?.scrollIntoView({ block: "nearest" });
  }, [zone, cur]);

  // The TV's session only reads: the check is asked on its channel, the
  // answer comes back as appCheck (see Hdmi.tsx).
  useEffect(() => {
    if (!checkResult) return;
    const r = checkResult;
    setChecking(false);
    setCheckMsg(r.error ? srv(r.error) : r.updated ? trn(r.added, "The list of apps was updated: {0} new app.", "The list of apps was updated: {0} new apps.", r.added) : tr("The list of apps is up to date ({0} apps).", r.apps));
  }, [checkResult]);
  useEffect(() => { if (!checking) return; const t = setTimeout(() => setChecking(false), 120000); return () => clearTimeout(t); }, [checking]);
  const check = () => {
    if (checking) return;
    setChecking(true);
    setCheckMsg("");
    onCheck();
  };
  const pressLetter = (l: string) => {
    if (l === "del") setQuery((q) => q.slice(0, -1));
    else if (l === "clear") setQuery("");
    else setQuery((q) => (q + l.toLowerCase()).slice(0, 30));
    setPos([0, 0]);
  };
  const pickChip = (c: string) => {
    if (c === "check") { check(); return; }
    setFilter(c);
    setPos([0, 0]);
  };

  // A keyboard types in the search too.
  useEffect(() => {
    if (!active) return;
    const h = (e: KeyboardEvent) => {
      // Real keys only (a gamepad's shoulder buttons are replayed as l and r).
      if (!e.isTrusted || e.ctrlKey || e.altKey || e.metaKey || !/^[a-zA-Z]$/.test(e.key) || dialogOpen()) return;
      e.preventDefault();
      pressLetter(e.key.toUpperCase());
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, [active]);

  useTvKeys((k) => {
    if (/^[0-9]$/.test(k)) { pressLetter(k); return true; }
    if (menu >= 0) {
      if (k === "left") { setMenu((m) => Math.max(0, m - 1)); return true; }
      if (k === "right") { setMenu((m) => Math.min(actions.length - 1, m + 1)); return true; }
      if (k === "ok" && cur && actions[menu]) { act(actions[menu], cur); return true; }
      if (k === "back" || k === "up" || k === "down") { setMenu(-1); return true; }
      return;
    }
    if (k === "back") {
      if (query) { setQuery(""); return true; }
      onExit();
      return true;
    }
    if (zone === "letters") {
      if (k === "left") setLetter((l) => Math.max(0, l - 1));
      else if (k === "right") setLetter((l) => Math.min(LETTERS.length - 1, l + 1));
      else if (k === "ok") pressLetter(LETTERS[letter]);
      else if (k === "down") setZone("chips");
      return true;
    }
    if (zone === "chips") {
      if (k === "left") setChip((c) => Math.max(0, c - 1));
      else if (k === "right") setChip((c) => Math.min(chips.length - 1, c + 1));
      else if (k === "ok") pickChip(chips[chip]);
      else if (k === "up") setZone("letters");
      else if (k === "down" && sections.length) { setZone("grid"); setPos([0, 0]); }
      return true;
    }
    // The grid: sections one under the other, COLS tiles a line.
    const sec = sections[si];
    if (!sec) { if (k === "up") setZone("chips"); return true; }
    const n = sec.apps.length;
    const col = ii % COLS;
    if (k === "ok" && cur) {
      if (actions.length) setMenu(0);
      else if (cur.kind !== "flatpak") send("add", cur.id);
      return true;
    }
    if (k === "right") {
      if (ii + 1 < n) setPos([si, ii + 1]);
      else if (si + 1 < sections.length) setPos([si + 1, 0]);
      return true;
    }
    if (k === "left") {
      if (ii > 0) setPos([si, ii - 1]);
      else if (si > 0) setPos([si - 1, sections[si - 1].apps.length - 1]);
      return true;
    }
    if (k === "down") {
      if (ii + COLS < n) setPos([si, ii + COLS]);
      else if (Math.floor(ii / COLS) < Math.floor((n - 1) / COLS)) setPos([si, n - 1]);
      else if (si + 1 < sections.length) setPos([si + 1, Math.min(col, sections[si + 1].apps.length - 1)]);
      return true;
    }
    if (k === "up") {
      if (ii - COLS >= 0) setPos([si, ii - COLS]);
      else if (si > 0) {
        const pn = sections[si - 1].apps.length;
        const lastRow = Math.floor((pn - 1) / COLS) * COLS;
        setPos([si - 1, Math.min(lastRow + col, pn - 1)]);
      } else setZone("chips");
      return true;
    }
  }, active);

  // One action of the menu: "uninstall" needs OK twice.
  const act = (a: string, app: TvApp) => {
    if (a === "uninstall" && !sure) { setSure(true); return; }
    send(a, app.id);
    if (a === "remove" || a === "uninstall" || a === "install" || a === "add" || a === "update") setMenu(-1);
  };
  const label = (a: string) => ({
    left: tr("Move left"), right: tr("Move right"), remove: tr("Remove from the row"), add: tr("Add to the home screen"),
    install: tr("Install"), update: tr("Update"), uninstall: sure ? tr("OK again to uninstall") : tr("Uninstall"),
  } as Record<string, string>)[a] ?? a;
  return (
    <div>
      <div ref={(el) => { if (el) refs.current.set("top", el); }} className="mb-6 space-y-4">
        <div className="flex items-center gap-4">
          <div className={cx("flex min-w-[420px] items-center gap-3 rounded-xl px-5 py-3 text-[26px]", zone === "letters" ? "bg-white text-black" : "bg-white/10 text-white/80")}>
            <Search size={26} />
            <span className={cx(!query && "opacity-50")}>{query || tr("Search")}</span>
          </div>
          <span className="text-[20px] text-white/45">{trn(all.length, "{0} app", "{0} apps", all.length)}</span>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {LETTERS.map((l, i) => (
            <button key={l} onClick={() => pressLetter(l)}
              className={cx("flex h-[46px] min-w-[46px] items-center justify-center rounded-lg px-2 text-[22px] font-medium", zone === "letters" && letter === i ? "scale-110 bg-white text-black" : "bg-white/5 text-white/70")}>
              {l === "del" ? <Delete size={22} /> : l === "clear" ? <X size={22} /> : l}
            </button>
          ))}
        </div>
        <div className="flex flex-wrap gap-3">
          {chips.map((c, i) => (
            <button key={c} onClick={() => { setChip(i); pickChip(c); }}
              className={cx("flex items-center gap-2 rounded-full px-5 py-2 text-[22px]",
                zone === "chips" && chip === i ? "scale-105 bg-white text-black" : filter === c ? "bg-white/25 text-white" : "bg-white/10 text-white/75")}>
              {c === "other" && <Globe2 size={20} />}
              {c === "check" && <RefreshCw size={20} className={cx(checking && "animate-spin")} />}
              {chipLabel(c)}
            </button>
          ))}
        </div>
        {checkMsg && <p className="text-[20px] text-white/70">{checkMsg}</p>}
        <p className="text-[20px] text-white/50">{tr("OK adds an app to the home screen. On an app already there: move it or remove it. Up: search and sections.")}{all.some((a) => a.kind === "flatpak" && a.tvInstall) && " " + tr("Apps from Flathub: OK installs them first.")}</p>
      </div>
      {!sections.length && <p className="py-10 text-[26px] text-white/60">{tr("No app matches this search.")}</p>}
      <div className="space-y-10">
        {sections.map((sec, s) => (
          <section key={sec.key}>
            <h2 className="mb-5 flex items-center gap-3 text-[28px] font-medium text-white/75">{sec.key === "other" && <Globe2 size={26} />}{sec.title}</h2>
            <div className="grid grid-cols-5 gap-x-8 gap-y-10">
              {sec.apps.map((a, i) => (
                <div key={a.id} ref={(el) => { if (el) refs.current.set(a.id, el); else refs.current.delete(a.id); }} className="flex flex-col items-center gap-3">
                  <AppTile app={a} selected={zone === "grid" && s === si && i === ii} onClick={() => { setZone("grid"); setPos([s, i]); if (appActions(a).length) setMenu(0); else if (a.kind !== "flatpak") send("add", a.id); }} />
                  <div className="flex items-center gap-2 text-[20px] text-white/70">
                    {a.busy ? <><RefreshCw size={20} className="animate-spin" />{busyLabel(a.busy)}</>
                      : a.inRow ? <><Check size={20} className="text-emerald-400" />{tr("On the home screen")}</>
                      : a.missing === "flatpak" ? <><Download size={20} />{a.tvInstall ? tr("Install") : tr("Not installed")}</>
                      : <><Plus size={20} />{tr("Add")}</>}
                    {a.proprietary && <Lock size={18} className="text-amber-300" />}
                    {a.drm && !info?.widevine && <ShieldAlert size={20} className="text-amber-400" />}
                    {a.gamepad && <Gamepad2 size={20} className="text-sky-300" />}
                  </div>
                </div>
              ))}
            </div>
          </section>
        ))}
      </div>
      {cur && (
        <div className="sticky bottom-0 mt-10 min-h-[120px] rounded-2xl bg-black/85 px-8 py-5 text-[22px] text-white/75 backdrop-blur">
          <div className="flex items-baseline gap-4">
            <span className="text-[26px] font-semibold text-white">{cur.name}</span>
            <span className="text-[20px] text-white/50">{groupLabel(cur.group)}</span>
          </div>
          {cur.drm && <p className="mt-1">{drmNote(!!info?.widevine)}</p>}
          {appNotes(cur).map((n) => <p key={n} className="mt-1">{n}</p>)}
          {cur.missing === "server" && <p className="mt-1">{tr("Enter the address of your server once in TV settings (web interface).")}</p>}
          {cur.missing === "install" && <p className="mt-1">{tr("Not installed yet: an administrator installs it from TV settings.")}</p>}
          {cur.kind === "flatpak" && <TvFlatpakNotes app={cur} />}
          {cur.kind === "android" && <p className="mt-1">{tr("Android apps are experimental. Netflix, Prime Video, Disney+ and similar usually refuse to run there: use their apps of this list.")}</p>}
          {menu >= 0 && (
            <div className="mt-4 flex gap-4">
              {actions.map((a, i) => (
                <button key={a} onClick={() => act(a, cur)}
                  className={cx("flex items-center gap-2 rounded-xl px-5 py-3 text-[22px]", menu === i ? "bg-white text-black" : "bg-white/10")}>
                  {a === "left" ? <ChevronLeft size={22} /> : a === "right" ? <ChevronRight size={22} /> : a === "add" ? <Plus size={22} /> : a === "install" ? <Download size={22} /> : a === "update" ? <RefreshCw size={22} /> : <Trash2 size={22} />}{label(a)}
                </button>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
