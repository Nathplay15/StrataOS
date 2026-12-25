import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Activity, Cpu, Database, Gauge, HardDrive, ListChecks, MemoryStick, MonitorPlay, Network, Thermometer } from "lucide-react";
import { api } from "../../lib/api";
import type { Disk, Overview, Sample, SystemInfo } from "../../lib/types";
import { bytes, duration, pct, rate } from "../../lib/format";
import { Badge, Card, Empty, Progress, Tabs } from "../../components/ui";
import { AreaChart, Ring } from "../../components/charts";
import { tr } from "../../lib/i18n";
import { fetchStats } from "../../lib/stats";
import { useGPU } from "./GPU";
import Services from "./Services";
import { SideMenuApp, Tile } from "./module";

// Task Manager (route /system/monitor): Performance, with tabs Overview, CPU,
// GPU, Memory, Network, Drives and Volumes; and Services. The live figures
// are the 6-minute history of /api/system/stats (2 s apart). There is no
// per-drive throughput or process list in the API: the Drives tab shows the
// total read/write and each drive's temperature and health.

const useStats = () => useQuery({ queryKey: ["stats"], queryFn: fetchStats, refetchInterval: 2000 });
const useInfo = () => useQuery({ queryKey: ["sysinfo"], queryFn: () => api.get<SystemInfo>("/api/system/info"), refetchInterval: 10000 });
const useDisks = () => useQuery({ queryKey: ["disks"], queryFn: () => api.get<Disk[]>("/api/storage/disks"), refetchInterval: 60000, retry: false });
const useOverview = () => useQuery({ queryKey: ["overview"], queryFn: () => api.get<Overview>("/api/system/overview"), refetchInterval: 15000 });

const tone = (v: number): "ok" | "warn" | "danger" => (v >= 90 ? "danger" : v >= 75 ? "warn" : "ok");
const tempTone = (t: number): "ok" | "warn" | "danger" => (t > 80 ? "danger" : t > 65 ? "warn" : "ok");
const ringColor = (v: number) => (v >= 90 ? "var(--danger)" : v >= 75 ? "var(--warn)" : "var(--accent)");

export default function Monitor() {
  return (
    <SideMenuApp label={tr("Task Manager")} title={tr("Task Manager")} subtitle={tr("Live use of the processor, memory, network and drives")} icon={<Activity size={20} />} items={[
      { id: "performance", label: tr("Performance"), icon: <Gauge size={16} />, render: () => <Performance /> },
      { id: "services", label: tr("Services"), icon: <ListChecks size={16} />, render: () => <Services /> },
    ]} />
  );
}

type PerfTab = "overview" | "cpu" | "gpu" | "memory" | "network" | "drives" | "volumes";

function Performance() {
  const [tab, setTab] = useState<PerfTab>("overview");
  const gpu = useGPU();
  const tabs: { id: PerfTab; label: string }[] = [
    { id: "overview", label: tr("Overview") }, { id: "cpu", label: tr("Processor") },
    ...(gpu.data?.usage?.length ? [{ id: "gpu" as const, label: tr("Graphics") }] : []),
    { id: "memory", label: tr("Memory") }, { id: "network", label: tr("Network") }, { id: "drives", label: tr("Drives") }, { id: "volumes", label: tr("Volumes") },
  ];
  return (
    <div>
      <Tabs tabs={tabs} value={tab} onChange={setTab} />
      {tab === "overview" ? <PerfOverview go={setTab} /> : tab === "cpu" ? <CpuTab /> : tab === "gpu" ? <GpuTab /> : tab === "memory" ? <MemoryTab /> : tab === "network" ? <NetworkTab /> : tab === "drives" ? <DrivesTab /> : <VolumesTab />}
      <p className="mt-4 text-[12px] text-muted">{tr("History of the last 6 minutes, refreshed every 2 seconds")}</p>
    </div>
  );
}

const last = (h: Sample[]) => h[h.length - 1];
const hottest = (info?: SystemInfo) => (info?.temps.length ? Math.max(...info.temps.map((t) => t.value)) : null);

