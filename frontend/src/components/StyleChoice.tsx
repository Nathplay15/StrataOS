import { Check } from "lucide-react";
import { cx } from "../lib/format";
import { tr } from "../lib/i18n";

// The two styles of the interface, each with a small picture of it: chosen
// at setup (Setup.tsx, last step) and changed in Appearance.

export type Style = "desktop" | "classic";

/** A tiny desktop: wallpaper, top bar, icons and two windows. */
function DesktopPicture() {
  return (
    <div className="relative h-28 overflow-hidden rounded-t-[14px] p-2" style={{ background: "linear-gradient(140deg, #3b4cca, #7c3aed 55%, #db2777)" }} aria-hidden>
      <div className="absolute inset-x-0 top-0 h-3 bg-white/60" />
      <div className="absolute left-2 top-5 grid gap-1.5">
        {["#f59e0b", "#14b8a6", "#ec4899"].map((c) => <span key={c} className="block h-3.5 w-3.5 rounded" style={{ background: c }} />)}
      </div>
      <div className="absolute left-9 top-6 h-14 w-24 rounded-md bg-white/90 shadow-lg"><div className="h-2.5 rounded-t-md bg-slate-300" /></div>
      <div className="absolute left-24 top-11 h-14 w-28 rounded-md bg-white shadow-xl"><div className="h-2.5 rounded-t-md bg-slate-400" /><div className="m-1.5 h-1.5 w-16 rounded bg-slate-200" /><div className="mx-1.5 h-1.5 w-12 rounded bg-slate-200" /></div>
    </div>
  );
}

/** A tiny page: side menu and cards. */
function ClassicPicture() {
  return (
    <div className="flex h-28 overflow-hidden rounded-t-[14px] bg-slate-100" aria-hidden>
      <div className="w-12 space-y-1.5 bg-white p-2">
        {[0, 1, 2, 3].map((i) => <span key={i} className={cx("block h-1.5 rounded", i === 0 ? "bg-blue-500" : "bg-slate-200")} />)}
      </div>
      <div className="flex-1 space-y-1.5 p-2">
        <span className="block h-2 w-16 rounded bg-slate-300" />
        <div className="grid grid-cols-2 gap-1.5">
          {[0, 1, 2, 3].map((i) => <span key={i} className="block h-7 rounded-md bg-white shadow-sm" />)}
        </div>
      </div>
    </div>
  );
}

/** The two cards; value is the style shown as chosen. */
export function StyleChoice({ value, onChange }: { value: Style; onChange: (s: Style) => void }) {
  const opts: { id: Style; label: string; text: string; pic: React.ReactNode }[] = [
    { id: "desktop", label: tr("Desktop"), text: tr("Windows side by side, like Synology DSM or QNAP QTS. For a computer."), pic: <DesktopPicture /> },
    { id: "classic", label: tr("Simple"), text: tr("One page at a time with a menu, like an app. Always used on phones."), pic: <ClassicPicture /> },
  ];
  return (
    <div className="grid gap-3 sm:grid-cols-2" role="radiogroup" aria-label={tr("Style of the interface")}>
      {opts.map((o) => {
        const on = value === o.id;
        return (
          <button key={o.id} type="button" role="radio" aria-checked={on} data-style={o.id} onClick={() => onChange(o.id)} className={cx("overflow-hidden rounded-2xl border-2 text-left transition", on ? "border-accent" : "border-line hover:border-accent/50")}>
            {o.pic}
            <div className="flex items-start gap-2 px-3 py-2.5">
              <div className="min-w-0 flex-1">
                <div className="text-[13.5px] font-medium">{o.label}</div>
                <div className="text-muted text-[12px]">{o.text}</div>
              </div>
              {on && <Check size={16} className="mt-0.5 shrink-0 text-accent" />}
            </div>
          </button>
        );
      })}
    </div>
  );
}
