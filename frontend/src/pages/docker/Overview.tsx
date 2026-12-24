// Docker › Overview: the engine's state, counters that open their section,
// live charts of what the running containers use, and the busiest ones.
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Box, Container as ContainerIcon, Layers, Package, Power } from "lucide-react";
import { api } from "../../lib/api";
import type { Container, ContainerStats, Stack } from "../../lib/types";
import { bytes } from "../../lib/format";
import { Card, PageHeader, Stat } from "../../components/ui";
import { AreaChart } from "../../components/charts";
import { AppLink } from "../../components/AppLink";
import { tr } from "../../lib/i18n";
import { DockerGuard } from "./Containers";
import { sumStats, type StatPoint } from "./overviewStats";

type Info = { available: boolean; dormant?: boolean; info?: { ServerVersion: string; Containers: number; ContainersRunning: number; Images: number }; df?: { LayersSize?: number } };

const rate = (v: number) => `${bytes(v)}/s`;
const POINTS = 60;

function Tile({ to, children }: { to: string; children: ReactNode }) {
  return <AppLink to={to} className="block rounded-[var(--radius-card)] transition hover:opacity-90">{children}</AppLink>;
}

export default function Overview() {
  const info = useQuery({ queryKey: ["docker-info"], queryFn: () => api.get<Info>("/api/docker/info"), refetchInterval: 30000 });
  const stacks = useQuery({ queryKey: ["stacks"], queryFn: () => api.get<Stack[]>("/api/docker/stacks"), refetchInterval: 15000 });
  const list = useQuery({ queryKey: ["containers"], queryFn: () => api.get<Container[]>("/api/docker/containers"), refetchInterval: 10000 });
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
  const all = list.data ?? [];
  const running = all.filter((c) => c.State === "running");
  const name = (c: Container) => c.Names[0]?.replace(/^\//, "") ?? c.Id.slice(0, 12);
  const busiest = running.map((c) => ({ c, s: stats.data?.[c.Id] })).sort((a, b) => (b.s?.cpuPercent ?? 0) - (a.s?.cpuPercent ?? 0)).slice(0, 8);
  const st = stacks.data ?? [];
  return (
    <div>
      <PageHeader title={tr("Overview")} subtitle={i ? tr("Docker Engine") + " " + i.ServerVersion : tr("Docker Engine")} icon={<Box size={20} />} />
      <DockerGuard>
        <div className="@container" data-docker-overview>
          <div className="grid gap-4 @xl:grid-cols-2 @3xl:grid-cols-4">
            <Stat label={tr("Docker Engine")} value={info.data?.dormant ? tr("Asleep") : tr("Running")} sub={info.data?.dormant ? tr("Starts when an app needs it") : i ? tr("Version {0}", i.ServerVersion) : undefined} icon={<Power size={20} />} tone={info.data?.dormant ? "warn" : "ok"} />
            <Tile to="/docker/stacks"><Stat label={tr("Compose stacks")} value={st.length} sub={tr("{0} running", st.filter((s) => s.status !== "stopped").length)} icon={<Package size={20} />} /></Tile>
            <Tile to="/docker/containers"><Stat label={tr("Containers")} value={all.length} sub={tr("{0} running", running.length)} icon={<ContainerIcon size={20} />} /></Tile>
            <Tile to="/docker/images"><Stat label={tr("Images")} value={i?.Images ?? "—"} sub={info.data?.df?.LayersSize ? bytes(info.data.df.LayersSize) : undefined} icon={<Layers size={20} />} /></Tile>
          </div>
          <div className="mt-4 grid gap-4 @3xl:grid-cols-3">
            <Card title={tr("Processor")}><AreaChart height={140} format={(v) => `${v.toFixed(0)} %`} series={[{ label: tr("Usage"), color: "var(--accent)", values: hist.map((h) => h.cpu) }]} /></Card>
            <Card title={tr("Memory")}><AreaChart height={140} format={bytes} series={[{ label: tr("Used"), color: "var(--accent-2)", values: hist.map((h) => h.mem) }]} /></Card>
            <Card title={tr("Network")}><AreaChart height={140} format={rate} series={[{ label: tr("Receive"), color: "var(--accent)", values: hist.map((h) => h.rx) }, { label: tr("Transmit"), color: "var(--accent-2)", values: hist.map((h) => h.tx) }]} /></Card>
          </div>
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
        </div>
      </DockerGuard>
    </div>
  );
}