function PerfOverview({ go }: { go: (t: PerfTab) => void }) {
  const stats = useStats().data;
  const info = useInfo().data;
  const disks = useDisks().data;
  const ov = useOverview().data;
  const h = stats?.history ?? [];
  const s = last(h);
  const mem = s ? pct(s.memUsed, s.memTotal) : 0;
  const temp = hottest(info);
  return (
    <div className="@container"><div className="grid gap-5 @3xl:grid-cols-2">
      <Card title={<span className="flex items-center gap-2"><Cpu size={16} />{tr("Status")}</span>}>
        <div className="grid grid-cols-2 gap-3 @lg:grid-cols-3">
          <Tile label={tr("Processor")} value={s ? `${s.cpu.toFixed(0)} %` : "—"} tone={s ? tone(s.cpu) : undefined} sub={info ? tr("{0} cores", info.cores) : undefined} />
          <Tile label={tr("Temperature")} icon={<Thermometer size={13} />} value={temp != null ? `${temp.toFixed(0)} °C` : "—"} tone={temp != null ? tempTone(temp) : undefined} />
          <Tile label={tr("Running for")} value={info ? duration(info.uptime) : "—"} sub={info ? tr("Load {0}", info.load.map((l) => l.toFixed(2)).join(" · ")) : undefined} />
        </div>
        <div className="mt-3 cursor-pointer" onClick={() => go("cpu")}><AreaChart height={90} max={100} format={(v) => `${v.toFixed(0)} %`} series={[{ label: tr("Usage"), color: "var(--accent)", values: h.map((x) => x.cpu) }]} /></div>
      </Card>
      <Card title={<span className="flex items-center gap-2"><MemoryStick size={16} />{tr("Memory")}</span>}>
        <div className="flex flex-wrap items-center justify-around gap-4">
          <Ring value={mem} size={120} label={tr("Used")} sub={s ? `${bytes(s.memUsed)} / ${bytes(s.memTotal)}` : undefined} color={ringColor(mem)} />
          {info && info.swapTotal > 0 && <Ring value={pct(info.swapTotal - info.swapFree, info.swapTotal)} size={90} label={tr("Swap")} sub={`${bytes(info.swapTotal - info.swapFree)} / ${bytes(info.swapTotal)}`} />}
        </div>
      </Card>
      <Card title={<span className="flex items-center gap-2"><Network size={16} />{tr("Network")}</span>}>
        <div className="mb-3 grid grid-cols-2 gap-3">
          <Tile label={tr("Download speed")} value={s ? rate(s.netRx) : "—"} />
          <Tile label={tr("Upload speed")} value={s ? rate(s.netTx) : "—"} />
        </div>
        <AreaChart height={90} format={rate} series={[{ label: tr("Receive"), color: "var(--accent)", values: h.map((x) => x.netRx) }, { label: tr("Transmit"), color: "var(--accent-2)", values: h.map((x) => x.netTx) }]} />
      </Card>
      <Card title={<span className="flex items-center gap-2"><HardDrive size={16} />{tr("Drives")}</span>} actions={<span className="text-[12px] text-muted">{s ? `↓ ${rate(s.diskRead)} · ↑ ${rate(s.diskWrite)}` : ""}</span>}>
        <DriveList disks={disks} compact />
      </Card>
      <Card className="@3xl:col-span-2" title={<span className="flex items-center gap-2"><Database size={16} />{tr("Volumes")}</span>}>
        <VolumeList ov={ov} />
      </Card>
    </div></div>
  );
}

