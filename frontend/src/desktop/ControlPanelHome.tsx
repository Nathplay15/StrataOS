import { useMemo, useState } from "react";
import { Search, Settings2 } from "lucide-react";
import type { Me } from "../lib/types";
import { tr } from "../lib/i18n";
import { cx } from "../lib/format";
import { errorDetail } from "../lib/api";
import { revealElement } from "../lib/intent";
import { shown, useSetUILevel, useUILevel } from "../lib/uilevel";
import { Switch, useUI } from "../components/ui";
import { useOpenPage } from "../components/AppLink";
import { CARD_PLACE } from "../pages/system/cp/places";
import { requestTab } from "../pages/system/cp/tabs";
import { appById, type Section } from "./apps";
import { useWM } from "./wm";

// Home of the Control Panel: a search field, the "Show advanced features"
// switch, then the modules as a grid of icons by group. Simple mode lists
// the essentials; the switch adds the advanced modules. Works in a window
// (opens the module in it) and as a page (opens its route).

/** The Settings cards, findable by their title from the home's search. */
const CARDS: [string, string][] = [
  ["settings-advanced-features", tr("Show advanced features")],
  ["settings-experimental", tr("Experimental features")],
  ["settings-time", tr("Date and time")],
  ["settings-email", tr("Alerts by e-mail")],
  ["settings-notifications", tr("Other channels and delivery")],
  ["settings-smb", tr("File sharing (SMB)")],
  ["settings-security", tr("Session duration (hours)")],
  ["settings-2fa", tr("Two-factor authentication for administrators")],
  ["settings-https", tr("HTTPS certificate")],
  ["settings-sso", tr("Sign-in with an identity provider (OpenID Connect)")],
  ["settings-performance", tr("Performance")],
  ["settings-hdmi", tr("HDMI output (TV)")],
  ["settings-console", tr("Console screen")],
  ["settings-tv-apps", tr("Apps on the TV")],
  ["settings-tv-profiles", tr("Family profiles on the TV")],
  ["settings-tv-cec", tr("TV remote (HDMI-CEC)")],
  ["settings-tv-saver", tr("TV screen saver")],
  ["settings-configbackup", tr("Configuration backup")],
  ["settings-components", tr("Components")],
  ["settings-monitoring", tr("Monitoring (Prometheus, Grafana)")],
  ["settings-assistant", tr("Assistant (AI)")],
  ["settings-stt", tr("Speech to text")],
  ["settings-subtitles", tr("Subtitles (OpenSubtitles)")],
  ["settings-office", tr("Office documents (OnlyOffice)")],
];

const fold = (s: string) => s.normalize("NFD").replace(/[̀-ͯ]/g, "").toLowerCase();

export default function ControlPanelHome({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const wm = useWM();
  const openPage = useOpenPage();
  const [q, setQ] = useState("");
  const sections = useMemo(() => (appById("control")?.sections ?? []).filter((s) => !s.hidden && shown(ui, s)), [ui]);

  const open = (s: Section) => (wm ? wm.setSection("control", s.id) : openPage(s.path));
  const openCard = (id: string) => {
    const p = CARD_PLACE[id];
    const s = sections.find((x) => x.id === p?.module) ?? appById("control")?.sections?.find((x) => x.id === p?.module);
    if (p?.tab) requestTab(p.module, p.tab);
    if (s) open(s);
    revealElement(id);
  };

  const needle = fold(q.trim());
  const groups: { name: string; items: Section[] }[] = [];
  for (const s of sections) {
    if (needle && !fold(s.label).includes(needle) && !fold(s.group ?? "").includes(needle)) continue;
    const name = s.group ?? "";
    const g = groups.find((x) => x.name === name);
    if (g) g.items.push(s);
    else groups.push({ name, items: [s] });
  }
  const cards = needle ? CARDS.filter(([id, label]) => fold(label).includes(needle) && (CARD_PLACE[id]?.module === "home" || sections.some((s) => s.id === CARD_PLACE[id]?.module))) : [];

  return (
    <div data-cp-home className="mx-auto max-w-5xl">
      <div className="mb-6 flex flex-wrap items-center gap-3">
        <div className="relative min-w-48 flex-1 sm:mx-auto sm:max-w-md">
          <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
          <input type="search" className="input w-full !pl-9" value={q} onChange={(e) => setQ(e.target.value)}
            placeholder={tr("Search the Control Panel")} aria-label={tr("Search the Control Panel")} />
        </div>
        <AdvancedSwitch me={me} />
      </div>

      {cards.length > 0 && (
        <section className="mb-6" data-cp-group="settings">
          <h3 className="mb-2 text-[12px] font-semibold uppercase tracking-wide text-muted">{tr("Settings")}</h3>
          <div className="flex flex-wrap gap-2">
            {cards.map(([id, label]) => (
              <button key={id} onClick={() => openCard(id)} className="inline-flex items-center gap-2 rounded-[var(--radius-ctl)] bg-field px-3 py-1.5 text-[13px] hover:bg-field-hover">
                <Settings2 size={14} className="text-accent" /> {label}
              </button>
            ))}
          </div>
        </section>
      )}

      {groups.map((g) => (
        <section key={g.name} className="mb-6" data-cp-group={g.name}>
          {g.name && <h3 className="mb-2 text-[12px] font-semibold uppercase tracking-wide text-muted">{g.name}</h3>}
          <div className="grid grid-cols-[repeat(auto-fill,minmax(7.25rem,1fr))] gap-2">
            {g.items.map((s) => (
              <button key={s.id} data-cp-module={s.id} onClick={() => open(s)}
                className="group flex flex-col items-center gap-2 rounded-[var(--radius-card)] px-2 py-3 text-center text-[12.5px] leading-tight transition hover:bg-field focus-visible:bg-field">
                <span className={cx("flex h-12 w-12 items-center justify-center rounded-[var(--radius-card)] bg-accent/10 text-accent [&_svg]:h-6 [&_svg]:w-6", s.level === "advanced" && "bg-field text-muted")}>{s.icon}</span>
                <span className="line-clamp-2">{s.label}</span>
              </button>
            ))}
          </div>
        </section>
      ))}

      {groups.length === 0 && cards.length === 0 && <p className="py-10 text-center text-[13px] text-muted">{tr("Nothing matches this search.")}</p>}
    </div>
  );
}

/** Top-right of the home: simple mode or every feature (administrators). */
function AdvancedSwitch({ me }: { me: Me }) {
  const ui = useUILevel(me);
  const set = useSetUILevel();
  const { toast } = useUI();
  const [busy, setBusy] = useState(false);
  if (me.role !== "admin") return null;
  const toggle = async (advanced: boolean) => {
    setBusy(true);
    try {
      await set(advanced);
      toast(advanced ? tr("Advanced features shown") : tr("Simple mode: advanced features hidden"));
    } catch (e) {
      toast((e as Error).message, "error", errorDetail(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div id="settings-advanced-features" data-cp-advanced className="shrink-0 rounded-[var(--radius-ctl)] bg-field px-3 py-2 text-[13px]">
      <Switch checked={ui.level === "advanced"} disabled={busy} onChange={toggle} label={tr("Show advanced features")} />
    </div>
  );
}
