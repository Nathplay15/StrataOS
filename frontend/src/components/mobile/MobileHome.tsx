import { lazy, Suspense, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Activity, ArrowDown, ArrowUp, Check, ChevronRight, Database, DatabaseBackup, Globe, HardDrive, LayoutGrid, Pencil, Power, RefreshCcw, RefreshCw, Server, SlidersHorizontal, Settings2 } from "lucide-react";
import { api } from "../../lib/api";
import type { Me, Overview, SetupState, SystemInfo } from "../../lib/types";
import { ago, bytes, cx, duration, pct } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { fetchStats } from "../../lib/stats";
import { useUILevel } from "../../lib/uilevel";
import { appById, appsFor, AppIcon, pathOfApp, type AppDef } from "../../desktop/apps";
import { useOpenPage } from "../AppLink";
import { Button, Modal, Progress, Spinner, useUI } from "../ui";
import { StatusBanner, summary, SummaryIcon, toneText } from "../StatusBanner";
import { GettingStartedCard } from "../GettingStarted";
import { APPS_KEY, CARD_IDS, CARDS_KEY, ADMIN_CARDS, homeApps, homeCandidates, moveCard, readList, shownCards, toggleCard, togglePinned, writeList, type CardId } from "./homePrefs";

const Dashboard = lazy(() => import("../../pages/Dashboard"));
const StorageAssistant = lazy(() => import("../../pages/storage/StorageAssistant").then((m) => ({ default: m.StorageAssistant })));

// The "/" page on phones (< 768 px), like the home of a phone app: the NAS
// in one card (its state and free space; a tap shows more and the power
// buttons), the apps as a grid (the person picks which; the rest under "All
// apps"), then cards the person chooses and orders. The detailed overview
// of larger screens stays one tap away.

const CARD_LABELS: Record<CardId, string> = {
  storage: tr("Storage volumes"),
  protection: tr("Protection"),
  updates: tr("Updates"),
  access: tr("Access"),
  resources: tr("Resources"),
};

/** One app tile: the icon and the name under it. */
function Tile({ app, onClick, children, pinned }: { app?: AppDef; onClick: () => void; children?: ReactNode; pinned?: boolean }) {
  return (
    <button type="button" onClick={onClick} className="relative flex min-w-0 flex-col items-center gap-1.5 rounded-[var(--radius-ctl)] p-1 text-center outline-none focus-visible:ring-2 focus-visible:ring-accent" data-mobile-app={app?.id}>
      {app ? <AppIcon app={app} size={52} /> : children}
      <span className="w-full truncate text-[11.5px] leading-tight">{app ? app.title : tr("All apps")}</span>
      {pinned !== undefined && (
        <span className={cx("absolute right-1 top-0 flex h-5 w-5 items-center justify-center rounded-full border-2 border-panel", pinned ? "bg-accent text-white" : "bg-field text-transparent")} aria-hidden>
          <Check size={12} strokeWidth={3} />
        </span>
      )}
    </button>
  );
}

/** A card of the home: a title, a "More" link, the content. */
function HomeCard({ id, title, icon, more, onMore, children }: { id: CardId; title: string; icon: ReactNode; more?: string; onMore?: () => void; children: ReactNode }) {
  return (
    <section className="card p-4" aria-label={title} data-mobile-card={id}>
      <div className="mb-2.5 flex items-center gap-2">
        <span className="text-accent">{icon}</span>
        <h2 className="min-w-0 flex-1 truncate text-[13.5px] font-semibold">{title}</h2>
        {onMore && (
          <button type="button" onClick={onMore} className="flex shrink-0 items-center text-[12.5px] text-accent hover:underline">
            {more ?? tr("Open")}
            <ChevronRight size={14} />
          </button>
        )}
      </div>
      {children}
    </section>
  );
}

