import { lazy, Suspense, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { AppWindow, Box, Container, Cpu, Database, DatabaseBackup, FolderOpen, Globe, HardDrive, Images, Monitor, Package, RefreshCw, Share2, ShieldCheck, Sparkles, Thermometer } from "lucide-react";
import { AppLink, useOpenPage } from "../components/AppLink";
import { api } from "../lib/api";
import type { Me, Overview, SetupState, Stack, SystemInfo } from "../lib/types";
import { ago, bytes, cx, duration, num, pct, rate } from "../lib/format";
import { Button, Card, Empty, Health, PageHeader, Progress, Spinner, Stat, useUI } from "../components/ui";
import { AreaChart, Ring } from "../components/charts";
import { tr, srv, trn } from "../lib/i18n";
import { ReplaceLink } from "./storage/ReplaceDisk";
import { AlertKnownButton, KnownBadge } from "../components/AlertKnown";
import { StorageAssistant } from "./storage/StorageAssistant";
import { UpdateBadge, useDockerUpdates } from "./docker/updates";
import { fetchStats } from "../lib/stats";
import { shown, simpleMode, useUILevel } from "../lib/uilevel";
import { StatusBanner } from "../components/StatusBanner";
import { ConnectShare } from "../components/ConnectShare";
import { GettingStartedCard, useStartList } from "../components/GettingStarted";

const RemoteAssistant = lazy(() => import("./system/RemoteAssistant").then((m) => ({ default: m.RemoteAssistant })));

/** Why a backup is left out of the copies, in plain words. */
const notCountingWhy = (why: string) => ({
  "last run failed": tr("its last run failed"),
  "no recent success": tr("it has not worked for a while"),
  "disk not connected": tr("its disk is not connected"),
})[why] ?? srv(why);

/** Opens the first-run wizard again where it stopped. */
const resumeWizard = (onError: (e: Error) => void) => api.put<SetupState>("/api/setup/progress", { postponed: false })
  .then((x) => window.dispatchEvent(new CustomEvent("strata:setup", { detail: x })), onError);

/** The first-run wizard was postponed and there is no data volume yet:
 *  one button opens it again where it stopped. */
function FinishSetup() {
  const { toast } = useUI();
  const resume = () => resumeWizard((e) => toast(e.message, "error"));
  return (
    <div className="card mb-5 flex flex-wrap items-center gap-3 px-5 py-4">
      <Sparkles size={20} className="shrink-0 text-accent" />
      <div className="min-w-0 flex-1">
        <div className="text-[14px] font-medium">{tr("Finish setting up your NAS")}</div>
        <div className="text-muted text-[12.5px]">{tr("No storage yet: choose the disks to use, then the shared folders and the alerts. It takes a few minutes.")}</div>
      </div>
      <Button variant="primary" onClick={resume}>{tr("Finish setting up")}</Button>
    </div>
  );
}

export default function Dashboard({ me }: { me: Me }) {
  const info = useQuery({ queryKey: ["sysinfo"], queryFn: () => api.get<SystemInfo>("/api/system/info"), refetchInterval: 30000 });
  const stats = useQuery({ queryKey: ["stats"], queryFn: fetchStats, refetchInterval: 5000 });
  const ov = useQuery({ queryKey: ["overview"], queryFn: () => api.get<Overview>("/api/system/overview"), refetchInterval: 15000 });

  const h = stats.data?.history ?? [];
  const last = h[h.length - 1];
  const i = info.data;
  const o = ov.data;
  const hottest = i?.temps.reduce((m, t) => Math.max(m, t.value), 0) ?? 0;
  const [guided, setGuided] = useState(false);
  const { toast } = useUI();
  const resumeSetup = () => resumeWizard((e) => toast(e.message, "error"));
  // The getting-started list replaces the "Finish setting up" card while it is shown.
  const start = useStartList(me.role === "admin");
  const admin = me.role === "admin";
  const ui = useUILevel(me);
  // Simple mode: the answer and the four cards; the resources, the kernel
  // and the I/O charts are in the Monitor (and here in advanced mode).
  const simple = simpleMode(ui);
  const openPage = useOpenPage();
  if (!admin) return <UserHome me={me} ov={o} />;

  return (
    <div>
      <PageHeader title={tr("Hello {0}", me.fullName || me.username)} subtitle={i ? (simple ? tr("{0} · active since {1}", i.hostname, duration(i.uptime)) : tr("{0} · {1} · active since {2}", i.hostname, i.os, duration(i.uptime))) : tr("Loading…")} />

      {o && <StatusBanner ov={o} onOpen={openPage} extra={(it) => {
        const a = o.alerts.find((x) => x.message === it.key);
        if (!a) return null;
        return <>
          <KnownBadge alert={a} />
          {admin && <AlertKnownButton alert={a} />}
          {a.replace && admin && <ReplaceLink sel={a.replace}><span className="shrink-0 rounded-lg border border-current px-2.5 py-1 text-[12.5px] font-medium">{tr("Replace the disk")}</span></ReplaceLink>}
        </>;
      }} />}

      {me.role === "admin" && <GettingStartedCard onStorage={me.setup?.postponed ? resumeSetup : () => setGuided(true)} />}
      {me.role === "admin" && me.setup?.postponed && o && o.volumes.length === 0 && !start.data?.show && <FinishSetup />}
      {guided && <StorageAssistant onClose={() => setGuided(false)} />}

      {o?.status && <HomeCards ov={o} />}
      {!simple && (
        <div className="@container"><div className="mb-5 grid gap-4 @xl:grid-cols-2 @4xl:grid-cols-4">
          <Stat label={tr("Disks")} value={o?.disks ?? "—"} sub={o ? [trn(o.volumes.length, "{0} volume", "{0} volumes"), o.raids ? trn(o.raids, "{0} RAID array", "{0} RAID arrays") : "", o.pools ? trn(o.pools, "{0} ZFS pool", "{0} ZFS pools") : ""].filter(Boolean).join(" · ") : undefined} icon={<HardDrive size={20} />} />
          <Stat label={tr("Shares")} value={o?.shares ?? "—"} sub={trn(o?.users ?? 0, "{0} user", "{0} users")} icon={<Share2 size={20} />} tone="ok" />
          <Stat label={tr("Containers")} value={o ? `${o.containers.running}/${o.containers.total}` : "—"} sub={tr("running")} icon={<Container size={20} />} tone="accent" />
          <Stat label={tr("Max temperature")} value={hottest ? `${hottest.toFixed(0)} °C` : "—"} sub={i?.cpuModel} icon={<Thermometer size={20} />} tone={hottest > 80 ? "danger" : hottest > 65 ? "warn" : "ok"} />
        </div></div>
      )}

      {me.role === "admin" && <AppsCard me={me} />}
      {me.role === "admin" && <SecurityCard simple={simple} />}

      {!simple && <div className="@container"><div className="grid gap-5 @4xl:grid-cols-3">
        <Card title={tr("Resources")} className="@4xl:col-span-1">
          {!last ? (
            <Spinner />
          ) : (
            <div className="flex flex-wrap justify-around gap-6 py-2">
              <Ring value={last.cpu} label={tr("Processor")} sub={tr("{0} cores · load {1}", i?.cores ?? "?", (i ? num(i.load[0], 2) : "—"))} />
              <Ring value={pct(last.memUsed, last.memTotal)} label={tr("Memory")} sub={`${bytes(last.memUsed)} / ${bytes(last.memTotal)}`} color="var(--accent-2)" />
            </div>
          )}
        </Card>
        <Card title={tr("Network activity")} className="@4xl:col-span-2">
          <AreaChart
            height={150}
            format={rate}
            series={[
              { label: tr("Receive"), color: "var(--accent)", values: h.map((s) => s.netRx) },
              { label: tr("Transmit"), color: "var(--accent-2)", values: h.map((s) => s.netTx) },
            ]}
          />
        </Card>
        <Card title={tr("Processor")} className="@4xl:col-span-2">
          <AreaChart height={150} max={100} format={(v) => `${v.toFixed(0)} %`} series={[{ label: "CPU", color: "var(--accent)", values: h.map((s) => s.cpu) }]} />
        </Card>
        <Card title={tr("Disks (I/O)")}>
          <AreaChart
            height={150}
            format={rate}
            series={[
              { label: tr("Read"), color: "var(--ok)", values: h.map((s) => s.diskRead) },
              { label: tr("Write"), color: "var(--warn)", values: h.map((s) => s.diskWrite) },
            ]}
          />
        </Card>
      </div></div>}

      <Card title={tr("Storage volumes")} className="mt-5" actions={me.role === "admin" && <AppLink to="/storage/volumes" className="text-accent text-[13px]">{tr("Manage")}</AppLink>}>
        {!o ? (
          <Spinner />
        ) : o.volumes.length === 0 ? (
          <Empty icon={<Database size={22} />} title={tr("No storage yet")} text={tr("Choose the disks to use: StrataOS recommends protection against a disk failure and shows the usable space.")} action={me.role === "admin" && <div className="flex flex-wrap justify-center gap-2"><Button variant="primary" onClick={() => setGuided(true)}>{tr("Create storage")}</Button><AppLink to="/storage/volumes" className="text-accent self-center text-[13px]">{tr("Advanced options")}</AppLink></div>} />
        ) : (
          <div className="@container"><div className="grid gap-4 @2xl:grid-cols-2 @4xl:grid-cols-3">
            {o.volumes.map((v) => {
              const p = pct(v.used, v.total);
              return (
                <div key={v.name} className="rounded-xl border border-line bg-panel-2 p-4">
                  <div className="mb-3 flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Database size={17} className="text-accent" />
                      <div className="min-w-0">
                        <div className="truncate font-medium">{v.name}</div>
                        {!simple && <div className="text-muted text-[11.5px]">{v.kind.toUpperCase()} · {v.mountPoint}</div>}
                        {v.usb && <div className="text-muted text-[11.5px]">{tr("USB disk — for backups")}</div>}
                      </div>
                    </div>
                    <Health value={v.health} />
                  </div>
                  <Progress value={p} />
                  <div className="mt-2 flex justify-between text-[12px] text-muted">
                    <span>{bytes(v.used)} {" "}{tr("used")}</span>
                    <span>{bytes(v.free)} {" "}{tr("free on")}{" "}{bytes(v.total)}</span>
                  </div>
                </div>
              );
            })}
          </div></div>
        )}
      </Card>

      {i && !simple && (
        <Card title={tr("System")} className="mt-5">
          <div className="@container"><dl className="grid gap-x-8 gap-y-3 text-[13px] @xl:grid-cols-2 @4xl:grid-cols-4">
            {[
              [tr("Hardware"), [i.vendor, i.product].filter(Boolean).join(" ") || "—"],
              [tr("Processor"), i.cpuModel],
              [tr("Kernel"), i.kernel],
              [tr("Zone"), i.timezone],
              [tr("Memory"), bytes(i.memTotal)],
              [tr("Swap"), `${bytes(i.swapTotal - i.swapFree)} / ${bytes(i.swapTotal)}`],
              [tr("Load"), i.load.map((l) => num(l, 2)).join(" · ")],
              ["StrataOS", i.version],
            ].map(([k, v]) => (
              <div key={k}>
                <dt className="text-muted text-[12px]">{k}</dt>
                <dd className="truncate">{v}</dd>
              </div>
            ))}
          </dl></div>
          {i.temps.length > 0 && (
            <div className="mt-4 flex flex-wrap gap-2 border-t border-line pt-4">
              {i.temps.slice(0, 12).map((t, k) => (
                <span key={k} className="flex items-center gap-1.5 rounded-lg bg-panel-2 px-2.5 py-1 text-[12px]">
                  <Cpu size={13} className="text-muted" /> {t.label} <b>{t.value.toFixed(0)}°C</b>
                </span>
              ))}
            </div>
          )}
        </Card>
      )}
    </div>
  );
}

type AdvisorRun = { score: number; time: string; items: { id: string; title: string; severity: string; ignored?: boolean }[] };

function SecurityCard({ simple }: { simple: boolean }) {
  const { data } = useQuery({
    queryKey: ["advisor"],
    queryFn: (): Promise<AdvisorRun> => api.get("/api/security/advisor"),
    // The NAS redoes the checks when a setting they read changed.
    staleTime: 30000,
  });
  // A new NAS (getting-started list shown): a to-do list, not a grade.
  const start = useStartList(true);
  if (!data) return null;
  const active = data.items.filter((i) => !i.ignored);
  const todo = active.filter((i) => i.severity === "high" || i.severity === "medium");
  const gaps = todo.length;
  if (start.data?.show) {
    return (
      <Card title={tr("Security")} className="mt-5" actions={<AppLink to="/system/security" className="text-accent text-[13px]">{tr("Open the security advisor →")}</AppLink>}>
        {gaps === 0 ? (
          <div className="flex items-center gap-2 text-[13.5px] text-ok"><ShieldCheck size={18} />{tr("Nothing to improve: every check passes.")}</div>
        ) : (
          <AppLink to="/system/security" className="block">
            <div className="text-[15px] font-medium">{tr("To do to start well ({0})", gaps)}</div>
            <ul className="mt-2 space-y-1 text-[12.5px] text-muted">
              {todo.slice(0, 3).map((i) => <li key={i.id} className="flex items-start gap-2"><span className="mt-[7px] h-1.5 w-1.5 shrink-0 rounded-full bg-accent" />{srv(i.title)}</li>)}
              {gaps > 3 && <li className="pl-3.5">{tr("and {0} more", gaps - 3)}</li>}
            </ul>
          </AppLink>
        )}
      </Card>
    );
  }
  if (simple) {
    // No grade in simple mode: tips, red only for what is really urgent.
    const urgent = active.some((i) => i.severity === "high");
    return (
      <Card title={tr("Security")} className="mt-5" actions={<AppLink to="/system/security" className="text-accent text-[13px]">{tr("Open the security advisor →")}</AppLink>}>
        {gaps === 0 ? (
          <div className="flex items-center gap-2 text-[13.5px] text-ok"><ShieldCheck size={18} />{tr("Nothing to improve: every check passes.")}</div>
        ) : (
          <AppLink to="/system/security" className="block">
            <div className={cx("text-[15px] font-medium", urgent ? "text-danger" : "text-warn")}>{trn(gaps, "{0} tip to better protect your NAS", "{0} tips to better protect your NAS")}</div>
            <ul className="mt-2 space-y-1 text-[12.5px] text-muted">
              {todo.slice(0, 3).map((i) => <li key={i.id} className="flex items-start gap-2"><span className="mt-[7px] h-1.5 w-1.5 shrink-0 rounded-full bg-accent" />{srv(i.title)}</li>)}
              {gaps > 3 && <li className="pl-3.5">{tr("and {0} more", gaps - 3)}</li>}
            </ul>
          </AppLink>
        )}
      </Card>
    );
  }
  const grade = data.score >= 90 ? "A" : data.score >= 80 ? "B" : data.score >= 65 ? "C" : data.score >= 50 ? "D" : "F";
  const tone = data.score >= 85 ? "text-ok" : data.score >= 60 ? "text-warn" : "text-danger";
  return (
    <Card title={tr("Security")} className="mt-5" actions={<AppLink to="/system/security" className="text-accent text-[13px]">{tr("Open the security advisor →")}</AppLink>}>
      <AppLink to="/system/security" className="flex items-center gap-5">
        <span className={`flex h-16 w-16 shrink-0 items-center justify-center rounded-2xl bg-panel-2 text-[30px] font-bold ${tone}`}>{grade}</span>
        <div className="min-w-0">
          <div className="text-[15px] font-medium">{tr("Security score")} : {data.score}/100</div>
          <div className="text-[12.5px] text-muted">{gaps === 0 ? tr("Nothing to improve: every check passes.") : trn(gaps, "{0} point to improve", "{0} points to improve")}</div>
        </div>
      </AppLink>
    </Card>
  );
}

function AppsCard({ me }: { me: Me }) {
  // Simple mode without Docker in use: the App Center manages the applications.
  const manage = shown(useUILevel(me), { level: "advanced", feature: "docker" }) ? "/docker/stacks" : "/apps";
  const info = useQuery({ queryKey: ["docker-info"], queryFn: () => api.get<{ available: boolean; error?: string }>("/api/docker/info"), staleTime: 30000, refetchInterval: 60000 });
  const stacks = useQuery({ queryKey: ["stacks"], queryFn: () => api.get<Stack[]>("/api/docker/stacks"), refetchInterval: 8000, enabled: !!info.data?.available });
  const upd = useDockerUpdates();
  const list = stacks.data ?? [];
  return (
    <Card title={tr("Applications")} className="mt-5" actions={<AppLink to={manage} className="text-accent text-[13px]">{tr("Manage")}</AppLink>}>
      {info.isLoading ? (
        <Spinner />
      ) : !info.data?.available ? (
        <Empty icon={<Box size={22} />} title={tr("Docker Engine is not available")} text={info.data?.error ?? tr("Install Docker Engine to manage containers and applications.")} />
      ) : stacks.isLoading ? (
        <Spinner />
      ) : list.length === 0 ? (
        <Empty icon={<Package size={22} />} title={tr("No applications installed")} text={tr("Install an application from the App Center or deploy a Compose stack.")} action={<AppLink to="/apps" className="text-accent">{tr("Open the App Center →")}</AppLink>} />
      ) : (
        <div className="@container"><div className="grid gap-3 @2xl:grid-cols-2 @4xl:grid-cols-3">
          {list.map((s) => (
            <AppLink key={s.name} to={manage} className="block rounded-xl border border-line bg-panel-2 p-3.5 transition-colors hover:border-accent/40">
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 items-center gap-2.5">
                  <AppWindow size={17} className="shrink-0 text-accent" />
                  <div className="min-w-0">
                    <div className="truncate font-medium">{s.custom?.name || s.custom?.description || s.name}</div>
                    <div className="text-muted text-[11.5px]">{tr("{0} of {1} running", s.running, s.services)}</div>
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  {upd.data?.stacks?.[s.name] && <UpdateBadge />}
                  <Health value={s.status} />
                </div>
              </div>
            </AppLink>
          ))}
        </div></div>
      )}
    </Card>
  );
}

/** One of the four cards: a title, the answer in words, a link. */
function HomeCard({ icon, title, value, sub, tone = "ok", to, action, onAction, children }: { icon: React.ReactNode; title: string; value: React.ReactNode; sub?: React.ReactNode; tone?: "ok" | "warn" | "danger" | "muted"; to?: string; action?: string; onAction?: () => void; children?: React.ReactNode }) {
  return (
    <div className="card flex flex-col gap-1.5 p-4">
      <div className="flex items-center gap-2 text-[12.5px] font-medium text-muted"><span className="text-accent">{icon}</span>{title}</div>
      <div className={cx("text-[15px] font-semibold", tone === "warn" ? "text-warn" : tone === "danger" ? "text-danger" : tone === "muted" ? "text-muted" : "")}>{value}</div>
      {sub && <div className="text-muted text-[12.5px]">{sub}</div>}
      {children}
      {onAction && action ? <button type="button" onClick={onAction} className="mt-auto self-start pt-1 text-left text-[12.5px] text-accent hover:underline">{action}</button>
        : to && action && <AppLink to={to} className="mt-auto pt-1 text-[12.5px] text-accent">{action}</AppLink>}
    </div>
  );
}

/** Space, protection, updates and access, in plain words (administrators). */
function HomeCards({ ov }: { ov: Overview }) {
  const st = ov.status;
  const sp = st.space;
  const used = sp.total ? pct(sp.total - sp.free, sp.total) : 0;
  const p = st.protection;
  const remote = st.remote ?? [];
  const [assistant, setAssistant] = useState(false);
  const left = p?.notCounting ?? [];
  const updates: Record<string, [string, "ok" | "warn" | "danger" | "muted"]> = {
    uptodate: [tr("Up to date"), "ok"],
    auto: [tr("Installed automatically at night"), "ok"],
    available: [tr("Updates are ready to install"), "warn"],
    restart: [tr("A restart is needed"), "warn"],
    failed: [tr("The last update failed"), "warn"],
  };
  const [uText, uTone] = updates[st.updates ?? "uptodate"] ?? updates.uptodate;
  return (
    <div className="@container"><div className="mb-5 grid gap-4 @xl:grid-cols-2 @4xl:grid-cols-4">
      <HomeCard icon={<HardDrive size={16} />} title={tr("Space")} value={sp.total ? tr("{0} free of {1}", bytes(sp.free), bytes(sp.total)) : tr("No storage yet")} tone={!sp.total ? "muted" : used >= 95 ? "danger" : used >= 85 ? "warn" : "ok"} to="/storage/analyzer" action={tr("See what takes space")}>
        {sp.total > 0 && <Progress value={used} tone={used >= 95 ? "danger" : used >= 85 ? "warn" : "ok"} />}
      </HomeCard>
      {/* A backup that failed or whose disk is unplugged is not a copy: the
          card counts only the good ones and says which one does not count. */}
      <HomeCard icon={<DatabaseBackup size={16} />} title={tr("Protection")}
        value={!p?.tasks ? tr("No backup yet") : left.length ? trn(p.copies, "{0} good copy", "{0} good copies") : tr("{0} of 3 copies", p.copies)}
        sub={p?.lastSuccess ? tr("Last backup {0}", ago(p.lastSuccess)) : p?.tasks ? tr("No backup has worked yet") : tr("A copy on a USB disk, another NAS or the cloud")}
        tone={!p?.tasks || !p.lastSuccess || left.length ? "warn" : p.copies >= 3 ? "ok" : "warn"} to="/backup" action={p?.tasks ? tr("Open Backup") : tr("Set up a backup")}>
        {left.map((c) => <div key={c.name} className="text-warn text-[12.5px]" data-not-counting>{tr("“{0}” does not count: {1}", c.name, notCountingWhy(c.why))}</div>)}
      </HomeCard>
      <HomeCard icon={<RefreshCw size={16} />} title={tr("Updates")} value={uText} tone={uTone} to="/system/updates" action={tr("Open Updates")} />
      <HomeCard icon={<Globe size={16} />} title={tr("Access")} value={tr("On your local network")}
        sub={remote.length ? tr("From outside: {0}", remote.map((r) => (r === "domain" ? tr("your domain name") : r)).join(", ")) : tr("Not reachable from outside")}
        to="/system/remote" action={remote.length ? tr("Open Remote access") : tr("Access my NAS from outside")} onAction={remote.length ? undefined : () => setAssistant(true)} />
    </div>
    {assistant && <Suspense fallback={null}><RemoteAssistant open onClose={() => setAssistant(false)} /></Suspense>}
    </div>
  );
}

type MyShare = { name: string; path: string; writable: boolean };

/** The home of a plain user: their folders, how to open them on a computer, their space. */
function UserHome({ me, ov }: { me: Me; ov?: Overview }) {
  const openPage = useOpenPage();
  const shares = useQuery({ queryKey: ["my-shares"], queryFn: () => api.get<MyShare[]>("/api/sync/shares") });
  const quotas = useQuery({ queryKey: ["my-quotas"], queryFn: () => api.get<{ kind: string; target: string; name: string; used: number; limit: number }[]>("/api/me/quotas"), staleTime: 60000 });
  const [connect, setConnect] = useState<string | null>(null);
  return (
    <div>
      <PageHeader title={tr("Hello {0}", me.fullName || me.username)} subtitle={tr("Your folders on the NAS")} />
      {ov && ov.status.items.length > 0 && <StatusBanner ov={ov} onOpen={openPage} />}
      <Card title={tr("My folders")} actions={<AppLink to="/files" className="text-accent text-[13px]">{tr("Open Files")}</AppLink>}>
        {!shares.data ? <Spinner /> : shares.data.length === 0 ? (
          <Empty icon={<FolderOpen size={22} />} title={tr("No shared folder for you yet")} text={tr("Ask the administrator of the NAS to give you access to a folder.")} />
        ) : (
          <div className="@container"><div className="grid gap-3 @2xl:grid-cols-2 @4xl:grid-cols-3">
            {shares.data.map((s) => (
              <div key={s.path} className="flex items-center gap-3 rounded-xl border border-line bg-panel-2 p-3.5">
                <FolderOpen size={18} className="shrink-0 text-accent" />
                <div className="min-w-0 flex-1">
                  <div className="truncate font-medium">{s.name}</div>
                  <div className="text-muted text-[11.5px]">{s.writable ? tr("You can add and change files") : tr("You can read the files")}</div>
                </div>
                <Button size="sm" variant="ghost" icon={<Monitor size={14} />} onClick={() => setConnect(s.name)} title={tr("Open on my computer")} aria-label={tr("Open {0} on my computer", s.name)} />
              </div>
            ))}
          </div></div>
        )}
      </Card>
      {!!quotas.data?.length && (
        <Card title={tr("My space")} className="mt-5">
          <div className="space-y-3">
            {quotas.data.map((q) => (
              <div key={q.kind + q.target}>
                <div className="mb-1 flex justify-between text-[12.5px]"><span>{q.name}</span><span className="text-muted">{tr("{0} used of {1}", bytes(q.used), bytes(q.limit))}</span></div>
                <Progress value={pct(q.used, q.limit)} />
              </div>
            ))}
          </div>
        </Card>
      )}
      <div className="mt-5 flex flex-wrap gap-3">
        <AppLink to="/photos" className="card flex items-center gap-2 px-4 py-3 text-[13px] hover:border-accent/40"><Images size={16} className="text-accent" />{tr("My photos")}</AppLink>
        <AppLink to="/files" className="card flex items-center gap-2 px-4 py-3 text-[13px] hover:border-accent/40"><FolderOpen size={16} className="text-accent" />{tr("Files")}</AppLink>
      </div>
      {connect && <ConnectShare name={connect} onClose={() => setConnect(null)} />}
    </div>
  );
}
