import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, ArrowUpCircle, Box, CopyPlus, ExternalLink, FileText, Info, Package, Pause, Pencil, Play, Plus, RotateCw, ShieldCheck, SquareTerminal, Trash2, X } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { api, wsURL } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { Container, ContainerHealth, ContainerStats } from "../../lib/types";
import { bytes, cx } from "../../lib/format";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, useUI } from "../../components/ui";
import { useJobs } from "../../lib/jobs";
import { secretName } from "../../lib/envfile";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import type { ContainerSpec, ContainerSpecAnswer, DockerDevice } from "./stackTypes";
import { stackNameOK } from "./stackTypes";
import { Terminal } from "../../components/Terminal";
import { GuestFirewallModal } from "../system/firewall/GuestFirewall";
import { tr, locale } from "../../lib/i18n";
import { useIntent } from "../../lib/intent";
import { UpdateBadge, UpdatesBar, useApplyUpdate, useDockerUpdates } from "./updates";
import { ItemMenu } from "../storage/ItemMenu";
import { imageParts, nasShare, netRates, stateTone, switchOn } from "./dockerCards";

export function DockerGuard({ children }: { children: React.ReactNode }) {
  const info = useQuery({ queryKey: ["docker-info"], queryFn: () => api.get<{ available: boolean; error?: string }>("/api/docker/info"), staleTime: 30000 });
  const install = useAction(() => api.post("/api/system/components/docker/install"));
  if (info.isLoading) return <Spinner />;
  if (!info.data?.available)
    return (
      <Card>
        <Empty icon={<Box />} title={tr("Docker Engine is not available")} text={info.data?.error ?? tr("Install Docker Engine to manage containers and applications.")} action={<Button variant="primary" loading={install.isPending} onClick={() => install.mutate()}>{tr("Install Docker")}</Button>} />
      </Card>
    );
  return <>{children}</>;
}

const name = (c: Container) => c.Names[0]?.replace(/^\//, "") ?? c.Id.slice(0, 12);

export function LogsModal({ id, title, onClose }: { id: string; title: string; onClose: () => void }) {
  const [lines, setLines] = useState<{ s: string; l: string }[]>([]);
  const [follow, setFollow] = useState(true);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    setLines([]);
    const ws = new WebSocket(wsURL(`/api/docker/containers/${id}/logs?tail=500`));
    const buf: { s: string; l: string }[] = [];
    let t: number | undefined;
    ws.onmessage = (e) => {
      try {
        buf.push(JSON.parse(e.data));
      } catch {
        buf.push({ s: "stderr", l: String(e.data) });
      }
      if (!t) t = window.setTimeout(() => { t = undefined; setLines((p) => [...p, ...buf.splice(0)].slice(-3000)); }, 100);
    };
    return () => { ws.close(); if (t) clearTimeout(t); };
  }, [id]);
  useEffect(() => {
    if (follow && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [lines, follow]);
  return (
    <Modal open onClose={onClose} title={tr("Logs — {0}", title)} wide="xl" footer={<Switch checked={follow} onChange={setFollow} label={tr("Auto-scroll")} />}>
      <div ref={box} className="mono h-[60vh] overflow-auto rounded-xl bg-[#0b0f1c] p-3 text-[12px] leading-relaxed text-[#cbd3e6]">
        {lines.length === 0 && <span className="text-[#5d6785]">{tr("Waiting for logs…")}</span>}
        {lines.map((l, i) => {
          const sp = l.l.indexOf(" ");
          const ts = sp > 0 && /^\d{4}-/.test(l.l) ? l.l.slice(0, sp) : "";
          return (
            <div key={i} className={cx("whitespace-pre-wrap break-all", l.s === "stderr" && "text-[#f6a5a5]")}>
              {ts && <span className="text-[#5d6785]">{new Date(ts).toLocaleTimeString(locale)} </span>}
              {ts ? l.l.slice(sp + 1) : l.l}
            </div>
          );
        })}
      </div>
    </Modal>
  );
}

export function ShellModal({ id, title, onClose }: { id: string; title: string; onClose: () => void }) {
  const [shell, setShell] = useState("/bin/sh");
  return (
    <Modal open onClose={onClose} title={tr("Console — {0}", title)} wide="xl" footer={
      <Select className="!w-auto" value={shell} onChange={(e) => setShell(e.target.value)}>
        <option value="/bin/sh">/bin/sh</option><option value="/bin/bash">/bin/bash</option><option value="/bin/ash">/bin/ash</option>
      </Select>
    }>
      <Terminal key={shell} path={`/api/docker/containers/${id}/exec?shell=${encodeURIComponent(shell)}`} height="60vh" />
    </Modal>
  );
}

type KV = { k: string; v: string };
type PortRow = { host: string; container: string; protocol: string; hostIp: string };
type VolRow = { source: string; target: string; readOnly: boolean };

const splitList = (v: string) => v.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean);
const kvRows = (m: Record<string, string> | undefined): KV[] => Object.entries(m ?? {}).map(([k, v]) => ({ k, v }));
const deviceLabel = (k: DockerDevice["kind"]) => ({ gpu: tr("Graphics card (all)"), "gpu-render": tr("Graphics card (video transcoding)"), nvidia: tr("NVIDIA graphics card"), serial: tr("USB serial adapter (Zigbee, Z-Wave…)"), usb: tr("USB devices (all)"), video: tr("Video capture"), sound: tr("Sound card") })[k];

