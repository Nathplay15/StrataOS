import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { BatteryCharging, CalendarClock, Cpu, Fan, Gauge, HardDrive, Lightbulb, MonitorPlay, Moon, Plus, Thermometer, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { dateTime } from "../../lib/format";
import { Badge, Button, ErrorBox, Input, Modal, Notice, Select, Spinner } from "../../components/ui";
import { RowCard, RowList } from "../../components/RowCard";
import { srv, tr, trn } from "../../lib/i18n";
import { GPUCard, useGPU } from "./GPU";
import { SubHead } from "./module";
import { actionLabel, delayLabel, govLabel } from "./Energy";
import { statusLabel, type UPSData } from "./UPS";
import { requestTab } from "./cp/tabs";

type Point = { temp: number; pwm: number };
type PWM = { id: string; chip: string; label: string; value: number; enable: number; rpm: number; controllable: boolean };
type LED = { name: string; on: boolean; trigger: string; disk: boolean; mode: string };
type Data = {
  dmi: { vendor: string; product: string; board: string; cpu: string };
  pwms: PWM[]; sensors: { chip: string; label: string; rpm: number }[];
  cpuTemp: number | null; diskTemps: { device: string; temp: number }[];
  profile: string; cpuCurve: Point[] | null; diskCurve: Point[] | null; presets: Record<string, [Point[], Point[]]>;
  active: boolean; percent: number; fallback: boolean; error: string; notice: "" | "none" | "terramaster"; leds: LED[];
};

const profiles = () => [
  { id: "bios", label: tr("BIOS (automatic)"), hint: tr("The firmware drives the fans; StrataOS changes nothing.") },
  { id: "quiet", label: tr("Quiet"), hint: tr("Low speed, lets the disks run warmer (up to about 45 °C).") },
  { id: "balanced", label: tr("Balanced"), hint: tr("Keeps disks around 40 °C.") },
  { id: "cool", label: tr("Cool"), hint: tr("Keeps everything as cool as possible, louder.") },
  { id: "custom", label: tr("Custom curve"), hint: tr("Your own temperature → speed points.") },
];

function CurveEditor({ title, value, onChange }: { title: string; value: Point[]; onChange: (v: Point[]) => void }) {
  const set = (i: number, p: Partial<Point>) => onChange(value.map((x, j) => (j === i ? { ...x, ...p } : x)));
  return (
    <div>
      <div className="mb-2 text-[13px] font-semibold">{title}</div>
      <div className="space-y-1.5">
        {value.map((p, i) => (
          <div key={i} className="flex items-center gap-2 text-[12.5px]">
            <Input type="number" className="w-20" value={p.temp} min={0} max={100} onChange={(e) => set(i, { temp: +e.target.value })} /><span className="text-muted">°C →</span>
            <Input type="number" className="w-20" value={p.pwm} min={15} max={100} onChange={(e) => set(i, { pwm: +e.target.value })} /><span className="text-muted">%</span>
            <Button size="sm" variant="ghost" icon={<Trash2 size={14} />} disabled={value.length <= 2} onClick={() => onChange(value.filter((_, j) => j !== i))} />
          </div>
        ))}
        {value.length < 8 && <Button size="sm" icon={<Plus size={14} />} onClick={() => { const l = value[value.length - 1]; onChange([...value, { temp: Math.min(100, (l?.temp ?? 30) + 5), pwm: 100 }]); }}>{tr("Add a point")}</Button>}
      </div>
    </div>
  );
}

/** The fan profile and its curves, in the Fans dialog (Cancel, Apply). */
function FanDialog({ data, onClose }: { data: Data; onClose: () => void }) {
  const [profile, setProfile] = useState(data.profile);
  const [cpu, setCpu] = useState<Point[]>(data.cpuCurve ?? data.presets.balanced?.[0] ?? []);
  const [disk, setDisk] = useState<Point[]>(data.diskCurve ?? data.presets.balanced?.[1] ?? []);
  const save = useAction(() => api.put("/api/hardware/fans", { profile, cpuCurve: cpu, diskCurve: disk }), { success: tr("Fan settings applied"), onDone: onClose });
  const canDrive = data.pwms.some((p) => p.controllable);
  const hint = profiles().find((p) => p.id === profile)?.hint;
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><Fan size={17} />{tr("Fans")}</span>}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button>{canDrive && <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Apply")}</Button>}</>}>
      <ErrorBox error={save.error} />
      <div className="space-y-4 text-[13px]">
        <div className="space-y-1.5">
          {data.pwms.map((p) => (
            <div key={p.id} className="flex items-center gap-2">
              <span className="flex-1">{p.label} <span className="mono text-muted text-[11.5px]">{p.chip} · {p.id}</span></span>
              <span>{p.rpm >= 0 ? tr("{0} rpm", p.rpm) : "—"}</span>
              <span className="w-12 text-right text-muted">{Math.round((p.value * 100) / 255)} %</span>
              {!p.controllable && <Badge>{tr("Read only")}</Badge>}
            </div>
          ))}
          {data.sensors.map((f, i) => (
            <div key={i} className="flex items-center gap-2"><span className="flex-1">{f.label} <span className="mono text-muted text-[11.5px]">{f.chip}</span></span><span>{tr("{0} rpm", f.rpm)}</span></div>
          ))}
          {data.pwms.length === 0 && data.sensors.length === 0 && <div className="text-muted">{tr("No fan sensor detected.")}</div>}
        </div>
        {data.notice === "terramaster" ? (
          <Notice tone="warn">{tr("This TerraMaster NAS uses an ITE IT8613E controller that the standard Linux it87 driver does not support. Fan control needs the out-of-tree it87 driver (github.com/frankcrawford/it87), which StrataOS does not install. Until then the BIOS keeps driving the fans, which is safe.")}</Notice>
        ) : data.notice === "none" ? (
          <Notice>{tr("No controllable fans on this hardware: the BIOS drives them. (Virtual machines and many NAS boards expose no fan output to Linux.)")}</Notice>
        ) : (
          <div className="space-y-4 border-t border-line pt-4">
            <div className="flex flex-wrap items-center gap-3">
              <Select aria-label={tr("Fan profile")} value={profile} onChange={(e) => setProfile(e.target.value)} className="max-w-xs">
                {profiles().map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
              </Select>
              <span className="text-muted text-[12.5px]">{hint}</span>
            </div>
            {data.active && <div className="flex flex-wrap gap-2 text-[12.5px]">
              <Badge tone="accent" dot>{tr("Driven by StrataOS: {0} %", Math.round(data.percent))}</Badge>
              {data.fallback && <Badge tone="warn" dot>{tr("No temperature readable: full speed")}</Badge>}
            </div>}
            {data.error && <Notice tone="warn">{srv(data.error)}</Notice>}
            {profile === "custom" && (
              <div className="grid gap-5 sm:grid-cols-2">
                <CurveEditor title={tr("Processor")} value={cpu} onChange={setCpu} />
                <CurveEditor title={tr("Disks")} value={disk} onChange={setDisk} />
              </div>
            )}
            {profile !== "bios" && profile !== "custom" && data.presets[profile] && (
              <div className="grid gap-3 text-[12px] text-muted sm:grid-cols-2">
                <div>{tr("Processor")}: {data.presets[profile][0].map((p) => `${p.temp} °C → ${p.pwm} %`).join(", ")}</div>
                <div>{tr("Disks")}: {data.presets[profile][1].map((p) => `${p.temp} °C → ${p.pwm} %`).join(", ")}</div>
              </div>
            )}
            <p className="text-muted text-[12px]">{tr("Fans follow the hotter of the processor and the disks, with 3 °C of hysteresis. If no temperature can be read they run at full speed. Choosing BIOS again, or stopping StrataOS, gives the fans back to the firmware.")}</p>
          </div>
        )}
      </div>
    </Modal>
  );
}

/** The front-panel lights: each change applies at once. */
function LedDialog({ data, onClose }: { data: Data; onClose: () => void }) {
  const led = useAction((v: { name: string; mode: string }) => api.put(`/api/hardware/leds/${encodeURIComponent(v.name)}`, { mode: v.mode }), { success: tr("LED updated") });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Lightbulb size={17} />{tr("Front-panel lights")}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <ErrorBox error={led.error} />
      <div className="space-y-2">
        {data.leds.map((l) => (
          <div key={l.name} className="flex flex-wrap items-center gap-3 text-[13px]">
            <span className="mono flex-1">{l.name}</span>
            <Badge tone={l.on ? "ok" : "neutral"} dot>{l.on ? tr("On") : tr("Off")}</Badge>
            <Select aria-label={l.name} value={l.mode} className="w-48" onChange={(e) => led.mutate({ name: l.name, mode: e.target.value })}>
              <option value="">{tr("Unchanged ({0})", l.trigger || "none")}</option>
              <option value="on">{tr("On")}</option>
              <option value="off">{tr("Off")}</option>
              {l.disk && <option value="disk">{tr("Disk activity")}</option>}
            </Select>
          </div>
        ))}
      </div>
    </Modal>
  );
}

