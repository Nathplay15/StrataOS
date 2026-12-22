import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, CheckCircle2, HelpCircle, Replace, XCircle } from "lucide-react";
import { api, q } from "../lib/api";
import { bytes, cx } from "../lib/format";
import { locale, srv, srvKey, tr } from "../lib/i18n";
import type { Disk, DiskVerdict } from "../lib/types";
import { AreaChart } from "./charts";
import { Badge, Button, ErrorBox, Progress, Spinner, Tabs } from "./ui";

/** One SMART reading of the health history (nil fields: not reported). */
export type HistoryPoint = { t: number; re?: number; pe?: number; un?: number; crc?: number; me?: number; tp?: number; poh?: number; us?: number; sp?: number; wr?: number };

export type Wear = { percentUsed?: number; spare?: number; written?: number; endurance?: number; writeRate?: number; rateDays?: number; remainingDays?: number };

export type SsdCache = { kind: "lvm" | "l2arc" | "slog"; name: string; mode?: string; hitRatio: number; reads: number; series?: { t: number; ratio: number; reads: number }[] };

export type SsdWear = { device: string; model: string; serial: string; kind: string; wear: Wear; caches: SsdCache[]; advice: string[] };

type History = { device: string; model: string; serial: string; kind: string; points: HistoryPoint[]; wear?: Wear; forecast?: { days: number; field: string }; verdict?: DiskVerdict };

const historyQuery = (device: string) => ({ queryKey: ["smart-history", device], queryFn: () => api.get<History>(`/api/storage/disks/history${q({ device })}`) });

/** The verdict of a disk in a few words. */
export const verdictLabel = (v: DiskVerdict["level"]) =>
  ({ ok: tr("Healthy"), watch: tr("To watch"), soon: tr("To replace in the coming weeks"), now: tr("To replace now"), unknown: tr("No health data") })[v];

const verdictTone = { ok: "text-ok", watch: "text-warn", soon: "text-warn", now: "text-danger", unknown: "text-muted" } as const;
const verdictBox = { ok: "border-line", watch: "border-warn/30 bg-warn/5", soon: "border-warn/40 bg-warn/10", now: "border-danger/40 bg-danger/10", unknown: "border-line" } as const;

function VerdictIcon({ level }: { level: DiskVerdict["level"] }) {
  if (level === "ok") return <CheckCircle2 size={16} className="shrink-0" />;
  if (level === "now") return <XCircle size={16} className="shrink-0" />;
  if (level === "unknown") return <HelpCircle size={16} className="shrink-0" />;
  return <AlertTriangle size={16} className="shrink-0" />;
}

/** Damaged sectors of a reading: reallocated plus unreadable (pending and
 *  offline uncorrectable mostly count the same sectors), as the server counts them. */
const damaged = (p: HistoryPoint) => (p.re === undefined && p.pe === undefined && p.un === undefined ? undefined : (p.re ?? 0) + Math.max(p.pe ?? 0, p.un ?? 0));

/** The value the trend chart of a verdict follows, and its title. */
function trendOf(field: string | undefined): { label: string; get: (p: HistoryPoint) => number | undefined; color: string; fmt: (v: number) => string } {
  switch (field) {
    case "sectors": return { label: tr("Damaged sectors, last 30 days"), get: damaged, color: "var(--danger)", fmt: (v) => v.toFixed(0) };
    case "me": return { label: tr("Media errors, last 30 days"), get: (p) => p.me, color: "var(--danger)", fmt: (v) => v.toFixed(0) };
    case "us": return { label: tr("SSD wear, last 30 days"), get: (p) => p.us, color: "var(--warn)", fmt: (v) => `${v.toFixed(0)} %` };
    case "sp": return { label: tr("Spare cells, last 30 days"), get: (p) => p.sp, color: "var(--warn)", fmt: (v) => `${v.toFixed(0)} %` };
    case "crc": return { label: tr("Cable errors, last 30 days"), get: (p) => p.crc, color: "#0ea5e9", fmt: (v) => v.toFixed(0) };
  }
  return { label: tr("Temperature, last 30 days"), get: (p) => p.tp, color: "var(--accent)", fmt: (v) => tr("{0} °C", v.toFixed(0)) };
}