function CpuTab() {
  const stats = useStats().data;
  const info = useInfo().data;
  const h = stats?.history ?? [];
  return (
    <div className="space-y-5">
      <Card title={info?.cpuModel || tr("Processor")}>
        <AreaChart height={190} max={100} format={(v) => `${v.toFixed(0)} %`} series={[{ label: tr("Usage"), color: "var(--accent)", values: h.map((s) => s.cpu) }]} />
      </Card>
      <div className="@container"><div className="grid gap-5 @3xl:grid-cols-2">
        <Card title={tr("Cores ({0})", stats?.cores.length ?? 0)}>
          <div className="grid gap-3 sm:grid-cols-2">
            {stats?.cores.map((c, i) => (
              <div key={i}>
                <div className="mb-1 flex justify-between text-[12px] text-muted"><span>CPU {i}</span><span>{c.toFixed(0)} %</span></div>
                <Progress value={c} tone={tone(c) === "ok" ? "accent" : tone(c)} />
              </div>
            ))}
          </div>
        </Card>
        <Card title={tr("Temperature sensors")}>
          {!info?.temps.length ? <div className="text-muted text-[13px]">{tr("No sensors available.")}</div> : (
            <div className="grid gap-3 sm:grid-cols-2">
              {info.temps.map((t, i) => (
                <div key={i}>
                  <div className="mb-1 flex justify-between text-[12px] text-muted"><span>{t.label}</span><span>{t.value.toFixed(0)} °C</span></div>
                  <Progress value={pct(t.value, 100)} tone={tempTone(t.value)} />
                </div>
              ))}
            </div>
          )}
        </Card>
      </div></div>
    </div>
  );
}

function GpuTab() {
  const gpu = useGPU().data;
  const usage = gpu?.usage ?? [];
  return (
    <div className="grid gap-5">
      {usage.map((u) => (
        <Card key={u.node} title={<span className="flex items-center gap-2"><MonitorPlay size={16} /><span className="mono">{u.node}</span></span>}>
          <div className="flex flex-wrap items-center gap-6">
            <Ring value={u.util} label={tr("Usage")} color={ringColor(u.util)} />
            {u.vramTotal ? <Ring value={pct(u.vramUsed ?? 0, u.vramTotal)} label={tr("Video memory")} sub={`${bytes(u.vramUsed ?? 0)} / ${bytes(u.vramTotal)}`} /> : null}
          </div>
        </Card>
      ))}
      {!!gpu?.gpuProcs?.length && (
        <Card title={tr("Apps using the graphics processor")} pad={false}>
          <div className="overflow-x-auto"><table className="table">
            <thead><tr><th>{tr("App")}</th><th>{tr("Video memory")}</th></tr></thead>
            <tbody>{gpu.gpuProcs.map((p) => <tr key={p.container}><td>{p.stack || p.container}</td><td>{bytes(p.memMiB * 1048576)}</td></tr>)}</tbody>
          </table></div>
        </Card>
      )}
    </div>
  );
}

function MemoryTab() {
  const h = useStats().data?.history ?? [];
  const info = useInfo().data;
  const s = last(h);
  const mem = s ? pct(s.memUsed, s.memTotal) : 0;
  return (
    <div className="space-y-5">
      <div className="@container"><div className="grid gap-5 @3xl:grid-cols-[auto_1fr]">
        <Card><div className="flex h-full items-center justify-center px-4"><Ring value={mem} size={130} label={tr("Used")} sub={s ? `${bytes(s.memUsed)} / ${bytes(s.memTotal)}` : undefined} color={ringColor(mem)} /></div></Card>
        <Card title={tr("Memory")}>
          <AreaChart height={160} max={s?.memTotal} format={bytes} series={[{ label: tr("Used"), color: "var(--accent-2)", values: h.map((x) => x.memUsed) }]} />
        </Card>
      </div></div>
      {info && info.swapTotal > 0 && (
        <Card title={tr("Swap")}>
          <div className="mb-1 flex justify-between text-[12px] text-muted"><span>{bytes(info.swapTotal - info.swapFree)} / {bytes(info.swapTotal)}</span><span>{pct(info.swapTotal - info.swapFree, info.swapTotal).toFixed(0)} %</span></div>
          <Progress value={pct(info.swapTotal - info.swapFree, info.swapTotal)} />
        </Card>
      )}
      <p className="text-[12px] text-muted">{tr("Memory used as a file cache is given back as soon as apps need it: it does not count as used.")}</p>
    </div>
  );
}