function TempDialog({ data, onClose }: { data: Data; onClose: () => void }) {
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Thermometer size={17} />{tr("Temperatures")}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <div className="space-y-2 text-[13px]">
        <div className="flex justify-between"><span className="flex items-center gap-2"><Cpu size={14} />{tr("Processor")}</span><b>{data.cpuTemp != null ? `${data.cpuTemp.toFixed(0)} °C` : "—"}</b></div>
        {data.diskTemps.map((d) => <div key={d.device} className="flex justify-between"><span className="mono">{d.device}</span><b>{d.temp} °C</b></div>)}
        {data.diskTemps.length === 0 && <div className="text-muted text-[12px]">{tr("No disk temperature yet (read every 5 minutes from awake disks).")}</div>}
        <div className="border-t border-line pt-2 text-muted text-[12px]">{[data.dmi.vendor, data.dmi.product].filter(Boolean).join(" ")}{data.dmi.cpu && ` · ${data.dmi.cpu}`}</div>
      </div>
    </Modal>
  );
}

type EnergyConfig = { spindownMin: number; governor?: string; night?: { enabled: boolean; from: string; to: string; spindownMin: number } | null; [k: string]: unknown };
type EnergyData = { config: EnergyConfig; governor: string; nightActive?: boolean; nextAction?: { time: string; action: "shutdown" | "restart" | "wake" | "sleep" } };

