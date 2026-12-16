import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Activity, AppWindow, ArchiveRestore, Bot, Bug, CalendarClock, Camera, GitCompare, Images, CheckCircle2, Edit3, History, Play, Plus, ShieldCheck, Sparkles, Trash2, XCircle } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { Schedule, ScheduleTarget } from "../../lib/types";
import { ago, bytes, cx, dateTime } from "../../lib/format";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, useUI } from "../../components/ui";
import { locale, tr, srv, trn } from "../../lib/i18n";
import { RestoreWizard } from "../../components/RestoreWizard";

type ShareTarget = { share: string; kind: Schedule["targetKind"]; value: string; subvolume?: string; whole?: boolean };
type Targets = { snapshot: ScheduleTarget[]; scrub: ScheduleTarget[]; disks: ScheduleTarget[]; shares?: ShareTarget[] };
type Snap = { name: string; time: string; keep: boolean; locked?: boolean };

const typeInfo = {
  snapshot: { label: tr("Snapshot"), icon: <Camera size={15} />, tone: "accent" as const },
  scrub: { label: tr("Verification"), icon: <ShieldCheck size={15} />, tone: "ok" as const },
  smart: { label: tr("SMART test"), icon: <Activity size={15} />, tone: "warn" as const },
  appupdate: { label: tr("App updates"), icon: <AppWindow size={15} />, tone: "accent" as const },
  antivirus: { label: tr("Antivirus scan"), icon: <Bug size={15} />, tone: "danger" as const },
  action: { label: tr("Action"), icon: <Play size={15} />, tone: "accent" as const },
  report: { label: tr("AI report"), icon: <Bot size={15} />, tone: "accent" as const },
};

// Weekday names in the interface language, Sunday first (cron numbering).
const days = Array.from({ length: 7 }, (_, i) => new Intl.DateTimeFormat(locale, { weekday: "long" }).format(new Date(2024, 0, 7 + i)));

/* ---------- Schedule <-> cron ---------- */

export type Freq = "hourly" | "daily" | "weekly" | "monthly" | "custom";
export interface Plan { freq: Freq; minute: number; hour: number; weekday: number; monthday: number; every: number; cron: string }

export function toCron(p: Plan): string {
  switch (p.freq) {
    case "hourly": return p.every > 1 ? `${p.minute} */${p.every} * * *` : `${p.minute} * * * *`;
    case "daily": return `${p.minute} ${p.hour} * * *`;
    case "weekly": return `${p.minute} ${p.hour} * * ${p.weekday}`;
    case "monthly": return `${p.minute} ${p.hour} ${p.monthday} * *`;
    default: return p.cron;
  }
}

export function fromCron(cron: string): Plan {
  const base: Plan = { freq: "custom", minute: 0, hour: 2, weekday: 0, monthday: 1, every: 1, cron };
  const f = cron.trim().split(/\s+/);
  if (f.length !== 5) return base;
  const [mi, h, dom, mon, dow] = f;
  const n = (s: string) => /^\d+$/.test(s);
  if (!n(mi) || mon !== "*") return base;
  const m = +mi;
  if (h === "*" && dom === "*" && dow === "*") return { ...base, freq: "hourly", minute: m };
  const ev = h.match(/^\*\/(\d+)$/);
  if (ev && dom === "*" && dow === "*") return { ...base, freq: "hourly", minute: m, every: +ev[1] };
  if (!n(h)) return base;
  if (dom === "*" && dow === "*") return { ...base, freq: "daily", minute: m, hour: +h };
  if (dom === "*" && n(dow)) return { ...base, freq: "weekly", minute: m, hour: +h, weekday: +dow % 7 };
  if (n(dom) && dow === "*") return { ...base, freq: "monthly", minute: m, hour: +h, monthday: +dom };
  return base;
}

const hm = (h: number, m: number) => `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}`;

export function describeCron(cron: string): string {
  const p = fromCron(cron);
  switch (p.freq) {
    case "hourly": return p.every > 1 ? tr("Every {0} h at :{1}", p.every, String(p.minute).padStart(2, "0")) : tr("Every hour at :{0}", String(p.minute).padStart(2, "0"));
    case "daily": return tr("Every day at {0}", hm(p.hour, p.minute));
    case "weekly": return tr("Every {0} at {1}", days[p.weekday], hm(p.hour, p.minute));
    case "monthly": return tr("On day {0} of every month at {1}", p.monthday, hm(p.hour, p.minute));
    default: return tr("cron \"{0}\"", cron);
  }
}