function NetworkTab() {
  const h = useStats().data?.history ?? [];
  const s = last(h);
  return (
    <div className="space-y-5">
      <div className="grid grid-cols-2 gap-3">
        <Tile label={tr("Download speed")} value={s ? rate(s.netRx) : "—"} />
        <Tile label={tr("Upload speed")} value={s ? rate(s.netTx) : "—"} />
      </div>
      <Card title={tr("Network")}>
        <AreaChart height={200} format={rate} series={[{ label: tr("Receive"), color: "var(--accent)", values: h.map((x) => x.netRx) }, { label: tr("Transmit"), color: "var(--accent-2)", values: h.map((x) => x.netTx) }]} />
      </Card>
    </div>
  );
}

function DrivesTab() {
  const h = useStats().data?.history ?? [];
  const disks = useDisks();
  const s = last(h);
  return (
    <div className="space-y-5">
      <div className="grid grid-cols-2 gap-3">
        <Tile label={tr("Read")} value={s ? rate(s.diskRead) : "—"} />
        <Tile label={tr("Write")} value={s ? rate(s.diskWrite) : "—"} />
      </div>
      <Card title={tr("All drives")}>
        <AreaChart height={170} format={rate} series={[{ label: tr("Read"), color: "var(--ok)", values: h.map((x) => x.diskRead) }, { label: tr("Write"), color: "var(--warn)", values: h.map((x) => x.diskWrite) }]} />
      </Card>
      <Card title={tr("Drives")}><DriveList disks={disks.data} /></Card>
    </div>
  );
}

function VolumesTab() {
  return <Card title={tr("Volumes")}><VolumeList ov={useOverview().data} /></Card>;
}

function healthBadge(d: Disk) {
  if (d.standby) return <Badge>{tr("Standby")}</Badge>;
  const lvl = d.health?.level;
  if (d.healthy === false || lvl === "now") return <Badge tone="danger" dot>{tr("Failing")}</Badge>;
  if (lvl === "soon" || lvl === "watch" || d.warnings?.length) return <Badge tone="warn" dot>{tr("Watch")}</Badge>;
  if (d.healthy) return <Badge tone="ok" dot>{tr("Normal")}</Badge>;
  return <Badge>{tr("Unknown")}</Badge>;
}

function DriveList({ disks, compact }: { disks?: Disk[]; compact?: boolean }) {
  if (!disks) return <div className="text-muted text-[13px]">…</div>;
  if (!disks.length) return <Empty icon={<HardDrive />} title={tr("No drive")} />;
  return (
    <div className={compact ? "space-y-2" : "grid gap-3 sm:grid-cols-2"}>
      {disks.map((d) => (
        <div key={d.path} className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-[var(--radius-ctl)] bg-panel-2 px-3 py-2 text-[13px]">
          <HardDrive size={15} className="shrink-0 text-muted" />
          <div className="min-w-0 flex-1">
            <div className="truncate font-medium">{d.model || d.name}</div>
            <div className="mono text-[11.5px] text-muted">{d.name} · {bytes(d.size)} · {d.rotational ? tr("HDD") : tr("SSD")}</div>
          </div>
          {d.temperature > 0 && <span className={d.temperature >= 55 ? "text-warn" : "text-muted"}>{d.temperature} °C</span>}
          {healthBadge(d)}
        </div>
      ))}
    </div>
  );
}

function VolumeList({ ov }: { ov?: Overview }) {
  if (!ov) return <div className="text-muted text-[13px]">…</div>;
  if (!ov.volumes.length) return <Empty icon={<Database />} title={tr("No volume")} />;
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      {ov.volumes.map((v) => {
        const p = pct(v.used, v.total);
        return (
          <div key={v.mountPoint}>
            <div className="mb-1 flex flex-wrap items-center justify-between gap-2 text-[13px]">
              <span className="font-medium">{v.name}</span>
              <span className="text-[12px] text-muted">{bytes(v.used)} / {bytes(v.total)}</span>
            </div>
            <Progress value={p} tone={tone(p) === "ok" ? "accent" : tone(p)} />
          </div>
        );
      })}
    </div>
  );
}