/** Creates a container, or edits (recreates keeping the other settings) or duplicates one. */
export function ContainerForm({ mode, id, initial, onClose }: { mode: "create" | "edit" | "duplicate"; id?: string; initial?: ContainerSpec; onClose: () => void }) {
  const ui = useUILevel();
  const advanced = !simpleMode(ui);
  const i = initial;
  const [f, setF] = useState({
    name: mode === "duplicate" ? `${i?.name ?? ""}-copy` : i?.name ?? "", image: i?.image ?? "", restart: i?.restart || "unless-stopped", network: i?.network ?? "", privileged: i?.privileged ?? false,
    memoryMb: i?.memoryMb ?? 0, cpus: i?.cpus ?? 0, command: (i?.command ?? []).map((c) => (/\s/.test(c) ? `"${c}"` : c)).join(" "),
    capAdd: (i?.capAdd ?? []).join(", "), capDrop: (i?.capDrop ?? []).join(", "), user: i?.user ?? "", hostname: i?.hostname ?? "", dns: (i?.dns ?? []).join(", "),
    timezone: i?.timezone ?? "", logMaxSize: i?.logMaxSize ?? "", logMaxFiles: i?.logMaxFiles ?? 0,
    hcTest: i?.healthcheck?.test ?? "", hcInterval: i?.healthcheck?.interval ?? 30, hcTimeout: i?.healthcheck?.timeout ?? 10, hcRetries: i?.healthcheck?.retries ?? 3,
  });
  // A copy gets no host port of the original (they would clash).
  const [ports, setPorts] = useState<PortRow[]>((i?.ports ?? []).map((p) => ({ host: mode === "duplicate" ? "" : p.host ? String(p.host) : "", container: String(p.container), protocol: p.protocol || "tcp", hostIp: p.hostIp ?? "" })));
  const [vols, setVols] = useState<VolRow[]>(i?.volumes ?? []);
  const [env, setEnv] = useState<KV[]>(kvRows(i?.env));
  const [labels, setLabels] = useState<KV[]>(kvRows(i?.labels));
  const [devices, setDevices] = useState<string[]>(i?.devices ?? []);
  const networks = useQuery({ queryKey: ["docker-networks"], queryFn: () => api.get<{ Name: string }[]>("/api/docker/networks") });
  const devs = useQuery({ queryKey: ["docker-devices"], queryFn: () => api.get<DockerDevice[]>("/api/docker/devices"), enabled: advanced });
  const body = () => ({
    name: f.name, image: f.image, restart: f.restart, network: f.network, privileged: f.privileged, memoryMb: f.memoryMb, cpus: f.cpus, start: true,
    command: f.command ? f.command.match(/(?:[^\s"]+|"[^"]*")+/g)?.map((x) => x.replace(/^"|"$/g, "")) ?? [] : [],
    ports: ports.filter((p) => p.container).map((p) => ({ host: +p.host || 0, container: +p.container, protocol: p.protocol, hostIp: p.hostIp })),
    volumes: vols.filter((v) => v.source && v.target),
    env: Object.fromEntries(env.filter((e) => e.k).map((e) => [e.k, e.v])),
    labels: Object.fromEntries(labels.filter((e) => e.k).map((e) => [e.k, e.v])),
    devices, capAdd: splitList(f.capAdd), capDrop: splitList(f.capDrop), user: f.user.trim(), hostname: f.hostname.trim(), dns: splitList(f.dns),
    timezone: f.timezone.trim(), logMaxSize: f.logMaxSize.trim(), logMaxFiles: +f.logMaxFiles || 0,
    healthcheck: f.hcTest.trim() ? { test: f.hcTest.trim(), interval: +f.hcInterval || 0, timeout: +f.hcTimeout || 0, retries: +f.hcRetries || 0 } : undefined,
  });
  const save = useAction(() => (mode === "edit" ? api.put(`/api/docker/containers/${id}`, body()) : api.post("/api/docker/containers", body())), { onDone: onClose });
  const set = (k: keyof typeof f, v: string | number | boolean) => setF((p) => ({ ...p, [k]: v }));
  const sock = vols.some((v) => v.source.includes("docker.sock"));
  const title = mode === "edit" ? tr("Edit {0}", i?.name ?? "") : mode === "duplicate" ? tr("Duplicate {0}", i?.name ?? "") : tr("New container");
  return (
    <Modal open onClose={onClose} title={title} wide footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f.image} loading={save.isPending} onClick={() => save.mutate()}>{mode === "edit" ? tr("Apply (recreates the container)") : tr("Create and start")}</Button>
    </>}>
      <div className="space-y-5">
        {mode === "edit" && <Notice>{tr("The container is recreated with these settings; the old one is kept until the new one runs, and put back if it does not start. Data in volumes and folders stays.")}</Notice>}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("Image")} hint={tr("e.g. nginx:latest, ghcr.io/org/app:1.2")}><Input value={f.image} onChange={(e) => set("image", e.target.value)} /></Field>
          <Field label={tr("Name (optional)")}><Input value={f.name} disabled={mode === "edit"} onChange={(e) => set("name", e.target.value)} /></Field>
          <Field label={tr("Restarting")}>
            <Select value={f.restart} onChange={(e) => set("restart", e.target.value)}>
              <option value="unless-stopped">{tr("Unless stopped manually")}</option><option value="always">{tr("Always")}</option><option value="on-failure">{tr("On failure")}</option><option value="no">{tr("Never")}</option>
            </Select>
          </Field>
          <Field label={tr("Network")}>
            <Select value={f.network} onChange={(e) => set("network", e.target.value)}>
              <option value="">{tr("bridge (default)")}</option>
              {f.network && !networks.data?.some((n) => n.Name === f.network) && <option value={f.network}>{f.network}</option>}
              {networks.data?.filter((n) => n.Name !== "bridge").map((n) => <option key={n.Name} value={n.Name}>{n.Name}</option>)}
            </Select>
          </Field>
          <Field label={tr("Memory limit (MB, 0 = none)")}><Input type="number" min={0} value={f.memoryMb} onChange={(e) => set("memoryMb", +e.target.value)} /></Field>
          <Field label={tr("CPU limit (cores, 0 = none)")}><Input type="number" min={0} step={0.5} value={f.cpus} onChange={(e) => set("cpus", +e.target.value)} /></Field>
        </div>
        {f.network === "host" && <Notice tone="warn">{tr("Host network: the container uses the NAS's own network and can listen on any of its ports.")}</Notice>}
        <Field label={tr("Command (optional)")}><Input className="mono" value={f.command} onChange={(e) => set("command", e.target.value)} /></Field>

        <Rows title={tr("Ports")} add={() => setPorts([...ports, { host: "", container: "", protocol: "tcp", hostIp: "" }])}>
          {ports.map((p, k0) => (
            <div key={k0} className="flex gap-2">
              <Input placeholder={tr("Host port")} value={p.host} onChange={(e) => setPorts(ports.map((x, k) => (k === k0 ? { ...x, host: e.target.value } : x)))} />
              <Input placeholder={tr("Container port")} value={p.container} onChange={(e) => setPorts(ports.map((x, k) => (k === k0 ? { ...x, container: e.target.value } : x)))} />
              <Select className="!w-28" value={p.protocol} onChange={(e) => setPorts(ports.map((x, k) => (k === k0 ? { ...x, protocol: e.target.value } : x)))}><option>tcp</option><option>udp</option></Select>
              <IconButton title={tr("Remove")} onClick={() => setPorts(ports.filter((_, k) => k !== k0))}><X size={15} /></IconButton>
            </div>
          ))}
        </Rows>
        <Rows title={tr("Volumes")} add={() => setVols([...vols, { source: "/srv/strata/", target: "", readOnly: false }])}>
          {vols.map((v, k0) => (
            <div key={k0} className="flex items-center gap-2">
              <Input placeholder={tr("Host path or volume")} value={v.source} onChange={(e) => setVols(vols.map((x, k) => (k === k0 ? { ...x, source: e.target.value } : x)))} />
              <Input placeholder={tr("Container path")} value={v.target} onChange={(e) => setVols(vols.map((x, k) => (k === k0 ? { ...x, target: e.target.value } : x)))} />
              <Switch checked={v.readOnly} onChange={(ro) => setVols(vols.map((x, k) => (k === k0 ? { ...x, readOnly: ro } : x)))} label="RO" />
              <IconButton title={tr("Remove")} onClick={() => setVols(vols.filter((_, k) => k !== k0))}><X size={15} /></IconButton>
            </div>
          ))}
        </Rows>
        {sock && <Notice tone="warn">{tr("Giving the Docker socket to a container gives it full control of the NAS.")}</Notice>}
        <Rows title={tr("Environment variables")} add={() => setEnv([...env, { k: "", v: "" }])}>
          {env.map((e, k0) => (
            <div key={k0} className="flex gap-2">
              <Input className="mono" placeholder={tr("NAME")} value={e.k} onChange={(ev) => setEnv(env.map((x, k) => (k === k0 ? { ...x, k: ev.target.value } : x)))} />
              <Input className="mono" placeholder={tr("value")} type={secretName(e.k) ? "password" : "text"} autoComplete="off" value={e.v} onChange={(ev) => setEnv(env.map((x, k) => (k === k0 ? { ...x, v: ev.target.value } : x)))} />
              <IconButton title={tr("Remove")} onClick={() => setEnv(env.filter((_, k) => k !== k0))}><X size={15} /></IconButton>
            </div>
          ))}
        </Rows>
        <Switch checked={f.privileged} onChange={(v) => set("privileged", v)} label={tr("Privileged mode")} hint={tr("Full access to the host hardware. Avoid unless necessary.")} />
        {advanced && (
          <details className="rounded-xl border border-line p-4">
            <summary className="cursor-pointer select-none text-[13px] font-medium">{tr("More settings")}</summary>
            <div className="mt-4 space-y-5">
              <div>
                <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Devices")}</div>
                <div className="grid gap-2 sm:grid-cols-2">
                  {devs.data?.map((d) => (
                    <Checkbox key={d.path} checked={devices.includes(d.path)} onChange={(on) => setDevices(on ? [...devices, d.path] : devices.filter((x) => x !== d.path))} label={<span className="text-[13px]">{deviceLabel(d.kind)} <span className="mono text-muted text-[11.5px]">{d.path}</span></span>} />
                  ))}
                </div>
                {devs.data?.length === 0 && <div className="text-muted text-[12.5px]">{tr("No graphics card, USB adapter or capture device found.")}</div>}
                <Field label={tr("Other devices")} className="mt-2" hint={tr("Paths under /dev, comma-separated (host:container possible)")}>
                  <Input className="mono" value={devices.filter((d) => !devs.data?.some((x) => x.path === d)).join(", ")} onChange={(e) => setDevices([...devices.filter((d) => devs.data?.some((x) => x.path === d)), ...splitList(e.target.value)])} />
                </Field>
              </div>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={tr("Run as user")} hint={tr("uid:gid, e.g. 1000:1000 (empty: the image's user)")}><Input className="mono" value={f.user} onChange={(e) => set("user", e.target.value)} /></Field>
                <Field label={tr("PUID / PGID")} hint={tr("For images that read them (linuxserver.io…)")}>
                  <Button size="sm" onClick={() => setEnv([...env.filter((e) => e.k !== "PUID" && e.k !== "PGID"), { k: "PUID", v: "1000" }, { k: "PGID", v: "1000" }])}>{tr("Add PUID=1000 and PGID=1000")}</Button>
                </Field>
                <Field label={tr("Time zone")} hint={tr("Sets TZ, e.g. Europe/Paris")}>
                  <div className="flex gap-2"><Input className="mono" value={f.timezone} onChange={(e) => set("timezone", e.target.value)} /><Button size="sm" onClick={() => set("timezone", Intl.DateTimeFormat().resolvedOptions().timeZone)}>{tr("This browser's")}</Button></div>
                </Field>
                <Field label={tr("Host name")}><Input className="mono" value={f.hostname} onChange={(e) => set("hostname", e.target.value)} /></Field>
                <Field label={tr("DNS servers")} hint={tr("IP addresses, comma-separated")}><Input className="mono" value={f.dns} onChange={(e) => set("dns", e.target.value)} /></Field>
                <Field label={tr("Capabilities added")} hint={tr("e.g. NET_ADMIN, SYS_TIME")}><Input className="mono" value={f.capAdd} onChange={(e) => set("capAdd", e.target.value)} /></Field>
                <Field label={tr("Capabilities removed")}><Input className="mono" value={f.capDrop} onChange={(e) => set("capDrop", e.target.value)} /></Field>
                <Field label={tr("Log rotation: file size")} hint={tr("e.g. 10m (empty: no limit)")}><Input className="mono" value={f.logMaxSize} onChange={(e) => set("logMaxSize", e.target.value)} /></Field>
                <Field label={tr("Log rotation: files kept")}><Input type="number" min={0} max={100} value={f.logMaxFiles} onChange={(e) => set("logMaxFiles", +e.target.value)} /></Field>
              </div>
              <div>
                <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Health check")}</div>
                <div className="grid gap-3 sm:grid-cols-4">
                  <Field label={tr("Command")} className="sm:col-span-4" hint={tr("Run in the container; it is healthy when the command succeeds. e.g. curl -f http://localhost/ || exit 1")}><Input className="mono" value={f.hcTest} onChange={(e) => set("hcTest", e.target.value)} /></Field>
                  <Field label={tr("Every (s)")}><Input type="number" min={1} value={f.hcInterval} onChange={(e) => set("hcInterval", +e.target.value)} /></Field>
                  <Field label={tr("Timeout (s)")}><Input type="number" min={1} value={f.hcTimeout} onChange={(e) => set("hcTimeout", +e.target.value)} /></Field>
                  <Field label={tr("Retries")}><Input type="number" min={1} value={f.hcRetries} onChange={(e) => set("hcRetries", +e.target.value)} /></Field>
                </div>
              </div>
              <Rows title={tr("Labels")} add={() => setLabels([...labels, { k: "", v: "" }])}>
                {labels.map((e, k0) => (
                  <div key={k0} className="flex gap-2">
                    <Input className="mono" value={e.k} onChange={(ev) => setLabels(labels.map((x, k) => (k === k0 ? { ...x, k: ev.target.value } : x)))} />
                    <Input className="mono" value={e.v} onChange={(ev) => setLabels(labels.map((x, k) => (k === k0 ? { ...x, v: ev.target.value } : x)))} />
                    <IconButton title={tr("Remove")} onClick={() => setLabels(labels.filter((_, k) => k !== k0))}><X size={15} /></IconButton>
                  </div>
                ))}
              </Rows>
            </div>
          </details>
        )}
      </div>
    </Modal>
  );
}

