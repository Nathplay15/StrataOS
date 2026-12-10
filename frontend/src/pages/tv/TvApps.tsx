import { useEffect, useRef, useState } from "react";
import { Check, ChevronLeft, ChevronRight, Plus, ShieldAlert, Trash2 } from "lucide-react";
import { cx } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { gridMove, useTvKeys } from "./keys";

/** An app of the TV home screen (GET /api/tv/apps). */
export interface TvApp {
  id: string; name: string; kind: string; color: string; text: string; drm: boolean; countries: string[];
  inRow: boolean; hidden: string[]; server: string; local: boolean; missing: string; package: string;
}
export interface TvAppsInfo { row: TvApp[]; catalog: TvApp[]; widevine: boolean; android: boolean; app: string }

/** The tile of an app: its name on its own colours (no logo is shipped). */
export function AppTile({ app, selected, small, onClick }: { app: Pick<TvApp, "name" | "color" | "text" | "kind">; selected?: boolean; small?: boolean; onClick?: () => void }) {
  return (
    <button onClick={onClick} style={{ background: app.color, color: app.text }}
      className={cx("relative flex shrink-0 items-center justify-center overflow-hidden rounded-2xl font-semibold tracking-tight shadow-lg transition",
        small ? "h-[54px] w-[96px] rounded-lg text-[13px]" : "h-[150px] w-[266px] text-[34px]",
        selected ? "z-10 scale-110 ring-4 ring-white" : "opacity-90")}>
      <span className="px-3 text-center leading-tight">{app.name}</span>
      {app.kind === "android" && !small && <span className="absolute bottom-2 right-3 text-[14px] font-medium opacity-70">Android</span>}
    </button>
  );
}

/** What a DRM service needs, said plainly on the TV. */
export const drmNote = (widevine: boolean) => widevine
  ? tr("Protected video is on: in a browser this service plays at 720p at most.")
  : tr("This service needs protected video (Widevine), which is off: it may not play. An administrator can turn it on in TV settings.");

/** The TV's own app store: every app of the catalog, OK adds or removes it
 * from the home row; on an app of the row, ← → move it. */
export function TvStore({ info, active, onExit, send }: { info: TvAppsInfo | undefined; active: boolean; onExit: () => void; send: (op: string, id: string) => void }) {
  const apps = info?.catalog ?? [];
  const [sel, setSel] = useState(0);
  const [menu, setMenu] = useState<number>(-1); // the actions of an app of the row
  const refs = useRef(new Map<number, HTMLElement>());
  const COLS = 5;
  useEffect(() => { refs.current.get(sel)?.scrollIntoView({ block: "nearest" }); }, [sel]);
  const cur = apps[Math.min(sel, apps.length - 1)];
  const actions = cur?.inRow ? ["left", "right", "remove"] : [];
  useTvKeys((k) => {
    if (menu >= 0) {
      if (k === "left") { setMenu((m) => Math.max(0, m - 1)); return true; }
      if (k === "right") { setMenu((m) => Math.min(actions.length - 1, m + 1)); return true; }
      if (k === "ok" && cur) { send(actions[menu], cur.id); if (actions[menu] === "remove") setMenu(-1); return true; }
      if (k === "back" || k === "up" || k === "down") { setMenu(-1); return true; }
      return;
    }
    if (k === "back") { onExit(); return true; }
    if (k === "ok" && cur) {
      if (cur.inRow) setMenu(0);
      else send("add", cur.id);
      return true;
    }
    const n = gridMove(sel, k, COLS, apps.length);
    if (n !== sel) { setSel(n); return true; }
    if (k === "left" || k === "right" || k === "up" || k === "down") return true;
  }, active);
  const label = (a: string) => a === "left" ? tr("Move left") : a === "right" ? tr("Move right") : tr("Remove from the row");
  return (
    <div>
      <p className="mb-8 text-[24px] text-white/60">{tr("OK adds an app to the home screen. On an app already there: move it or remove it.")}</p>
      <div className="grid grid-cols-5 gap-x-8 gap-y-10">
        {apps.map((a, i) => (
          <div key={a.id} ref={(el) => { if (el) refs.current.set(i, el); else refs.current.delete(i); }} className="flex flex-col items-center gap-3">
            <AppTile app={a} selected={i === sel} onClick={() => { setSel(i); if (a.inRow) setMenu(0); else send("add", a.id); }} />
            <div className="flex items-center gap-2 text-[20px] text-white/70">
              {a.inRow ? <><Check size={20} className="text-emerald-400" />{tr("On the home screen")}</> : <><Plus size={20} />{tr("Add")}</>}
              {a.drm && !info?.widevine && <ShieldAlert size={20} className="text-amber-400" />}
            </div>
          </div>
        ))}
      </div>
      {cur && (
        <div className="mt-10 min-h-[120px] rounded-2xl bg-white/5 px-8 py-5 text-[22px] text-white/75">
          <div className="text-[26px] font-semibold text-white">{cur.name}</div>
          {cur.drm && <p className="mt-1">{drmNote(!!info?.widevine)}</p>}
          {cur.missing === "server" && <p className="mt-1">{tr("Enter the address of your server once in TV settings (web interface).")}</p>}
          {cur.missing === "install" && <p className="mt-1">{tr("Not installed yet: an administrator installs it from TV settings.")}</p>}
          {cur.kind === "android" && <p className="mt-1">{tr("Android apps are experimental. Netflix, Prime Video, Disney+ and similar usually refuse to run there: use their apps of this list.")}</p>}
          {menu >= 0 && (
            <div className="mt-4 flex gap-4">
              {actions.map((a, i) => (
                <button key={a} onClick={() => { send(a, cur.id); if (a === "remove") setMenu(-1); }}
                  className={cx("flex items-center gap-2 rounded-xl px-5 py-3 text-[22px]", menu === i ? "bg-white text-black" : "bg-white/10")}>
                  {a === "left" ? <ChevronLeft size={22} /> : a === "right" ? <ChevronRight size={22} /> : <Trash2 size={22} />}{label(a)}
                </button>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