/** The health card of a disk: the verdict, its reason in one sentence, a
 *  small trend chart, and the way to replace it when it is time. */
export function HealthCard({ disk, onReplace }: { disk: Disk; onReplace?: () => void }) {
  const v = disk.health;
  const { data } = useQuery({ ...historyQuery(disk.path), enabled: !!v && v.level !== "unknown", staleTime: 5 * 60e3 });
  if (!v) return null;
  const t = trendOf(v.field);
  const from = Date.now() / 1000 - 30 * 86400;
  const values = (data?.points ?? []).filter((p) => p.t >= from).map(t.get).filter((x): x is number => x !== undefined);
  const replace = v.level === "soon" || v.level === "now";
  return (
    <div data-disk-health={v.level} className={cx("mt-3 rounded-lg border p-2.5", verdictBox[v.level])}>
      <div className={cx("flex items-center gap-2 text-[13px] font-semibold", verdictTone[v.level])}><VerdictIcon level={v.level} />{verdictLabel(v.level)}</div>
      <div className="mt-0.5 text-[12.5px]">{srvKey(v.reason, v.args)}</div>
      {values.length > 1 && (
        <div className="mt-2">
          <div className="mb-0.5 text-[11px] text-muted">{t.label}</div>
          <AreaChart height={40} series={[{ label: t.label, color: t.color, values }]} format={t.fmt} />
        </div>
      )}
      {replace && (onReplace
        ? <div className="mt-2"><Button size="sm" variant={v.level === "now" ? "primary" : undefined} icon={<Replace size={14} />} onClick={onReplace}>{tr("Replace this disk")}</Button></div>
        : <div className="mt-1.5 text-[12px] text-muted">{tr("No other disk keeps a copy of its data: back up what it holds, then put a new disk in its place.")}</div>)}
    </div>
  );
}

/** Where a disk is plugged in, from its port (api: sata:N, sas:N, nvme:N, usb). */
export function portLabel(port?: string): string {
  if (!port) return "";
  const [bus, n] = port.split(":");
  switch (bus) {
    case "sata": return tr("SATA port {0}", n);
    case "sas": return tr("SAS port {0}", n);
    case "nvme": return tr("NVMe slot {0}", n);
    case "usb": return tr("USB");
  }
  return port;
}

/** Wear of the SSDs and the caches they hold (Disks, LVM). */
export function useSsdWear() {
  return useQuery({ queryKey: ["ssd-wear"], queryFn: () => api.get<SsdWear[]>("/api/storage/ssd-wear"), refetchInterval: 60000 });
}

export const wearTone = (p?: number) => (p === undefined ? "neutral" : p >= 90 ? "danger" : p >= 80 ? "warn" : "ok");

function remaining(days?: number): string {
  if (days === undefined) return "";
  if (days <= 0) return tr("rated endurance reached");
  const m = Math.max(1, Math.round(days / 30));
  if (m >= 120) return tr("more than 10 years left at this rate");
  if (m >= 24) return tr("about {0} years left at this rate", Math.floor(m / 12));
  return tr("about {0} months left at this rate", m);
}

const cacheLabel = (c: SsdCache) =>
  c.kind === "lvm" ? tr("LVM cache of {0}", c.name) : c.kind === "l2arc" ? tr("ZFS read cache (L2ARC) of {0}", c.name) : tr("ZFS log device (SLOG) of {0}", c.name);

/** Compact wear line of an SSD, for its disk card. */
export function WearLine({ w }: { w: SsdWear }) {
  const p = w.wear.percentUsed;
  return (
    <div className="mt-3 space-y-1.5 rounded-lg bg-panel-2/60 p-2.5 text-[12px]">
      <div className="flex items-center justify-between gap-2">
        <span className="text-muted">{tr("SSD wear")}</span>
        <span className="font-medium">{p === undefined ? "—" : `${p} %`}</span>
      </div>
      {p !== undefined && <Progress value={p} tone={wearTone(p) === "neutral" ? "accent" : (wearTone(p) as "ok" | "warn" | "danger")} />}
      <div className="text-muted">
        {[w.wear.written !== undefined && tr("{0} written", bytes(w.wear.written)), remaining(w.wear.remainingDays)].filter(Boolean).join(" · ")}
      </div>
      {w.caches.map((c) => <div key={c.kind + c.name}><Badge tone="accent">{cacheLabel(c)}</Badge></div>)}
      {w.caches.length > 0 && <ul className="list-disc space-y-0.5 pl-4 text-muted">{w.advice.map((a) => <li key={a}>{srv(a)}</li>)}</ul>}
    </div>
  );
}