/** Loads the settings of a container, then shows the form to edit or duplicate it. */
function EditContainer({ id, mode, onClose }: { id: string; mode: "edit" | "duplicate"; onClose: () => void }) {
  const { data, error } = useQuery({ queryKey: ["container-spec", id], queryFn: () => api.get<ContainerSpecAnswer>(`/api/docker/containers/${id}/spec`) });
  if (error) return <Modal open onClose={onClose} title={tr("Container")}><ErrorBox error={error} /></Modal>;
  if (!data) return <Modal open onClose={onClose} title={tr("Container")}><Spinner /></Modal>;
  return <ContainerForm mode={mode} id={id} initial={data.spec} onClose={onClose} />;
}

/** Turns a container into a compose stack (same settings, volumes kept). */
function ToStack({ c, onClose }: { c: Container; onClose: () => void }) {
  const nav = useNavigate();
  const [n, setN] = useState(name(c).toLowerCase().replace(/[^a-z0-9_-]+/g, "-").replace(/^[-_]+/, "").slice(0, 63));
  const [deploy, setDeploy] = useState(true);
  const [warn, setWarn] = useState<string[] | null>(null);
  const { track } = useJobs();
  const go = useAction(() => api.post<{ warnings: string[]; job?: unknown }>(`/api/docker/containers/${c.Id}/to-stack`, { name: n, deploy }), {
    onDone: (r) => { if (r.job) track(r.job); if (r.warnings.length) setWarn(r.warnings); else { onClose(); nav(`/docker/stacks/${n}`); } },
  });
  return (
    <Modal open onClose={onClose} title={tr("Turn {0} into a stack", name(c))} footer={warn ? <Button variant="primary" onClick={() => { onClose(); nav(`/docker/stacks/${n}`); }}>{tr("Open the stack")}</Button> : <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!stackNameOK(n)} loading={go.isPending} onClick={() => go.mutate()}>{tr("Create the stack")}</Button>
    </>}>
      <div className="space-y-4">
        <div className="text-muted text-[12.5px]">{tr("A compose file is written from the settings of this container (image, ports, folders, volumes, variables…), so you can edit, update and back it up as a stack.")}</div>
        <Field label={tr("Stack name")} hint={tr("lowercase letters, digits, - and _")}><Input value={n} onChange={(e) => setN(e.target.value.toLowerCase())} /></Field>
        <Switch checked={deploy} onChange={setDeploy} label={tr("Replace the container by the stack now")} hint={tr("The container is removed and the stack started with the same name, ports and data. Otherwise the stack is only saved.")} />
        {warn && <Notice tone="warn">{tr("Not carried over: {0}", warn.join(", "))}</Notice>}
      </div>
    </Modal>
  );
}