function ResourcesCard({ onMore }: { onMore?: () => void }) {
  const stats = useQuery({ queryKey: ["stats"], queryFn: fetchStats, refetchInterval: 5000 });
  const last = stats.data?.history.at(-1);
  return (
    <HomeCard id="resources" title={CARD_LABELS.resources} icon={<Activity size={16} />} onMore={onMore}>
      {!last ? <Spinner /> : (
        <div className="space-y-2.5 text-[12.5px]">
          <div>
            <div className="mb-1 flex justify-between"><span>{tr("Processor")}</span><span className="text-muted">{last.cpu.toFixed(0)} %</span></div>
            <Progress value={last.cpu} />
          </div>
          <div>
            <div className="mb-1 flex justify-between"><span>{tr("Memory")}</span><span className="text-muted">{bytes(last.memUsed)} / {bytes(last.memTotal)}</span></div>
            <Progress value={pct(last.memUsed, last.memTotal)} />
          </div>
        </div>
      )}
    </HomeCard>
  );
}

function Cards({ list, ov, admin, open }: { list: CardId[]; ov?: Overview; admin: boolean; open: (path: string) => void }) {
  const st = ov?.status;
  return (
    <>
      {list.map((id) => {
        switch (id) {
          case "storage": {
            const vols = (ov?.volumes ?? []).filter((v) => !v.usb);
            return (
              <HomeCard key={id} id={id} title={CARD_LABELS.storage} icon={<Database size={16} />} more={tr("Manage")} onMore={admin ? () => open("/storage/volumes") : undefined}>
                {!ov ? <Spinner /> : vols.length === 0 ? <div className="text-[12.5px] text-muted">{tr("No storage yet")}</div> : (
                  <div className="space-y-3">
                    {vols.map((v) => (
                      <div key={v.name} className="text-[12.5px]">
                        <div className="mb-1 flex justify-between gap-2"><span className="truncate font-medium">{v.name}</span><span className="shrink-0 text-muted">{tr("{0} free of {1}", bytes(v.free), bytes(v.total))}</span></div>
                        <Progress value={pct(v.used, v.total)} />
                      </div>
                    ))}
                  </div>
                )}
              </HomeCard>
            );
          }
          case "protection": {
            const p = st?.protection;
            const warn = !p?.tasks || !p.lastSuccess || !!p.notCounting?.length || p.copies < 3;
            return (
              <HomeCard key={id} id={id} title={CARD_LABELS.protection} icon={<DatabaseBackup size={16} />} more={p?.tasks ? tr("Open Backup") : tr("Set up a backup")} onMore={() => open("/backup")}>
                <div className={cx("text-[14px] font-semibold", warn ? "text-warn" : "text-ok")}>{!p?.tasks ? tr("No backup yet") : tr("{0} of 3 copies", p.copies)}</div>
                <div className="text-[12.5px] text-muted">{p?.lastSuccess ? tr("Last backup {0}", ago(p.lastSuccess)) : p?.tasks ? tr("No backup has worked yet") : tr("A copy on a USB disk, another NAS or the cloud")}</div>
              </HomeCard>
            );
          }
          case "updates": {
            const u = st?.updates ?? "uptodate";
            const text = { uptodate: tr("Up to date"), auto: tr("Installed automatically at night"), available: tr("Updates are ready to install"), restart: tr("A restart is needed"), failed: tr("The last update failed") }[u] ?? tr("Up to date");
            return (
              <HomeCard key={id} id={id} title={CARD_LABELS.updates} icon={<RefreshCw size={16} />} more={tr("Open Updates")} onMore={() => open("/system/updates")}>
                <div className={cx("text-[14px] font-semibold", u === "uptodate" || u === "auto" ? "text-ok" : "text-warn")}>{text}</div>
              </HomeCard>
            );
          }
          case "access": {
            const remote = st?.remote ?? [];
            return (
              <HomeCard key={id} id={id} title={CARD_LABELS.access} icon={<Globe size={16} />} more={tr("Open Remote access")} onMore={() => open("/system/remote")}>
                <div className="text-[14px] font-semibold">{tr("On your local network")}</div>
                <div className="text-[12.5px] text-muted">{remote.length ? tr("From outside: {0}", remote.map((r) => (r === "domain" ? tr("your domain name") : r)).join(", ")) : tr("Not reachable from outside")}</div>
              </HomeCard>
            );
          }
          case "resources":
            return <ResourcesCard key={id} onMore={admin ? () => open("/system/monitor") : undefined} />;
        }
      })}
    </>
  );
}