export function ScheduleEditor({ plan, onChange }: { plan: Plan; onChange: (p: Plan) => void }) {
  const cron = toCron(plan);
  const preview = useQuery({ queryKey: ["cron-preview", cron], queryFn: () => api.get<string[]>(`/api/schedules/preview${q({ cron })}`), retry: false });
  const set = (k: Partial<Plan>) => onChange({ ...plan, ...k });
  const time = (
    <Field label={tr("Time")}>
      <Input type="time" value={hm(plan.hour, plan.minute)} onChange={(e) => { const [h, m] = e.target.value.split(":").map(Number); if (!isNaN(h)) set({ hour: h, minute: m }); }} />
    </Field>
  );
  return (
    <div className="space-y-3 rounded-xl border border-line p-4">
      <div className="flex flex-wrap gap-1">
        {(["hourly", "daily", "weekly", "monthly", "custom"] as Freq[]).map((f) => (
          <button key={f} type="button" onClick={() => set(f === "custom" ? { freq: f, cron } : { freq: f })} className={cx("rounded-lg px-3 py-1.5 text-[12.5px]", plan.freq === f ? "bg-accent text-white" : "bg-panel-2 text-muted hover:text-fg")}>
            {{ hourly: tr("Hourly"), daily: tr("Daily"), weekly: tr("Weekly"), monthly: tr("Monthly"), custom: tr("Custom (cron)") }[f]}
          </button>
        ))}
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        {plan.freq === "hourly" && (
          <>
            <Field label={tr("Every (hours)")}><Input type="number" min={1} max={23} value={plan.every} onChange={(e) => set({ every: Math.max(1, +e.target.value) })} /></Field>
            <Field label={tr("Every minute")}><Input type="number" min={0} max={59} value={plan.minute} onChange={(e) => set({ minute: Math.min(59, Math.max(0, +e.target.value)) })} /></Field>
          </>
        )}
        {plan.freq === "daily" && time}
        {plan.freq === "weekly" && (
          <>
            <Field label={tr("Day")}><Select value={plan.weekday} onChange={(e) => set({ weekday: +e.target.value })}>{days.map((d, i) => <option key={d} value={i}>{d}</option>)}</Select></Field>
            {time}
          </>
        )}
        {plan.freq === "monthly" && (
          <>
            <Field label={tr("Day of the month")} hint={tr("1 to 28 to fall on every month")}><Input type="number" min={1} max={31} value={plan.monthday} onChange={(e) => set({ monthday: Math.min(31, Math.max(1, +e.target.value)) })} /></Field>
            {time}
          </>
        )}
        {plan.freq === "custom" && (
          <Field label={tr("Cron expression")} className="sm:col-span-2" hint={tr("minute hour day month weekday — e.g. 0 */6 * * * (every 6 h), 30 1 * * 1-5")}><Input className="mono" value={plan.cron} onChange={(e) => set({ cron: e.target.value })} /></Field>
        )}
      </div>
      <div className="text-[12px] text-muted">
        {preview.error ? <span className="text-danger">{(preview.error as Error).message}</span> : preview.data?.length ? <>{tr("Next runs:")}{" "}{preview.data.slice(0, 3).map((d) => dateTime(d)).join(" · ")}</> : null}
      </div>
    </div>
  );
}

/* ---------- Task editor ---------- */

const blank: Schedule = { id: "", name: "", type: "snapshot", cron: "0 0 * * *", enabled: true, targetKind: "zfs", target: "", keepCount: 14, keepDays: 0, smartTest: "short", history: [] };

