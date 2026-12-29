// Docker › Overview: a status block (is Docker running, how many projects,
// containers and images, the room it takes), a short "get started" card
// with links to the App Center, a new project and the guide, rings of what
// the containers use of the NAS, and (advanced mode) live charts and the
// busiest containers.
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";
import { AlertTriangle, AppWindow, BookOpen, Box, ChevronRight, Container as ContainerIcon, HardDrive, Layers, Moon, Package, Power, Plus } from "lucide-react";
import { api } from "../../lib/api";
import type { Container, ContainerHealth, ContainerStats, Stack } from "../../lib/types";
import { bytes, cx } from "../../lib/format";
import { Card, PageHeader } from "../../components/ui";
import { AreaChart, Ring } from "../../components/charts";
import { AppLink } from "../../components/AppLink";
import { lang, tr } from "../../lib/i18n";
import { postIntent } from "../../lib/intent";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { helpAnchor } from "../../desktop/helpTopics";
import { DockerGuard } from "./Containers";
import { NewStack } from "./NewStack";
import { sumStats, type StatPoint } from "./overviewStats";
import { dockerDataSize, nasShare, projectCounts, type DockerDf } from "./dockerCards";

type Info = {
  available: boolean;
  dormant?: boolean;
  info?: { ServerVersion: string; Containers: number; ContainersRunning: number; Images: number; NCPU?: number; MemTotal?: number };
  df?: DockerDf;
};

const rate = (v: number) => `${bytes(v)}/s`;
const POINTS = 60;

/** One counter of the status block; opens its section. */
function Count({ to, icon, label, value, sub }: { to: string; icon: ReactNode; label: string; value: ReactNode; sub?: string }) {
  return (
    <AppLink to={to} className="block rounded-[var(--radius-ctl)] bg-panel/70 px-3 py-2.5 transition hover:bg-panel" data-docker-count>
      <div className="flex items-center gap-1.5 text-[12px] text-muted">{icon}{label}</div>
      <div className="mt-0.5 text-[19px] font-semibold tabular-nums">{value}</div>
      {sub && <div className="text-[11.5px] text-muted">{sub}</div>}
    </AppLink>
  );
}