/** The NAS: its name, its state in words and its free space. */
function DeviceCard({ ov, info, onClick }: { ov?: Overview; info?: SystemInfo; onClick: () => void }) {
  const s = summary(ov?.status, !!ov && ov.volumes.filter((v) => !v.usb).length === 0);
  const sp = ov?.status?.space;
  const used = sp?.total ? pct(sp.total - sp.free, sp.total) : 0;
  const model = info ? [info.vendor, info.product].filter(Boolean).join(" ") : "";
  return (
    <button type="button" onClick={onClick} className="card block w-full p-4 text-left" data-mobile-device>
      <div className="flex items-center gap-3">
        <span className="flex h-12 w-12 shrink-0 items-center justify-center rounded-[var(--radius-ctl)] bg-accent-soft text-accent"><Server size={24} /></span>
        <div className="min-w-0 flex-1">
          <div className="truncate text-[16px] font-semibold">{info?.hostname ?? "NAS"}</div>
          <div className="truncate text-[12px] text-muted">{model || (info ? `StrataOS ${info.version}` : tr("Loading…"))}</div>
        </div>
        <ChevronRight size={18} className="shrink-0 text-muted" />
      </div>
      {s && (
        <div className={cx("mt-3 flex items-center gap-2 text-[13.5px] font-medium", toneText[s.tone])}>
          <SummaryIcon tone={s.tone} size={16} />
          <span className="min-w-0 truncate">{s.title}</span>
        </div>
      )}
      {s?.tone === "ok" && s.cause && <div className="mt-1 text-[12.5px] text-muted" data-status-note>{s.cause}</div>}
      {!!sp?.total && (
        <div className="mt-3">
          <div className="mb-1 flex justify-between text-[12px] text-muted"><span>{tr("Space")}</span><span>{tr("{0} free of {1}", bytes(sp.free), bytes(sp.total))}</span></div>
          <Progress value={used} tone={used >= 95 ? "danger" : used >= 85 ? "warn" : "ok"} />
        </div>
      )}
    </button>
  );
}

/** More about the NAS, and its power buttons for administrators. */
function DeviceSheet({ open, onClose, ov, info, admin, go }: { open: boolean; onClose: () => void; ov?: Overview; info?: SystemInfo; admin: boolean; go: (path: string) => void }) {
  const { confirm } = useUI();
  const power = async (action: "reboot" | "poweroff") => {
    const ok = await confirm({ title: action === "reboot" ? tr("Restart the NAS?") : tr("Shut down the NAS?"), text: tr("Shares and applications will be interrupted."), danger: true, confirm: action === "reboot" ? tr("Restart") : tr("Shut down") });
    if (ok) await api.post(`/api/system/power/${action}`);
  };
  const monitor = appById("monitor");
  const control = appById("control");
  const row = "flex w-full items-center gap-3 rounded-[var(--radius-ctl)] px-3 py-2.5 text-left text-[13.5px] hover:bg-field";
  return (
    <Modal open={open} onClose={onClose} title={info?.hostname ?? "NAS"}>
      <div className="space-y-4">
        {info && (
          <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-[13px]">
            {[
              [tr("Model"), [info.vendor, info.product].filter(Boolean).join(" ") || "—"],
              ["StrataOS", info.version],
              [tr("Processor"), info.cpuModel],
              [tr("Memory"), bytes(info.memTotal)],
            ].map(([k, v]) => (
              <div key={k} className="min-w-0"><dt className="text-[12px] text-muted">{k}</dt><dd className="truncate">{v}</dd></div>
            ))}
            <div className="col-span-2 text-[12px] text-muted">{tr("{0} · active since {1}", info.hostname, duration(info.uptime))}</div>
          </dl>
        )}
        {ov && <StatusBanner ov={ov} onOpen={(p) => { onClose(); go(p); }} />}
        {admin && (
          <div className="-mx-1">
            {monitor && <button type="button" className={row} onClick={() => { onClose(); go("/system/monitor"); }}><Activity size={17} className="text-accent" />{monitor.title}</button>}
            {control && <button type="button" className={row} onClick={() => { onClose(); go(pathOfApp("control") ?? "/system/settings"); }}><SlidersHorizontal size={17} className="text-accent" />{control.title}</button>}
            <button type="button" className={row} onClick={() => { onClose(); power("reboot"); }}><RefreshCcw size={17} className="text-accent" />{tr("Restart")}</button>
            <button type="button" className={cx(row, "text-danger")} onClick={() => { onClose(); power("poweroff"); }}><Power size={17} />{tr("Shut down")}</button>
          </div>
        )}
      </div>
    </Modal>
  );
}