function Rows({ title, add, children }: { title: string; add: () => void; children: React.ReactNode }) {
  return (
    <div>
      <div className="mb-2 flex items-center justify-between text-[12.5px] font-medium text-muted">{title}<Button size="sm" variant="ghost" icon={<Plus size={13} />} onClick={add}>{tr("Add")}</Button></div>
      <div className="space-y-2">{children}</div>
    </div>
  );
}

function Detail({ id, onClose }: { id: string; onClose: () => void }) {
  const { data, isLoading } = useQuery({ queryKey: ["container", id], queryFn: () => api.get<Record<string, unknown>>(`/api/docker/containers/${id}`) });
  return (
    <Modal open onClose={onClose} title={tr("Container inspection")} wide="xl">
      {isLoading ? <Spinner /> : <pre className="mono max-h-[65vh] overflow-auto rounded-xl bg-[#0b0f1c] p-4 text-[#cbd3e6]">{JSON.stringify(data, null, 2)}</pre>}
    </Modal>
  );
}

type NetRate = Record<string, { rx: number; tx: number }>;

/** One bar of a card (processor or memory). */
function UseBar({ label, value, text }: { label: string; value: number; text: string }) {
  return (
    <div>
      <div className="mb-1 flex justify-between gap-2 text-[11.5px]"><span className="text-muted">{label}</span><span className="tabular-nums">{text}</span></div>
      <div className="h-1.5 overflow-hidden rounded-full bg-line" role="progressbar" aria-label={label} aria-valuenow={Math.round(value)} aria-valuemin={0} aria-valuemax={100}>
        <div className={cx("h-full rounded-full transition-all", value >= 90 ? "bg-danger" : value >= 75 ? "bg-warn" : "bg-accent")} style={{ width: `${Math.max(0, Math.min(100, value))}%` }} />
      </div>
    </div>
  );
}