/** Wear, cache efficiency and advice of the SSD holding a cache (LVM page). */
export function CacheWear({ w, cache }: { w: SsdWear; cache?: SsdCache }) {
  const p = w.wear.percentUsed;
  const series = (cache?.series ?? []).filter((s) => s.ratio >= 0);
  return (
    <div className="mt-2 space-y-2 rounded-lg border border-line p-3 text-[12.5px]">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
        <span className="font-medium">{w.model || w.device}</span>
        <span className="text-muted">{tr("Wear: {0}", p === undefined ? "—" : `${p} %`)}</span>
        {w.wear.written !== undefined && <span className="text-muted">{tr("Written: {0}", bytes(w.wear.written))}{w.wear.endurance ? ` / ${tr("about {0} rated (estimated)", bytes(w.wear.endurance))}` : ""}</span>}
        {w.wear.writeRate !== undefined && <span className="text-muted">{tr("{0} a day over {1} days", bytes(w.wear.writeRate), Math.round(w.wear.rateDays ?? 0))}</span>}
        {w.wear.remainingDays !== undefined && <span className="text-muted">{remaining(w.wear.remainingDays)}</span>}
        {cache && cache.hitRatio >= 0 && <span className="text-muted">{tr("{0} % of reads from the SSD over 30 days", Math.round(cache.hitRatio))}</span>}
      </div>
      {p !== undefined && <Progress value={p} tone={wearTone(p) === "neutral" ? "accent" : (wearTone(p) as "ok" | "warn" | "danger")} />}
      {series.length > 1 && (
        <div>
          <div className="mb-1 text-[11.5px] text-muted">{tr("Reads served by the SSD (%)")}</div>
          <AreaChart height={70} max={100} series={[{ label: tr("Hit ratio"), color: "var(--ok)", values: series.map((s) => s.ratio) }]} format={(v) => `${v.toFixed(0)} %`} />
        </div>
      )}
      <ul className="list-disc space-y-0.5 pl-5 text-muted">
        {w.advice.map((a) => <li key={a}>{srv(a)}</li>)}
      </ul>
    </div>
  );
}

const ranges = [
  { id: "7", label: tr("7 days"), days: 7 },
  { id: "30", label: tr("30 days"), days: 30 },
  { id: "365", label: tr("1 year"), days: 365 },
  { id: "all", label: tr("All"), days: 0 },
] as const;
type RangeId = (typeof ranges)[number]["id"];

const counters: { key: keyof HistoryPoint; label: string; color: string }[] = [
  { key: "re", label: tr("Reallocated sectors"), color: "var(--danger)" },
  { key: "pe", label: tr("Pending sectors"), color: "var(--warn)" },
  { key: "un", label: tr("Unreadable sectors"), color: "#a855f7" },
  { key: "crc", label: tr("Cable (CRC) errors"), color: "#0ea5e9" },
  { key: "me", label: tr("Media errors"), color: "#f97316" },
];

const day = (t: number) => new Date(t * 1000).toLocaleDateString(locale, { dateStyle: "medium" });