/** Every app; in edit mode a tap puts it on the home screen or takes it off. */
function AllApps({ open, onClose, apps, pinned, setPinned, go }: { open: boolean; onClose: () => void; apps: AppDef[]; pinned: string[]; setPinned: (l: string[]) => void; go: (app: AppDef) => void }) {
  const [edit, setEdit] = useState(false);
  const close = () => { setEdit(false); onClose(); };
  return (
    <Modal open={open} onClose={close} title={tr("All apps")} footer={<Button variant={edit ? "primary" : "secondary"} icon={edit ? <Check size={14} /> : <Pencil size={14} />} onClick={() => setEdit(!edit)}>{edit ? tr("Done") : tr("Apps on the home screen")}</Button>}>
      {edit && <p className="mb-3 text-[12.5px] text-muted">{tr("Tap an app to show it on the home screen or to take it off.")}</p>}
      <div className="grid grid-cols-4 gap-x-1 gap-y-4">
        {apps.map((a) => {
          const on = pinned.includes(a.id);
          return <Tile key={a.id} app={a} pinned={edit ? on : undefined} onClick={() => (edit ? setPinned(togglePinned(pinned, a.id, !on)) : (close(), go(a)))} />;
        })}
      </div>
    </Modal>
  );
}

/** Which cards follow the apps, in which order. */
function ManageCards({ open, onClose, list, setList, admin }: { open: boolean; onClose: () => void; list: CardId[]; setList: (l: CardId[]) => void; admin: boolean }) {
  const all = [...list, ...CARD_IDS.filter((id) => !list.includes(id) && (admin || !ADMIN_CARDS.has(id)))];
  return (
    <Modal open={open} onClose={onClose} title={tr("Home cards")} footer={<Button variant="primary" onClick={onClose}>{tr("Done")}</Button>}>
      <ul className="space-y-1">
        {all.map((id) => {
          const on = list.includes(id);
          return (
            <li key={id} className="flex items-center gap-2 rounded-[var(--radius-ctl)] px-2 py-1.5">
              <label className="flex min-w-0 flex-1 items-center gap-3 text-[13.5px]">
                <input type="checkbox" className="h-4 w-4 accent-[var(--accent)]" checked={on} onChange={(e) => setList(toggleCard(list, id, e.target.checked))} />
                <span className="truncate">{CARD_LABELS[id]}</span>
              </label>
              {on && <>
                <Button size="sm" variant="ghost" icon={<ArrowUp size={14} />} title={tr("Move up")} aria-label={`${tr("Move up")}: ${CARD_LABELS[id]}`} disabled={list.indexOf(id) === 0} onClick={() => setList(moveCard(list, id, -1))} />
                <Button size="sm" variant="ghost" icon={<ArrowDown size={14} />} title={tr("Move down")} aria-label={`${tr("Move down")}: ${CARD_LABELS[id]}`} disabled={list.indexOf(id) === list.length - 1} onClick={() => setList(moveCard(list, id, 1))} />
              </>}
            </li>
          );
        })}
      </ul>
    </Modal>
  );
}

