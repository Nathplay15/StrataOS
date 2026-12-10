import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, AppWindow, Box, Container, Cpu, Database, HardDrive, Package, Share2, ShieldCheck, Sparkles, Thermometer, XCircle } from "lucide-react";
import { AppLink } from "../components/AppLink";
import { api } from "../lib/api";
import type { Me, Overview, SetupState, Stack, SystemInfo } from "../lib/types";
import { bytes, duration, num, pct, rate } from "../lib/format";
import { Button, Card, Empty, Health, PageHeader, Progress, Spinner, Stat, useUI } from "../components/ui";
import { AreaChart, Ring } from "../components/charts";
import { tr, srv, trn } from "../lib/i18n";
import { ReplaceLink } from "./storage/ReplaceDisk";
import { AlertKnownButton, KnownBadge } from "../components/AlertKnown";
import { StorageAssistant } from "./storage/StorageAssistant";
import { UpdateBadge, useDockerUpdates } from "./docker/updates";
import { fetchStats } from "../lib/stats";
import { shown, useUILevel } from "../lib/uilevel";
import { GettingStartedCard, useStartList } from "../components/GettingStarted";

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

  return (
    <div>
      <PageHeader title={tr("Hello {0}", me.fullName || me.username)} subtitle={i ? tr("{0} · {1} · active since {2}", i.hostname, i.os, duration(i.uptime)) : tr("Loading…")} />

      {o && o.alerts.length > 0 && (
        <div className="mb-5 space-y-2">
          {o.alerts.map((a) => (
            <div key={a.message} className={`flex flex-wrap items-center gap-2.5 rounded-xl border px-4 py-3 text-[13.5px] ${a.level === "error" ? "border-danger/30 bg-danger/10 text-danger" : "border-warn/30 bg-warn/10 text-warn"} ${a.known ? "opacity-75" : ""}`}>
              {a.level === "error" ? <XCircle size={17} className="shrink-0" /> : <AlertTriangle size={17} className="shrink-0" />}
              <span className="min-w-0 flex-1">{srv(a.message)}</span>
              <KnownBadge alert={a} />
              {me.role === "admin" && <AlertKnownButton alert={a} />}
              {a.replace && me.role === "admin" && <ReplaceLink sel={a.replace}><span className="shrink-0 rounded-lg border border-current px-2.5 py-1 text-[12.5px] font-medium">{tr("Replace the disk")}</span></ReplaceLink>}
            </div>
          ))}
        </div>
      )}

      {me.role === "admin" && <GettingStartedCard onStorage={me.setup?.postponed ? resumeSetup : () => setGuided(true)} />}
      {me.role === "admin" && me.setup?.postponed && o && o.volumes.length === 0 && !start.data?.show && <FinishSetup />}
      {guided && <StorageAssistant onClose={() => setGuided(false)} />}

      <div className="@container"><div className="mb-5 grid gap-4 @xl:grid-cols-2 @4xl:grid-cols-4">
        <Stat label={tr("Disks")} value={o?.disks ?? "—"} sub={o ? [trn(o.volumes.length, "{0} volume", "{0} volumes"), o.raids ? trn(o.raids, "{0} RAID array", "{0} RAID arrays") : "", o.pools ? trn(o.pools, "{0} ZFS pool", "{0} ZFS pools") : ""].filter(Boolean).join(" · ") : undefined} icon={<HardDrive size={20} />} />
        <Stat label={tr("Shares")} value={o?.shares ?? "—"} sub={trn(o?.users ?? 0, "{0} user", "{0} users")} icon={<Share2 size={20} />} tone="ok" />
        <Stat label={tr("Containers")} value={o ? `${o.containers.running}/${o.containers.total}` : "—"} sub={tr("running")} icon={<Container size={20} />} tone="accent" />
        <Stat label={tr("Max temperature")} value={hottest ? `${hottest.toFixed(0)} °C` : "—"} sub={i?.cpuModel} icon={<Thermometer size={20} />} tone={hottest > 80 ? "danger" : hottest > 65 ? "warn" : "ok"} />
      </div></div>

      {me.role === "admin" && <AppsCard me={me} />}
      {me.role === "admin" && <SecurityCard />}

      <div className="@container"><div className="grid gap-5 @4xl:grid-cols-3">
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
      </div></div>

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
                        <div className="text-muted text-[11.5px]">{v.kind.toUpperCase()} · {v.mountPoint}</div>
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

      {i && (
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

function SecurityCard() {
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