function TaskModal({ initial, targets, onClose }: { initial: Schedule | null; targets: Targets; onClose: () => void }) {
  const editing = !!initial;
  const [s, setS] = useState<Schedule>(initial ?? blank);
  const [plan, setPlan] = useState<Plan>(fromCron((initial ?? blank).cron));
  const [named, setNamed] = useState(editing);
  const set = (k: Partial<Schedule>) => setS((p) => ({ ...p, ...k }));
  const stacks = useQuery({ queryKey: ["stacks"], queryFn: () => api.get<{ name: string }[]>("/api/docker/stacks"), enabled: s.type === "appupdate" });
  const stackOptions: ScheduleTarget[] = [{ kind: "stacks", value: "all", label: tr("All running applications") }, ...(stacks.data ?? []).map((x) => ({ kind: "stacks" as const, value: x.name, label: x.name }))];
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<{ name: string; path: string }[]>("/api/shares"), enabled: s.type === "antivirus" });
  const pathOptions: ScheduleTarget[] = [{ kind: "path", value: "all", label: tr("All storage") }, ...(shares.data ?? []).map((x) => ({ kind: "path" as const, value: x.path, label: tr("Share {0}", x.name) }))];
  // Action targets: the VMs, LXC containers and Docker containers of the NAS.
  // The same answers (and cache keys) as the Routines page: lists inside an object.
  const vms = useQuery({ queryKey: ["vms"], queryFn: () => api.get<{ vms: { name: string }[] }>("/api/vms"), enabled: s.type === "action" && s.targetKind === "vm" });
  const lxcs = useQuery({ queryKey: ["lxc"], queryFn: () => api.get<{ containers: { name: string }[] }>("/api/lxc"), enabled: s.type === "action" && s.targetKind === "lxc" });
  const containers = useQuery({ queryKey: ["docker-containers"], queryFn: () => api.get<{ Names: string[]; Id: string }[]>("/api/docker/containers"), enabled: s.type === "action" && s.targetKind === "docker" });
  const actionOptions: string[] = s.targetKind === "vm" ? (vms.data?.vms ?? []).map((v) => v.name)
    : s.targetKind === "lxc" ? (lxcs.data?.containers ?? []).map((x) => x.name)
    : (containers.data ?? []).map((c) => c.Names[0]?.replace(/^\//, "") ?? c.Id.slice(0, 12));
  const options = s.type === "snapshot" ? targets.snapshot : s.type === "scrub" ? targets.scrub : s.type === "appupdate" ? stackOptions : s.type === "antivirus" ? pathOptions : [];
  const current = options.find((o) => o.kind === s.targetKind && o.value === s.target);
  const selectedDisks = s.target === "all" ? [] : s.target.split(/[\s,]+/).filter(Boolean);

  // Pick a valid default target when the type changes.
  useEffect(() => {
    if (s.type === "smart") {
      if (s.targetKind !== "disks") set({ targetKind: "disks", target: "all" });
    } else if (s.type === "report") {
      if (s.target !== "" || s.targetKind !== "zfs") set({ targetKind: "zfs", target: "" });
    } else if (s.type === "action") {
      if (!["vm", "lxc", "docker", "downloads"].includes(s.targetKind)) set({ targetKind: "vm" as Schedule["targetKind"] });
      if (s.targetKind !== "downloads" && !actionOptions.includes(s.target) && actionOptions[0]) set({ target: actionOptions[0] });
    } else if (!options.some((o) => o.kind === s.targetKind && o.value === s.target) && options[0]) {
      set({ targetKind: options[0].kind, target: options[0].value, subvolume: "" });
    }
  }, [s.type, s.targetKind, actionOptions.join(",")]);

  // Suggest a name until the user types one.
  useEffect(() => {
    if (named) return;
    const what = s.type === "smart" ? (s.smartTest === "long" ? "long" : "court") : s.type === "action" ? `${s.action ?? "stop"} ${s.target}` : s.type === "report" ? "" : current?.label ?? "";
    set({ name: `${typeInfo[s.type].label} ${what}`.trim() });
  }, [s.type, s.target, s.smartTest, s.action, named]);

  const payload = { ...s, cron: toCron(plan) };
  const save = useAction(() => (editing ? api.put(`/api/schedules/${s.id}`, payload) : api.post("/api/schedules", payload)), { success: editing ? tr("Task updated") : tr("Task created"), onDone: onClose });

  return (
    <Modal open onClose={onClose} title={editing ? tr("Edit \"{0}\"", s.name) : tr("New scheduled task")} wide footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!s.name || (s.type !== "smart" && s.type !== "report" && !s.target)} onClick={() => save.mutate()}>{editing ? tr("Save") : tr("Create")}</Button>
    </>}>
      <div className="space-y-5">
        <div className="@container"><div className="grid gap-2 @xl:grid-cols-2 @3xl:grid-cols-4">
          {(Object.keys(typeInfo) as Schedule["type"][]).map((t) => (
            <button key={t} type="button" disabled={editing} onClick={() => set({ type: t })} className={cx("flex items-center gap-2 rounded-xl border px-3 py-2.5 text-left transition disabled:opacity-60", s.type === t ? "border-accent bg-accent-soft" : "border-line bg-panel-2 hover:border-accent/40")}>
              {typeInfo[t].icon}
              <div>
                <div className="font-medium text-[13px]">{typeInfo[t].label}</div>
                <div className="text-muted text-[11.5px]">{{ snapshot: tr("ZFS, Btrfs or LVM thin, with retention"), scrub: tr("RAID, ZFS pool, Btrfs"), smart: tr("Disk self-test"), appupdate: tr("New Docker images, data kept"), antivirus: tr("ClamAV, with quarantine"), action: tr("Start, stop or restart a VM or a container, or pause/resume/limit the download queue"), report: tr("The assistant writes a report, sent as a notification") }[t]}</div>
              </div>
            </button>
          ))}
        </div></div>

        <Field label={tr("Name")}><Input value={s.name} onChange={(e) => { setNamed(true); set({ name: e.target.value }); }} /></Field>

        {s.type === "report" ? (
          <Field label={tr("Instructions for the assistant")} hint={tr("Empty: a default summary of the NAS (health, events, backups, new photos).")}>
            <textarea className="input h-24 w-full text-[12.5px]" value={s.prompt ?? ""} onChange={(e) => set({ prompt: e.target.value })} placeholder={tr("Every Monday: summarize the NAS health, the new photos and the failed backups…")} />
          </Field>
        ) : s.type === "action" ? (
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={tr("Action")}>
              {s.targetKind === "downloads" ? (
                <Select value={s.action?.startsWith("limit:") ? "limit" : (s.action ?? "pause")} onChange={(e) => set({ action: e.target.value === "limit" ? "limit:256" : e.target.value as "pause" | "resume" })}>
                  <option value="pause">{tr("Pause")}</option>
                  <option value="resume">{tr("Resume")}</option>
                  <option value="limit">{tr("Set a speed limit (KiB/s)…")}</option>
                </Select>
              ) : (
                <Select value={s.action ?? "stop"} onChange={(e) => set({ action: e.target.value as "start" | "stop" | "restart" })}>
                  <option value="start">{tr("Start")}</option>
                  <option value="stop">{tr("Stop")}</option>
                  <option value="restart">{tr("Restart")}</option>
                </Select>
              )}
            </Field>
            <Field label={tr("On")}>
              <Select value={s.targetKind} onChange={(e) => { set({ targetKind: e.target.value as Schedule["targetKind"], target: "" }); }}>
                <option value="vm">{tr("A virtual machine")}</option>
                <option value="lxc">{tr("An LXC container")}</option>
                <option value="docker">{tr("A Docker container")}</option>
                <option value="downloads">{tr("The download queue")}</option>
              </Select>
            </Field>
            {s.targetKind === "downloads" ? (
              s.action?.startsWith("limit:") ? (
                <Field label={tr("Limit (KiB/s, 0 = unlimited)")}>
                  <Input type="number" min={0} value={s.action.slice(6)} onChange={(e) => set({ action: `limit:${Math.max(0, parseInt(e.target.value, 10) || 0)}` })} />
                </Field>
              ) : (
                <Field label={tr("Target")} hint={tr("The whole queue")}><Input value={tr("Download queue")} disabled /></Field>
              )
            ) : (
              <Field label={tr("Target")}>
                <Select value={s.target} onChange={(e) => set({ target: e.target.value })}>
                  {actionOptions.length === 0 && <option value="">{tr("None found")}</option>}
                  {actionOptions.map((o) => <option key={o} value={o}>{o}</option>)}
                </Select>
              </Field>
            )}
          </div>
        ) : s.type !== "smart" ? (
          options.length === 0 ? (
            <Notice tone="warn">{s.type === "snapshot" ? tr("No ZFS dataset or Btrfs volume: snapshots require one of the two.") : s.type === "appupdate" ? tr("No application installed.") : tr("No RAID array, ZFS pool or Btrfs volume to check.")}</Notice>
          ) : (
            <div className="grid gap-4 sm:grid-cols-2">
              {s.type === "snapshot" && !!targets.shares?.length && (
                <Field label={tr("Shared folder")} className="sm:col-span-2" hint={tr("Picks the volume, sub-volume or dataset that holds it. A folder that is not a sub-volume or dataset of its own is snapshotted with its whole volume.")}>
                  <Select value="" onChange={(e) => { const t = targets.shares!.find((x) => x.share === e.target.value); if (t) { setNamed(true); set({ targetKind: t.kind, target: t.value, subvolume: t.subvolume ?? "", name: tr("Snapshots of {0}", t.share) }); } }}>
                    <option value="">{tr("Choose a shared folder…")}</option>
                    {targets.shares.map((t) => <option key={t.share} value={t.share}>{t.share}{t.whole ? ` (${tr("whole volume")})` : ""}</option>)}
                  </Select>
                </Field>
              )}
              <Field label={tr("Target")} className={s.targetKind === "btrfs" && s.type === "snapshot" ? "" : "sm:col-span-2"}>
                <Select value={`${s.targetKind}|${s.target}`} onChange={(e) => { const [k, ...v] = e.target.value.split("|"); set({ targetKind: k as Schedule["targetKind"], target: v.join("|"), subvolume: "" }); }}>
                  {options.map((o) => <option key={`${o.kind}|${o.value}`} value={`${o.kind}|${o.value}`}>{o.label}</option>)}
                </Select>
              </Field>
              {s.type === "snapshot" && s.targetKind === "btrfs" && (
                <Field label="Sous-volume">
                  <Select value={s.subvolume ?? ""} onChange={(e) => set({ subvolume: e.target.value })}>
                    <option value="">{tr("Entire volume")}</option>
                    {current?.subvolumes?.map((sv) => <option key={sv} value={sv}>{sv}</option>)}
                  </Select>
                </Field>
              )}
            </div>
          )
        ) : (
          <div className="space-y-3">
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={tr("Test type")}>
                <Select value={s.smartTest} onChange={(e) => set({ smartTest: e.target.value as "short" | "long" })}>
                  <option value="short">{tr("Short (~2 min)")}</option>
                  <option value="long">{tr("Long (full read, several hours)")}</option>
                </Select>
              </Field>
              <div className="pt-7"><Switch checked={s.target === "all"} onChange={(v) => set({ target: v ? "all" : targets.disks[0]?.value ?? "" })} label={tr("All disks")} /></div>
            </div>
            {s.target !== "all" && (
              <div className="grid gap-2 sm:grid-cols-2">
                {targets.disks.map((d) => (
                  <Checkbox key={d.value} checked={selectedDisks.includes(d.value)} label={d.label} onChange={(v) => set({ target: (v ? [...selectedDisks, d.value] : selectedDisks.filter((x) => x !== d.value)).join(" ") })} />
                ))}
              </div>
            )}
          </div>
        )}

        {s.type === "antivirus" && (
          <Field label={tr("Infected files")}>
            <Select value={s.avAction ?? "quarantine"} onChange={(e) => set({ avAction: e.target.value as "report" | "quarantine" })}>
              <option value="quarantine">{tr("Quarantine (can be restored from Antivirus)")}</option>
              <option value="report">{tr("Report only")}</option>
            </Select>
          </Field>
        )}
        {s.type === "snapshot" && (
          <div className="space-y-3 rounded-xl border border-line p-4">
            <div className="font-medium text-[13px]">{tr("Retention")}</div>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={tr("Keep the last N")} hint={tr("0 = no limit on count")}><Input type="number" min={0} value={s.keepCount ?? 0} onChange={(e) => set({ keepCount: Math.max(0, +e.target.value) })} /></Field>
              <Field label={tr("Keep for (days)")} hint={tr("0 = no limit on age")}><Input type="number" min={0} value={s.keepDays ?? 0} onChange={(e) => set({ keepDays: Math.max(0, +e.target.value) })} /></Field>
            </div>
            <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
              <Field label={tr("Hourly")}><Input type="number" min={0} value={s.keepHourly ?? 0} onChange={(e) => set({ keepHourly: Math.max(0, +e.target.value) })} /></Field>
              <Field label={tr("Daily")}><Input type="number" min={0} value={s.keepDaily ?? 0} onChange={(e) => set({ keepDaily: Math.max(0, +e.target.value) })} /></Field>
              <Field label={tr("Weekly")}><Input type="number" min={0} value={s.keepWeekly ?? 0} onChange={(e) => set({ keepWeekly: Math.max(0, +e.target.value) })} /></Field>
              <Field label={tr("Monthly")}><Input type="number" min={0} value={s.keepMonthly ?? 0} onChange={(e) => set({ keepMonthly: Math.max(0, +e.target.value) })} /></Field>
            </div>
            <div className="flex flex-wrap items-center gap-2 text-[12px] text-muted">
              {tr("Suggestions:")}
              <button type="button" className="rounded bg-panel-2 px-2 py-0.5 hover:text-fg" onClick={() => { set({ keepCount: 0, keepDays: 0, keepHourly: 24, keepDaily: 7, keepWeekly: 4, keepMonthly: 6 }); setPlan(fromCron("0 * * * *")); }}>{tr("Hourly: 24 h, 7 d, 4 w, 6 m")}</button>
              <button type="button" className="rounded bg-panel-2 px-2 py-0.5 hover:text-fg" onClick={() => { set({ keepCount: 0, keepDays: 0, keepHourly: 0, keepDaily: 14, keepWeekly: 8, keepMonthly: 12 }); setPlan(fromCron("0 0 * * *")); }}>{tr("Daily: 14 d, 8 w, 12 m")}</button>
            </div>
            <div className="text-[12px] text-muted">{tr("Hourly, daily, weekly and monthly keep the newest snapshot of each of the last N hours, days, weeks and months; with one of them set, every rule adds what it keeps. Without them, a snapshot must satisfy both the count and the age.")}</div>
            <Field label={tr("Lock each snapshot for (days)")} hint={tr("Ransomware protection: no one can delete a locked snapshot before its date, not even an administrator. 0 = no lock.")}><Input type="number" min={0} max={3650} value={s.lockDays ?? 0} onChange={(e) => set({ lockDays: Math.max(0, +e.target.value) })} /></Field>
            {s.targetKind === "zfs" && <Switch checked={!!s.recursive} onChange={(v) => set({ recursive: v })} label={tr("Include child datasets")} hint={tr("Atomic recursive snapshot (zfs snapshot -r)")} />}
            <div className="text-[12px] text-muted">{tr("Only snapshots created by this task are deleted; the most recent one is always kept. Manual snapshots are never touched.")}</div>
          </div>
        )}

        <div>
          <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Schedule")}</div>
          <ScheduleEditor plan={plan} onChange={setPlan} />
        </div>
        <Switch checked={s.enabled} onChange={(v) => set({ enabled: v })} label={tr("Task active")} />
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function HistoryModal({ s, onClose }: { s: Schedule; onClose: () => void }) {
  return (
    <Modal open onClose={onClose} title={tr("History — {0}", s.name)} wide>
      {s.history.length === 0 ? <Empty icon={<History />} title={tr("No runs")} /> : (
        <div className="space-y-2">
          {s.history.map((h, i) => (
            <div key={i} className="flex items-start gap-3 rounded-xl bg-panel-2 px-4 py-3">
              {h.status === "success" ? <CheckCircle2 size={17} className="mt-0.5 shrink-0 text-ok" /> : <XCircle size={17} className="mt-0.5 shrink-0 text-danger" />}
              <div className="min-w-0 flex-1">
                <div className="text-[13px]">{srv(h.message)}</div>
                <div className="text-muted text-[11.5px]">{dateTime(h.started)} · {h.duration < 1 ? "<1" : h.duration.toFixed(0)} s{h.manual ? tr(" · started manually") : ""}</div>
              </div>
            </div>
          ))}
        </div>
      )}
    </Modal>
  );
}

function retentionLabel(s: Schedule) {
  return [s.keepCount ? tr("Last {0}", s.keepCount) : "", s.keepDays ? tr("{0} d", s.keepDays) : "", s.keepHourly ? tr("{0} hourly", s.keepHourly) : "", s.keepDaily ? tr("{0} daily", s.keepDaily) : "", s.keepWeekly ? tr("{0} weekly", s.keepWeekly) : "", s.keepMonthly ? tr("{0} monthly", s.keepMonthly) : ""].filter(Boolean).join(" / ");
}

/** Snapshots a task made, newest first, with what its retention keeps; restore from them. */
function SnapshotsModal({ s, onClose, onRestore }: { s: Schedule; onClose: () => void; onRestore: () => void }) {
  const { data, isLoading, error } = useQuery({ queryKey: ["schedule-snapshots", s.id], queryFn: () => api.get<Snap[]>(`/api/schedules/${s.id}/snapshots`) });
  const [compare, setCompare] = useState(false);
  return (
    <Modal open onClose={onClose} wide title={tr("Snapshots — {0}", s.name)} footer={<>
      <Button icon={<GitCompare size={15} />} disabled={!data?.length || data.length < 2} onClick={() => setCompare(!compare)}>{compare ? tr("List the snapshots") : tr("Compare two snapshots")}</Button>
      <Button icon={<ArchiveRestore size={15} />} onClick={onRestore}>{tr("Browse and restore…")}</Button>
      <Button onClick={onClose}>{tr("Close")}</Button>
    </>}>
      <ErrorBox error={error} />
      {isLoading ? <Spinner /> : !data?.length ? <Empty icon={<Camera />} title={tr("No snapshots yet")} /> : compare ? (
        <SnapshotDiff s={s} snaps={data} />
      ) : (
        <>
          <div className="max-h-[60vh] space-y-1 overflow-y-auto">
            {data.map((x) => (
              <div key={x.name} className={cx("flex items-center gap-3 rounded-lg px-3 py-1.5 text-[12.5px]", x.keep ? "bg-panel-2" : "bg-warn/10")}>
                <span className="w-40 shrink-0">{dateTime(x.time)}</span>
                <span className="mono min-w-0 flex-1 truncate text-muted">{x.name}</span>
                {x.locked && <Badge tone="accent">{tr("Locked")}</Badge>}
                {!x.keep && <Badge tone="warn">{tr("Deleted at the next run")}</Badge>}
              </div>
            ))}
          </div>
          <p className="mt-3 text-[12px] text-muted">{trn(data.length, "{0} version kept, rule: {1}", "{0} versions kept, rule: {1}", retentionLabel(s))}</p>
        </>
      )}
    </Modal>
  );
}

type DiffEntry = { path: string; name: string; dir?: boolean; change: "added" | "deleted" | "modified"; size?: number };

/** What was added, removed and modified between two snapshots of the task. */
function SnapshotDiff({ s, snaps }: { s: Schedule; snaps: Snap[] }) {
  const [from, setFrom] = useState(snaps[1]?.name ?? "");
  const [to, setTo] = useState(snaps[0]?.name ?? "");
  const enabled = from !== "" && to !== "" && from !== to;
  const { data, isLoading, error } = useQuery({
    queryKey: ["schedule-diff", s.id, from, to],
    queryFn: () => api.get<{ changes: DiffEntry[]; truncated: boolean }>(`/api/schedules/${s.id}/snapshot-diff?${q({ from, to })}`),
    enabled,
  });
  const changes = data?.changes ?? [];
  const counts = {
    added: changes.filter((c) => c.change === "added").length,
    deleted: changes.filter((c) => c.change === "deleted").length,
    modified: changes.filter((c) => c.change === "modified").length,
  };
  const tone = { added: "ok", deleted: "danger", modified: "warn" } as const;
  const label = { added: tr("Added"), deleted: tr("Deleted"), modified: tr("Modified") };
  return (
    <div className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("From (older)")}>
          <Select value={from} onChange={(e) => setFrom(e.target.value)}>
            {snaps.map((x) => <option key={x.name} value={x.name}>{dateTime(x.time)}</option>)}
          </Select>
        </Field>
        <Field label={tr("To (newer)")}>
          <Select value={to} onChange={(e) => setTo(e.target.value)}>
            {snaps.map((x) => <option key={x.name} value={x.name}>{dateTime(x.time)}</option>)}
          </Select>
        </Field>
      </div>
      {!enabled ? <div className="text-[12.5px] text-muted">{tr("Pick two different snapshots to see what changed between them.")}</div> : isLoading ? <Spinner /> : (
        <>
          <ErrorBox error={error} />
          <div className="flex flex-wrap gap-2 text-[12.5px]">
            <Badge tone="ok">{tr("{0} added", counts.added)}</Badge>
            <Badge tone="warn">{tr("{0} modified", counts.modified)}</Badge>
            <Badge tone="danger">{tr("{0} deleted", counts.deleted)}</Badge>
            {data?.truncated && <Badge tone="warn">{tr("List truncated")}</Badge>}
          </div>
          {changes.length === 0 ? <Empty icon={<GitCompare />} title={tr("Nothing changed between these two snapshots")} /> : (
            <div className="max-h-[50vh] overflow-y-auto rounded-xl border border-border">
              <table className="table">
                <thead><tr><th>{tr("Path")}</th><th>{tr("Change")}</th><th className="text-right">{tr("Size")}</th></tr></thead>
                <tbody>
                  {changes.map((c) => (
                    <tr key={c.path}>
                      <td className="max-w-[420px] truncate text-[12.5px]" title={c.path}><span className={c.dir ? "font-medium" : ""}>{c.dir ? c.path + "/" : c.path}</span></td>
                      <td><Badge tone={tone[c.change]}>{label[c.change]}</Badge></td>
                      <td className="whitespace-nowrap text-right text-muted text-[12px]">{c.dir ? "" : bytes(c.size ?? 0)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </div>
  );
}

function targetLabel(s: Schedule, targets?: Targets) {
  if (s.type === "report") return s.prompt ? (s.prompt.length > 48 ? s.prompt.slice(0, 48) + "…" : s.prompt) : tr("Default summary");
  if (s.type === "smart") return s.target === "all" ? tr("All disks") : s.target;
  if (s.type === "appupdate") return s.target === "all" ? tr("All running applications") : s.target;
  if (s.type === "antivirus") return s.target === "all" ? tr("All storage") : s.target;
  const list = s.type === "snapshot" ? targets?.snapshot : targets?.scrub;
  const t = list?.find((o) => o.kind === s.targetKind && o.value === s.target);
  return (t?.label ?? s.target) + (s.subvolume ? ` / ${s.subvolume}` : "");
}

export default function Schedules() {
  const { confirm } = useUI();
  const [edit, setEdit] = useState<Schedule | null | undefined>(undefined);
  const [hist, setHist] = useState<Schedule | null>(null);
  const [snaps, setSnaps] = useState<Schedule | null>(null);
  const [restore, setRestore] = useState<string | null>(null);
  const { data, isLoading, error } = useQuery({ queryKey: ["schedules"], queryFn: () => api.get<Schedule[]>("/api/schedules"), refetchInterval: 10000 });
  const targets = useQuery({ queryKey: ["schedule-targets"], queryFn: () => api.get<Targets>("/api/schedules/targets") });
  const toggle = useAction((s: Schedule) => api.put(`/api/schedules/${s.id}`, { ...s, enabled: !s.enabled }));
  const run = useAction((id: string) => api.post(`/api/schedules/${id}/run`));
  const del = useAction((id: string) => api.del(`/api/schedules/${id}`), { success: tr("Task deleted") });
  const defaults = useAction(() => api.post<{ created: number }>("/api/schedules/defaults"), { success: (r) => (r.created ? trn(r.created, "{0} recommended task added", "{0} recommended tasks added") : tr("The recommended plan is already in place")) });

  return (
    <div>
      <PageHeader title={tr("Scheduled tasks")} subtitle={tr("Automatic snapshots, integrity checks and SMART tests")} icon={<CalendarClock size={20} />} actions={<>
        <Button icon={<Sparkles size={15} />} loading={defaults.isPending} onClick={() => defaults.mutate()}>{tr("Recommended plan")}</Button>
        <Button variant="primary" icon={<Plus size={15} />} disabled={!targets.data} onClick={() => setEdit(null)}>{tr("New task")}</Button>
      </>} />
      <ErrorBox error={error || targets.error} />
      {isLoading ? <Spinner /> : !data?.length ? (
        <Card>
          <Empty icon={<CalendarClock />} title={tr("No scheduled tasks")} text={tr("The recommended plan creates a monthly scrub per array and per pool, daily snapshots kept for 14 days, a short SMART test every week and a long test every month.")}
            action={<div className="flex gap-2"><Button variant="primary" icon={<Sparkles size={15} />} onClick={() => defaults.mutate()}>{tr("Create the recommended plan")}</Button><Button onClick={() => setEdit(null)}>{tr("Custom task")}</Button></div>} />
        </Card>
      ) : (
        <Card pad={false}>
          <div className="overflow-x-auto">
            <table className="table">
              <thead><tr><th>{tr("Task")}</th><th>{tr("Target")}</th><th>{tr("Schedule")}</th><th>{tr("Last run")}</th><th>{tr("Next")}</th><th>{tr("Active")}</th><th /></tr></thead>
              <tbody>
                {data.map((s) => {
                  const last = s.history[0];
                  const ti = typeInfo[s.type];
                  return (
                    <tr key={s.id} className={s.enabled ? "" : "opacity-60"}>
                      <td>
                        <div className="flex items-center gap-2.5">
                          <span className={cx("flex h-8 w-8 shrink-0 items-center justify-center rounded-lg", { accent: "bg-accent-soft text-accent", ok: "bg-ok/10 text-ok", warn: "bg-warn/10 text-warn", danger: "bg-danger/10 text-danger" }[ti.tone])}>{ti.icon}</span>
                          <div>
                            <div className="whitespace-nowrap font-medium">{s.name}</div>
                            <div className="whitespace-nowrap text-muted text-[11.5px]">{ti.label}{s.type === "snapshot" && ` · ${retentionLabel(s)}`}{s.type === "smart" && ` · ${s.smartTest === "long" ? "long" : "court"}`}</div>
                          </div>
                        </div>
                      </td>
                      <td className="whitespace-nowrap text-[12.5px]">{targetLabel(s, targets.data)}</td>
                      <td className="whitespace-nowrap text-[12.5px]">{describeCron(s.cron)}</td>
                      <td className="whitespace-nowrap text-[12.5px]">
                        {s.running ? <Badge tone="accent" dot>{tr("In progress")}</Badge> : last ? (
                          <button onClick={() => setHist(s)} className="flex items-center gap-1.5 text-left hover:underline" title={srv(last.message)}>
                            {last.status === "success" ? <CheckCircle2 size={14} className="text-ok" /> : <XCircle size={14} className="text-danger" />}
                            {ago(last.started)}
                          </button>
                        ) : <span className="text-muted">{tr("Never")}</span>}
                      </td>
                      <td className="whitespace-nowrap text-[12.5px] text-muted">{s.enabled && s.nextRun ? dateTime(s.nextRun) : "—"}</td>
                      <td><Switch aria-label={tr("Active")} checked={s.enabled} onChange={() => toggle.mutate(s)} /></td>
                      <td className="text-right whitespace-nowrap">
                        <IconButton title={tr("Run now")} disabled={s.running} onClick={() => run.mutate(s.id)}><Play size={15} /></IconButton>
                        {s.type === "snapshot" && <IconButton title={tr("Snapshots")} onClick={() => setSnaps(s)}><Images size={15} /></IconButton>}
                        <IconButton title={tr("History")} onClick={() => setHist(s)}><History size={15} /></IconButton>
                        <IconButton title={tr("Edit")} disabled={!targets.data} onClick={() => setEdit(s)}><Edit3 size={15} /></IconButton>
                        <IconButton title={tr("Delete")} className="hover:!text-danger" onClick={async () => { if (await confirm({ title: tr("Delete \"{0}\"?", s.name), text: tr("The task will no longer run. Snapshots already created are kept."), danger: true })) del.mutate(s.id); }}><Trash2 size={15} /></IconButton>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Card>
      )}
      <p className="mt-4 text-[12px] text-muted">{tr("Tasks run at the NAS local time. A run missed while the NAS is off is not made up. Failures trigger a notification (Settings → Notifications).")}</p>
      {edit !== undefined && targets.data && <TaskModal initial={edit} targets={targets.data} onClose={() => setEdit(undefined)} />}
      {hist && <HistoryModal s={data?.find((x) => x.id === hist.id) ?? hist} onClose={() => setHist(null)} />}
      {snaps && <SnapshotsModal s={snaps} onClose={() => setSnaps(null)} onRestore={() => { setRestore(snaps.targetKind === "lvm" ? `lvm:${snaps.target}` : ""); setSnaps(null); }} />}
      {restore !== null && <RestoreWizard initialSource={restore || undefined} onClose={() => setRestore(null)} />}
    </div>
  );
}