export function MobileHome({ me, ov }: { me: Me; ov?: Overview }) {
  const admin = me.role === "admin";
  const ui = useUILevel(me);
  const openPage = useOpenPage();
  const { toast } = useUI();
  const info = useQuery({ queryKey: ["sysinfo"], queryFn: () => api.get<SystemInfo>("/api/system/info"), refetchInterval: 60000 });
  const apps = homeCandidates(appsFor(ui, admin).filter((a) => pathOfApp(a.id)).map((a) => a.id)).map((id) => appById(id)!).filter(Boolean);
  const [savedApps, setSavedApps] = useState(() => readList(APPS_KEY));
  const [savedCards, setSavedCards] = useState(() => readList(CARDS_KEY));
  const pinned = homeApps(savedApps, apps.map((a) => a.id));
  const cards = shownCards(savedCards, admin);
  const [sheet, setSheet] = useState<"" | "device" | "apps" | "cards">("");
  const [full, setFull] = useState(false);
  const [guided, setGuided] = useState(false);
  const setPinned = (l: string[]) => { writeList(APPS_KEY, l); setSavedApps(l); };
  const setCards = (l: CardId[]) => { writeList(CARDS_KEY, l); setSavedCards(l); };
  const go = (a: AppDef) => { const p = pathOfApp(a.id); if (p) openPage(p); };
  // Storage from the getting-started list: the wizard again if it was postponed, else the guided assistant.
  const onStorage = me.setup?.postponed
    ? () => api.put<SetupState>("/api/setup/progress", { postponed: false }).then((x) => window.dispatchEvent(new CustomEvent("strata:setup", { detail: x })), (e: Error) => toast(e.message, "error"))
    : () => setGuided(true);

  if (full) {
    return (
      <div>
        <button type="button" onClick={() => setFull(false)} className="mb-3 flex items-center gap-1 text-[13px] text-accent hover:underline">
          <LayoutGrid size={15} /> {tr("Back to the home screen")}
        </button>
        <Suspense fallback={<Spinner />}><Dashboard me={me} /></Suspense>
      </div>
    );
  }
  return (
    <div className="space-y-4" data-mobile-home>
      <DeviceCard ov={ov} info={info.data} onClick={() => setSheet("device")} />
      {admin && <GettingStartedCard onStorage={onStorage} />}
      <section aria-label={tr("Apps")} className="card px-2 py-3">
        <div className="grid grid-cols-4 gap-x-1 gap-y-3">
          {pinned.map((id) => appById(id)).filter((a): a is AppDef => !!a).map((a) => <Tile key={a.id} app={a} onClick={() => go(a)} />)}
          <Tile onClick={() => setSheet("apps")}>
            <span className="flex h-[52px] w-[52px] items-center justify-center rounded-[14px] bg-field text-muted"><LayoutGrid size={24} /></span>
          </Tile>
        </div>
      </section>
      <Cards list={cards} ov={ov} admin={admin} open={openPage} />
      <div className="flex flex-wrap items-center justify-center gap-x-5 gap-y-2 pb-2 text-[12.5px]">
        <button type="button" onClick={() => setSheet("cards")} className="flex items-center gap-1.5 text-accent hover:underline"><Settings2 size={14} /> {tr("Home cards")}</button>
        <button type="button" onClick={() => setFull(true)} className="flex items-center gap-1.5 text-accent hover:underline"><HardDrive size={14} /> {tr("Detailed overview")}</button>
      </div>
      <DeviceSheet open={sheet === "device"} onClose={() => setSheet("")} ov={ov} info={info.data} admin={admin} go={openPage} />
      <AllApps open={sheet === "apps"} onClose={() => setSheet("")} apps={apps} pinned={pinned} setPinned={setPinned} go={go} />
      <ManageCards open={sheet === "cards"} onClose={() => setSheet("")} list={cards} setList={setCards} admin={admin} />
      {guided && <Suspense fallback={null}><StorageAssistant onClose={() => setGuided(false)} /></Suspense>}
    </div>
  );
}