/** Hardware & power › General: one row per part of the hardware, with its
 *  current state and a link to its settings (a dialog, or the Power and UPS
 *  tabs), or a switch for an on/off setting. */
export default function Hardware() {
  const qc = useQueryClient();
  const { data, isLoading, error } = useQuery({ queryKey: ["hardware"], queryFn: () => api.get<Data>("/api/hardware"), refetchInterval: 5000 });
  const energy = useQuery({ queryKey: ["energy"], queryFn: () => api.get<EnergyData>("/api/energy"), refetchInterval: 10000 });
  const ups = useQuery({ queryKey: ["ups"], queryFn: () => api.get<UPSData>("/api/ups"), refetchInterval: 10000 });
  const gpu = useGPU();
  const [open, setOpen] = useState<"" | "fans" | "leds" | "temps" | "gpu">("");
  // The night plan on/off: the saved power settings, with only this changed.
  const night = useAction((on: boolean) => {
    const c = energy.data!.config;
    const n = c.night ?? { enabled: false, from: "22:00", to: "07:00", spindownMin: 20 };
    return api.put<{ warning?: string } | null>("/api/energy", { ...c, night: { ...n, enabled: on } });
  }, { success: (r) => r?.warning ?? tr("Power settings applied"), onDone: () => qc.invalidateQueries({ queryKey: ["energy"] }) });

  const header = <SubHead title={tr("Hardware")} subtitle={tr("Fans, temperatures, graphics, lights and power")} icon={<Fan size={20} />} />;
  if (isLoading || !data) return <div>{header}<ErrorBox error={error} /><Spinner /></div>;
  const rpms = [...data.pwms.map((p) => p.rpm), ...data.sensors.map((f) => f.rpm)].filter((r) => r >= 0);
  const fanValue = [profiles().find((p) => p.id === data.profile)?.label ?? data.profile, rpms.length ? tr("{0} rpm", Math.max(...rpms)) : ""].filter(Boolean).join(" · ");
  const hottestDisk = data.diskTemps.length ? Math.max(...data.diskTemps.map((d) => d.temp)) : null;
  const tempValue = [data.cpuTemp != null && tr("Processor {0} °C", data.cpuTemp.toFixed(0)), hottestDisk != null && tr("disks up to {0} °C", hottestDisk)].filter(Boolean).join(" · ") || "—";
  const ledsOn = data.leds.filter((l) => l.on).length;
  const e = energy.data;
  const n = e?.config.night;
  const u = ups.data;
  const upsValue = !u ? "…" : !u.installed || u.config.mode === "off" ? tr("Not set up") : u.status ? statusLabel(u.status.status)[0] : tr("Unknown");
  const gpus = gpu.data?.gpus ?? [];
  const goPower = () => requestTab("hardware", "power");

  return (
    <div>
      {header}
      <ErrorBox error={night.error} />
      <RowList label={tr("Hardware")}>
        <RowCard id="temps" icon={<Thermometer size={19} />} title={tr("Temperatures")} value={tempValue} settingsLabel={tr("Details")} onSettings={() => setOpen("temps")} />
        <RowCard id="fans" icon={<Fan size={19} />} title={tr("Fans")} value={fanValue} onSettings={() => setOpen("fans")} />
        <RowCard id="leds" icon={<Lightbulb size={19} />} title={tr("Front-panel lights")}
          value={data.leds.length ? trn(data.leds.length, "{0} light, {1} on", "{0} lights, {1} on", ledsOn) : tr("Not supported on this hardware")}
          onSettings={data.leds.length ? () => setOpen("leds") : undefined} />
        {gpu.data && <RowCard id="gpu" icon={<MonitorPlay size={19} />} title={tr("Graphics and video conversion")}
          value={gpus.length ? gpus.map((g) => g.model).join(", ") : tr("No graphics processor: videos are converted by the processor")} onSettings={() => setOpen("gpu")} />}
        {e && <>
          <RowCard id="spindown" icon={<HardDrive size={19} />} title={tr("Disk standby")} value={tr("Spin down after: {0}", delayLabel(e.config.spindownMin))} onSettings={goPower} />
          <RowCard id="night" icon={<Moon size={19} />} title={tr("Night energy plan")}
            value={n?.enabled ? tr("From {0} to {1}", n.from, n.to) + (e.nightActive ? ` · ${tr("Active now")}` : "") : tr("Off")}
            toggle={{ checked: !!n?.enabled, disabled: night.isPending, onChange: (v) => night.mutate(v) }} />
          <RowCard id="governor" icon={<Gauge size={19} />} title={tr("Processor power mode")} value={e.governor ? govLabel(e.governor) : "—"} onSettings={goPower} />
          <RowCard id="schedule" icon={<CalendarClock size={19} />} title={tr("Scheduled power on and off")}
            value={e.nextAction ? tr("Next: {0}, {1}", actionLabel(e.nextAction.action), dateTime(e.nextAction.time)) : tr("No schedule")} onSettings={goPower} />
        </>}
        <RowCard id="ups" icon={<BatteryCharging size={19} />} title={tr("UPS")} value={upsValue} onSettings={() => requestTab("hardware", "ups")} />
      </RowList>
      {open === "fans" && <FanDialog data={data} onClose={() => setOpen("")} />}
      {open === "leds" && <LedDialog data={data} onClose={() => setOpen("")} />}
      {open === "temps" && <TempDialog data={data} onClose={() => setOpen("")} />}
      {open === "gpu" && (
        <Modal open wide onClose={() => setOpen("")} title={tr("Graphics and video conversion")} footer={<Button onClick={() => setOpen("")}>{tr("Close")}</Button>}>
          <GPUCard />
        </Modal>
      )}
    </div>
  );
}