/** SMART history of a disk: counters, temperature, SSD wear. */
export function SmartHistory({ device }: { device: string }) {
  const { data, isLoading, error } = useQuery(historyQuery(device));
  const [range, setRange] = useState<RangeId>("30");
  if (isLoading) return <Spinner />;
  if (error) return <ErrorBox error={error} />;
  if (!data || data.points.length === 0) return <div className="text-muted text-[13px]">{tr("No history yet: a reading is recorded every hour while the disk is awake (sleeping disks are not woken up).")}</div>;
  const days = ranges.find((r) => r.id === range)!.days;
  const from = days ? Date.now() / 1000 - days * 86400 : 0;
  const pts = data.points.filter((p) => p.t >= from);
  const has = (k: keyof HistoryPoint) => pts.some((p) => p[k] !== undefined);
  const vals = (k: keyof HistoryPoint) => pts.filter((p) => p[k] !== undefined).map((p) => p[k] as number);
  const first = pts[0], last = pts[pts.length - 1];
  const shownCounters = counters.filter((c) => has(c.key));
  const worse = shownCounters.filter((c) => first && last && (last[c.key] as number) > (first[c.key] as number));
  return (
    <div className="space-y-5">
      <Tabs tabs={ranges.map((r) => ({ id: r.id, label: r.label }))} value={range} onChange={setRange} />
      {pts.length === 0 ? <div className="text-muted text-[13px]">{tr("No reading in this period.")}</div> : <>
        <div className="text-[12px] text-muted">{pts.length === 1
          ? tr("One reading so far ({0}): the graphs fill in day after day.", day(first.t))
          : tr("{0} readings from {1} to {2}", pts.length, day(first.t), day(last.t))}</div>
        {data.forecast && (() => {
          const d = Math.max(1, Math.round(data.forecast.days));
          const label = counters.find((c) => c.key === data.forecast!.field)?.label.toLowerCase() ?? data.forecast.field;
          return (
            <div>
              <Badge tone={d < 30 ? "danger" : "warn"}>{tr("Likely to fail in about {0} days", d)}</Badge>{" "}
              <span className="text-[12px] text-muted">{tr("The {0} keep climbing: dead sectors never heal, plan a replacement and check the backups.", label)}</span>
            </div>
          );
        })()}
        {worse.length > 0 && (
          <div className="rounded-xl border border-warn/30 bg-warn/10 px-4 py-3 text-[13px] text-warn">
            <b>{tr("Getting worse:")}</b>{" "}{worse.map((c) => tr("{0} {1} → {2}", c.label.toLowerCase(), first[c.key] as number, last[c.key] as number)).join(", ")}
          </div>
        )}
        {shownCounters.length > 0 && (
          <div>
            <div className="mb-1 text-[12.5px] font-medium">{tr("Error counters")}</div>
            {shownCounters.every((c) => vals(c.key).every((v) => v === 0))
              ? <div className="text-[12.5px] text-ok">{tr("All counters stayed at zero.")}</div>
              : <AreaChart height={110} series={shownCounters.map((c) => ({ label: c.label, color: c.color, values: vals(c.key) }))} format={(v) => v.toFixed(0)} />}
          </div>
        )}
        {has("tp") && (
          <div>
            <div className="mb-1 text-[12.5px] font-medium">{tr("Temperature")}</div>
            <AreaChart height={90} series={[{ label: "°C", color: "var(--accent)", values: vals("tp") }]} format={(v) => tr("{0} °C", v.toFixed(0))} />
            <div className="mt-1 text-[11.5px] text-muted">{tr("Min {0} °C, max {1} °C", Math.min(...vals("tp")), Math.max(...vals("tp")))}</div>
          </div>
        )}
        {(has("us") || has("wr")) && (
          <div className={cx("grid gap-4", has("us") && has("wr") && "sm:grid-cols-2")}>
            {has("us") && (
              <div>
                <div className="mb-1 text-[12.5px] font-medium">{tr("SSD wear (%)")}</div>
                <AreaChart height={90} max={100} series={[{ label: tr("Used"), color: "var(--warn)", values: vals("us") }]} format={(v) => `${v.toFixed(0)} %`} />
              </div>
            )}
            {has("wr") && (
              <div>
                <div className="mb-1 text-[12.5px] font-medium">{tr("Data written")}</div>
                <AreaChart height={90} series={[{ label: tr("Total"), color: "#0ea5e9", values: vals("wr") }]} format={(v) => bytes(v)} />
              </div>
            )}
          </div>
        )}
        {data.wear && (
          <div className="rounded-xl bg-panel-2 p-3 text-[12.5px]">
            {[
              data.wear.percentUsed !== undefined && tr("Wear: {0}", `${data.wear.percentUsed} %`),
              data.wear.spare !== undefined && tr("Spare cells: {0}", `${data.wear.spare} %`),
              data.wear.writeRate !== undefined && tr("{0} a day over {1} days", bytes(data.wear.writeRate), Math.round(data.wear.rateDays ?? 0)),
              remaining(data.wear.remainingDays),
            ].filter(Boolean).join(" · ")}
          </div>
        )}
      </>}
    </div>
  );
}