const stateText = (s: string) => ({ running: tr("Running"), paused: tr("Paused"), restarting: tr("Restarting"), exited: tr("Stopped"), created: tr("Not started"), dead: tr("Broken"), removing: tr("Removing") })[s] ?? s;

export default function Containers() {
  const { confirm } = useUI();
  const [logs, setLogs] = useState<Container | null>(null);
  const [shell, setShell] = useState<Container | null>(null);
  const [inspect, setInspect] = useState<string | null>(null);
  const [fw, setFw] = useState<string | null>(null);
  const [create, setCreate] = useState(false);
  const [edit, setEdit] = useState<{ id: string; mode: "edit" | "duplicate" } | null>(null);
  const [toStack, setToStack] = useState<Container | null>(null);
  const advanced = !simpleMode(useUILevel());
  const [filter, setFilter] = useState("");
  useIntent("docker", (i) => setFilter(i.name));
  const qc = useQueryClient();
  const { data, isLoading, error } = useQuery({ queryKey: ["containers"], queryFn: () => api.get<Container[]>("/api/docker/containers"), refetchInterval: 5000 });
  const stats = useQuery({ queryKey: ["container-stats"], queryFn: () => api.get<Record<string, ContainerStats>>("/api/docker/stats"), refetchInterval: 5000 });
  const info = useQuery({ queryKey: ["docker-info"], queryFn: () => api.get<{ info?: { NCPU?: number } }>("/api/docker/info"), staleTime: 30000 });
  const health = useQuery({ queryKey: ["docker-health"], queryFn: () => api.get<ContainerHealth[]>("/api/docker/health"), refetchInterval: 30000 });
  const act = useAction((p: { id: string; action: string }) => api.post(`/api/docker/containers/${p.id}/${p.action}`));
  // The switch of a card: the server brings the container to the asked state (nothing if it is already there).
  const power = useAction((p: { id: string; on: boolean }) => api.post(`/api/docker/containers/${p.id}/power`, { on: p.on }), { onDone: () => qc.invalidateQueries({ queryKey: ["containers"] }) });
  const del = useAction((id: string) => api.del(`/api/docker/containers/${id}`), { success: tr("Container deleted") });
  const updates = useDockerUpdates();
  const update = useApplyUpdate();
  const host = location.hostname;
  const list = (data ?? []).filter((c) => !filter || name(c).includes(filter) || c.Image.includes(filter));
  // Network speeds: the counters of two answers apart.
  const [net, setNet] = useState<NetRate>({});
  const prev = useRef<{ at: number; s: Record<string, ContainerStats> } | null>(null);
  useEffect(() => {
    if (!stats.data) return;
    const at = stats.dataUpdatedAt;
    const p = prev.current;
    if (p && p.at === at) return;
    setNet(netRates(p?.s, stats.data, p ? (at - p.at) / 1000 : 0));
    prev.current = { at, s: stats.data };
  }, [stats.data, stats.dataUpdatedAt]);
  const ncpu = info.data?.info?.NCPU;

  return (
    <div>
      <PageHeader title={tr("Containers")} subtitle={tr("Docker Engine management")} icon={<Box size={20} />} actions={<>
        <Input className="!w-52" placeholder={tr("Filter…")} value={filter} onChange={(e) => setFilter(e.target.value)} />
        <Button variant="primary" icon={<Plus size={15} />} onClick={() => setCreate(true)}>{tr("New container")}</Button>
      </>} />
      <DockerGuard>
        <ErrorBox error={error} />
        <UpdatesBar />
        {isLoading ? <Spinner /> : !list.length ? <Card><Empty icon={<Box />} title={tr("No containers")} text={tr("Install an application from the App Center or create a container.")} /></Card> : (
          <div className="@container"><div className="grid gap-4 @2xl:grid-cols-2 @5xl:grid-cols-3" data-container-cards>
            {list.map((c) => {
              const st = stats.data?.[c.Id];
              const running = c.State === "running";
              const bad = health.data?.find((h) => h.id === c.Id);
              const stack = c.Labels["com.docker.compose.project"];
              const upd = updates.data?.containers.find((u) => u.id === c.Id)?.status === "available";
              const ports = [...new Map(c.Ports.filter((p) => p.PublicPort).map((p) => [`${p.PublicPort}/${p.Type}`, p])).values()];
              const img = imageParts(c.Image);
              const cpu = st ? nasShare(st.cpuPercent, ncpu) : 0;
              const mem = st && st.memLimit > 0 ? (st.memUsage / st.memLimit) * 100 : 0;
              const n = net[c.Id];
              const busy = power.isPending && power.variables?.id === c.Id;
              const askDelete = async () => {
                if (await confirm({ title: tr("Delete {0}?", name(c)), text: stack ? tr("This container belongs to the stack \"{0}\": it will be recreated on the next deployment.", stack) : tr("The container will be stopped and deleted. Its named volumes are kept."), danger: true })) del.mutate(c.Id);
              };
              return (
                <Card key={c.Id} pad={false} data-container={name(c)} data-state={c.State}>
                  <div className="p-4">
                    <div className="flex items-start gap-3">
                      <div className={cx("flex h-10 w-10 shrink-0 items-center justify-center rounded-xl", running ? "bg-accent-soft text-accent" : "bg-panel-2 text-muted")}><Box size={19} /></div>
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <button className="min-w-0 truncate text-left font-semibold hover:text-accent" onClick={() => setInspect(c.Id)} title={tr("Details")}>{name(c)}</button>
                          <Badge tone={stateTone(c.State)} dot>{stateText(c.State)}</Badge>
                          {bad && <Badge tone="warn" title={`${bad.reason}\n${bad.lastLogs}`}>{tr("Crashing")}</Badge>}
                        </div>
                        <div className="mt-0.5 truncate text-[12px] text-muted" title={c.Image} data-image-line>
                          {img.name}{img.version && <> · {img.version}</>}{stack && <> · {stack}</>}
                        </div>
                      </div>
                      <Switch checked={switchOn(c.State)} disabled={busy || c.State === "removing" || c.State === "dead"} aria-label={tr("Run {0}", name(c))} onChange={(on) => power.mutate({ id: c.Id, on })} />
                    </div>
                    {upd && <div className="mt-2"><UpdateBadge /></div>}
                    <div className="mt-3 grid grid-cols-2 gap-3">
                      <UseBar label={tr("Processor")} value={cpu} text={st ? `${cpu < 1 && cpu > 0 ? "< 1" : Math.round(cpu)} %` : "—"} />
                      <UseBar label={tr("Memory")} value={mem} text={st ? bytes(st.memUsage) : "—"} />
                    </div>
                    <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11.5px] text-muted">
                      <span className="inline-flex items-center gap-1" title={tr("Sent")}><ArrowUp size={12} />{running && n ? `${bytes(n.tx)}/s` : "—"}</span>
                      <span className="inline-flex items-center gap-1" title={tr("Received")}><ArrowDown size={12} />{running && n ? `${bytes(n.rx)}/s` : "—"}</span>
                      {ports.map((p) => p.Type === "tcp" ? (
                        <a key={`${p.PublicPort}${p.Type}`} href={`http://${host}:${p.PublicPort}`} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 rounded-md bg-accent-soft px-1.5 py-0.5 text-[11.5px] text-accent hover:underline">{p.PublicPort}<ExternalLink size={10} /></a>
                      ) : <Badge key={`${p.PublicPort}${p.Type}`}>{p.PublicPort}/udp</Badge>)}
                    </div>
                  </div>
                  <div className="flex items-center justify-end gap-1 border-t border-line bg-panel-2/50 px-3 py-1.5">
                    {running && <IconButton title={tr("Terminal")} onClick={() => setShell(c)}><SquareTerminal size={15} /></IconButton>}
                    <IconButton title={tr("Logs")} onClick={() => setLogs(c)}><FileText size={15} /></IconButton>
                    {upd && <IconButton title={tr("Update")} className="!text-warn" onClick={() => update.mutate({ container: c.Id })}><ArrowUpCircle size={15} /></IconButton>}
                    <ItemMenu label={name(c)} actions={[
                      { label: tr("Terminal"), icon: <SquareTerminal size={15} />, hidden: !running, onClick: () => setShell(c) },
                      { label: tr("Logs"), icon: <FileText size={15} />, onClick: () => setLogs(c) },
                      { label: tr("Details"), icon: <Info size={15} />, onClick: () => setInspect(c.Id) },
                      { label: tr("Restart"), icon: <RotateCw size={15} />, separator: true, hidden: !running, onClick: () => act.mutate({ id: c.Id, action: "restart" }) },
                      { label: tr("Pause"), icon: <Pause size={15} />, hidden: !running || !advanced, onClick: () => act.mutate({ id: c.Id, action: "pause" }) },
                      { label: tr("Resume"), icon: <Play size={15} />, separator: true, hidden: c.State !== "paused", onClick: () => act.mutate({ id: c.Id, action: "unpause" }) },
                      { label: tr("Firewall"), icon: <ShieldCheck size={15} />, onClick: () => setFw(name(c)) },
                      { label: tr("Edit"), icon: <Pencil size={15} />, hidden: !advanced || !!stack, onClick: () => setEdit({ id: c.Id, mode: "edit" }) },
                      { label: tr("Duplicate"), icon: <CopyPlus size={15} />, hidden: !advanced, onClick: () => setEdit({ id: c.Id, mode: "duplicate" }) },
                      { label: tr("Turn into a stack"), icon: <Package size={15} />, hidden: !advanced || !!stack, onClick: () => setToStack(c) },
                      { label: tr("Delete"), icon: <Trash2 size={15} />, danger: true, separator: true, onClick: () => void askDelete() },
                    ]} />
                  </div>
                </Card>
              );
            })}
          </div></div>
        )}
        {(act.isPending || power.isPending) && <div className="mt-3"><Notice>{tr("Operation in progress…")}</Notice></div>}
      </DockerGuard>
      {logs && <LogsModal id={logs.Id} title={name(logs)} onClose={() => setLogs(null)} />}
      {shell && <ShellModal id={shell.Id} title={name(shell)} onClose={() => setShell(null)} />}
      {inspect && <Detail id={inspect} onClose={() => setInspect(null)} />}
      {fw && <GuestFirewallModal kind="docker" name={fw} onClose={() => setFw(null)} />}
      {create && <ContainerForm mode="create" onClose={() => setCreate(false)} />}
      {edit && <EditContainer id={edit.id} mode={edit.mode} onClose={() => setEdit(null)} />}
      {toStack && <ToStack c={toStack} onClose={() => setToStack(null)} />}
    </div>
  );
}