export default function Overview() {
  const nav = useNavigate();
  const simple = simpleMode(useUILevel());
  const [create, setCreate] = useState(false);
  const info = useQuery({ queryKey: ["docker-info"], queryFn: () => api.get<Info>("/api/docker/info"), refetchInterval: 30000 });
  const stacks = useQuery({ queryKey: ["stacks"], queryFn: () => api.get<Stack[]>("/api/docker/stacks"), refetchInterval: 15000 });
  const list = useQuery({ queryKey: ["containers"], queryFn: () => api.get<Container[]>("/api/docker/containers"), refetchInterval: 10000 });
  const health = useQuery({ queryKey: ["docker-health"], queryFn: () => api.get<ContainerHealth[]>("/api/docker/health"), refetchInterval: 30000, enabled: !!info.data?.available && !info.data.dormant });
  const stats = useQuery({ queryKey: ["container-stats"], queryFn: () => api.get<Record<string, ContainerStats>>("/api/docker/stats"), refetchInterval: 5000, enabled: !!info.data?.available && !info.data.dormant });
  // History of the totals (the network counters become rates between two answers).
  const [hist, setHist] = useState<StatPoint[]>([]);
  const prev = useRef<{ at: number; rx: number; tx: number } | null>(null);
  useEffect(() => {
    if (!stats.data) return;
    const s = sumStats(stats.data);
    const at = stats.dataUpdatedAt;
    const p = prev.current;
    const dt = p ? (at - p.at) / 1000 : 0;
    const point = { cpu: s.cpu, mem: s.mem, rx: p && dt > 0 ? Math.max(0, (s.rx - p.rx) / dt) : 0, tx: p && dt > 0 ? Math.max(0, (s.tx - p.tx) / dt) : 0 };
    prev.current = { at, rx: s.rx, tx: s.tx };
    setHist((h) => [...h, point].slice(-POINTS));
  }, [stats.data, stats.dataUpdatedAt]);
  const i = info.data?.info;
  const dormant = !!info.data?.dormant;
  const all = list.data ?? [];
  const running = all.filter((c) => c.State === "running");
  const name = (c: Container) => c.Names[0]?.replace(/^\//, "") ?? c.Id.slice(0, 12);
  const busiest = running.map((c) => ({ c, s: stats.data?.[c.Id] })).sort((a, b) => (b.s?.cpuPercent ?? 0) - (a.s?.cpuPercent ?? 0)).slice(0, 8);
  const projects = projectCounts(stacks.data ?? []);
  const crashing = health.data?.length ?? 0;
  const totals = stats.data ? sumStats(stats.data) : null;
  const cpu = totals ? nasShare(totals.cpu, i?.NCPU) : 0;
  const mem = totals && i?.MemTotal ? Math.min(100, (totals.mem / i.MemTotal) * 100) : 0;
  const data = dockerDataSize(info.data?.df);
  const level = dormant ? "asleep" : crashing ? "warning" : "running";
  const anchor = helpAnchor("docker", "overview", lang);

  return (
    <div>
      <PageHeader title={tr("Overview")} subtitle={i ? tr("Docker Engine") + " " + i.ServerVersion : tr("Docker Engine")} icon={<Box size={20} />} />
      <DockerGuard>
        <div className="@container" data-docker-overview>
          <div className="grid gap-4 @3xl:grid-cols-3">
            <section aria-label={tr("Service status")} data-docker-status={level}
              className={cx("rounded-[var(--radius-card)] border p-5 @3xl:col-span-2", level === "running" ? "border-ok/30 bg-ok/10" : "border-warn/30 bg-warn/10")}>
              <div className="flex items-center gap-4">
                <div className={cx("flex h-14 w-14 shrink-0 items-center justify-center rounded-full", level === "running" ? "bg-ok/20 text-ok" : "bg-warn/20 text-warn")}>
                  {dormant ? <Moon size={26} /> : crashing ? <AlertTriangle size={26} /> : <Power size={26} />}
                </div>
                <div className="min-w-0">
                  <div className="text-[12px] font-medium uppercase tracking-wide text-muted">{tr("Service status")}</div>
                  <div className="text-[19px] font-semibold">{dormant ? tr("Docker is asleep") : crashing ? tr("Docker is running, with a problem") : tr("Docker is running normally")}</div>
                  <div className="text-[13px] text-fg/80">
                    {dormant ? tr("It starts by itself when an app needs it.") : crashing ? <AppLink to="/docker/containers" className="hover:underline">{crashing === 1 ? tr("1 container keeps restarting: open the containers to see why.") : tr("{0} containers keep restarting: open the containers to see why.", crashing)}</AppLink> : i ? tr("Version {0}", i.ServerVersion) : null}
                  </div>
                </div>
              </div>
              <div className="mt-4 grid grid-cols-2 gap-2.5 @xl:grid-cols-4">
                <Count to="/docker/stacks" icon={<Package size={14} />} label={tr("Compose stacks")} value={`${projects.running}/${projects.total}`} sub={tr("running")} />
                <Count to="/docker/containers" icon={<ContainerIcon size={14} />} label={tr("Containers")} value={`${running.length}/${all.length}`} sub={tr("running")} />
                <Count to="/docker/images" icon={<Layers size={14} />} label={tr("Images")} value={i?.Images ?? "—"} />
                <Count to="/docker/settings" icon={<HardDrive size={14} />} label={tr("Data")} value={data ? bytes(data) : "—"} sub={tr("images, volumes and containers")} />
              </div>
            </section>

            <Card title={tr("Get started")} data-docker-tips>
              <ul className="space-y-1 text-[13px]">
                <li><AppLink to="/apps" className="flex items-center gap-2.5 rounded-[var(--radius-ctl)] px-2 py-2 hover:bg-panel-2"><AppWindow size={16} className="shrink-0 text-accent" /><span className="flex-1">{tr("Install a ready-made app from the App Center")}</span><ChevronRight size={15} className="text-muted" /></AppLink></li>
                <li><button type="button" onClick={() => setCreate(true)} className="flex w-full items-center gap-2.5 rounded-[var(--radius-ctl)] px-2 py-2 text-left hover:bg-panel-2"><Plus size={16} className="shrink-0 text-accent" /><span className="flex-1">{tr("Create a project from a compose file")}</span><ChevronRight size={15} className="text-muted" /></button></li>
                <li><span onClick={() => postIntent({ page: "help", anchor })}><AppLink to={`/help#${anchor}`} className="flex items-center gap-2.5 rounded-[var(--radius-ctl)] px-2 py-2 hover:bg-panel-2"><BookOpen size={16} className="shrink-0 text-accent" /><span className="flex-1">{tr("Read the Docker chapter of the guide")}</span><ChevronRight size={15} className="text-muted" /></AppLink></span></li>
              </ul>
            </Card>
          </div>

          <div className="mt-4 grid gap-4 @3xl:grid-cols-3">
            <Card title={tr("What the containers use")}>
              <div className="flex flex-wrap items-start justify-around gap-4 py-1" data-docker-rings>
                <Ring value={cpu} label={tr("Processor")} text={`${cpu < 1 && cpu > 0 ? "< 1" : Math.round(cpu)} %`} sub={tr("of the NAS")} />
                <Ring value={mem} color="var(--accent-2)" label={tr("Memory")} text={`${mem < 1 && mem > 0 ? "< 1" : Math.round(mem)} %`} sub={totals ? (i?.MemTotal ? tr("{0} of {1}", bytes(totals.mem), bytes(i.MemTotal)) : bytes(totals.mem)) : undefined} />
              </div>
            </Card>
            {!simple && <>
              <Card title={tr("Processor")}><AreaChart height={140} format={(v) => `${v.toFixed(0)} %`} series={[{ label: tr("Usage"), color: "var(--accent)", values: hist.map((h) => h.cpu) }]} /></Card>
              <Card title={tr("Network")}><AreaChart height={140} format={rate} series={[{ label: tr("Receive"), color: "var(--accent)", values: hist.map((h) => h.rx) }, { label: tr("Transmit"), color: "var(--accent-2)", values: hist.map((h) => h.tx) }]} /></Card>
            </>}
          </div>
          {!simple && (
            <Card className="mt-4" pad={false} title={tr("Running containers")} actions={<AppLink to="/docker/containers" className="text-accent text-[12.5px]">{tr("See all →")}</AppLink>}>
              {busiest.length === 0 ? <p className="text-muted p-5 text-[13px]">{tr("No container is running.")}</p> : (
                <div className="overflow-x-auto">
                  <table className="table">
                    <thead><tr><th>{tr("Name")}</th><th>{tr("Image")}</th><th className="text-right">{tr("Processor")}</th><th className="text-right">{tr("Memory")}</th></tr></thead>
                    <tbody>
                      {busiest.map(({ c, s }) => (
                        <tr key={c.Id}>
                          <td className="font-medium">{name(c)}</td>
                          <td className="mono max-w-[280px] truncate text-muted">{c.Image}</td>
                          <td className="text-right">{s ? `${s.cpuPercent.toFixed(1)} %` : "—"}</td>
                          <td className="text-right">{s ? bytes(s.memUsage) : "—"}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Card>
          )}
        </div>
      </DockerGuard>
      {create && <NewStack onClose={() => setCreate(false)} onCreated={(n) => { setCreate(false); nav(`/docker/stacks/${n}`); }} />}
    </div>
  );
}
