import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bell, CalendarClock, Edit3, Moon, Play, Plus, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { Schedule, SmartResult } from "../../lib/types";
import { ago, cx, dateTime } from "../../lib/format";
import { locale, srv, tr } from "../../lib/i18n";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, Select, Spinner, Switch, useUI } from "../../components/ui";
import { AppLink } from "../../components/AppLink";
import { cronOf, defaultFreq, freqOf, type TestFreq } from "./testPlan";

// Storage › Disks › Test plans (0.24): the scheduled SMART tests of the
// disks. A plan is a scheduled task of type "smart" (the recommended
// maintenance plan of the setup makes two): it is edited here or in
// Control Panel › Scheduled tasks, one scheduler for both.

export type DiskOption = { id: string; device: string; key: string; model: string; serial?: string; kind?: string; external?: boolean; standby?: boolean };
export type TestPlansInfo = { plans: Schedule[]; disks: DiskOption[]; spindownMin: number; skipDays: number };

export const useTestPlans = () => useQuery({ queryKey: ["test-plans"], queryFn: () => api.get<TestPlansInfo>("/api/storage/test-plans"), refetchInterval: 20000 });
export const useSmartResults = () => useQuery({ queryKey: ["smart-results"], queryFn: () => api.get<SmartResult[]>("/api/storage/disks/smart-results"), refetchInterval: 30000 });

// Weekdays, Monday first, in the interface language (cron numbers, Sunday 0).
const WEEK = [1, 2, 3, 4, 5, 6, 0];
const dayName = (d: number, style: "short" | "long" = "short") => new Intl.DateTimeFormat(locale, { weekday: style }).format(new Date(2024, 0, 7 + d));
const hm = (h: number, m: number) => `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}`;

export const kindText = (k?: string) => (k === "long" ? tr("Extended test") : tr("Quick test"));

/** When a plan runs, in words. */
export function freqText(cron: string): string {
  const f = freqOf(cron);
  if (f.kind === "weekly") {
    if (f.days.length === 7) return tr("Every day at {0}", hm(f.hour, f.minute));
    return tr("Every {0} at {1}", WEEK.filter((d) => f.days.includes(d)).map((d) => dayName(d, f.days.length === 1 ? "long" : "short")).join(", "), hm(f.hour, f.minute));
  }
  if (f.kind === "monthly") return tr("On day {0} of every month at {1}", f.day, hm(f.hour, f.minute));
  return tr("cron \"{0}\"", cron);
}

const statusTone: Record<SmartResult["status"], "ok" | "danger" | "warn" | "neutral" | "accent"> = { passed: "ok", failed: "danger", aborted: "warn", running: "accent", skipped: "neutral", unsupported: "neutral" };
export const statusText = (s: SmartResult["status"]) => ({ passed: tr("Passed"), failed: tr("Failed"), aborted: tr("Interrupted"), running: tr("Running"), skipped: tr("Left asleep"), unsupported: tr("Not supported") })[s];
export const ResultBadge = ({ r }: { r: SmartResult }) => <Badge tone={statusTone[r.status]} dot>{statusText(r.status)}</Badge>;

/** The disks of a plan, in words. */
function disksText(target: string, disks: DiskOption[]): string {
  if (!target || target === "all") return tr("All internal disks");
  return target.split(/[,\s]+/).filter(Boolean).map((id) => {
    const d = disks.find((x) => x.id === id || x.device === id);
    return d ? d.model : tr("{0} (not connected)", id.replace(/^.*\//, ""));
  }).join(", ");
}

export function TestPlans({ simple }: { simple: boolean }) {
  const { confirm } = useUI();
  const qc = useQueryClient();
  const info = useTestPlans();
  const results = useSmartResults();
  const [edit, setEdit] = useState<Schedule | "new" | null>(null);
  const refresh = () => { qc.invalidateQueries({ queryKey: ["test-plans"] }); qc.invalidateQueries({ queryKey: ["schedules"] }); qc.invalidateQueries({ queryKey: ["smart-results"] }); };
  const toggle = useAction((p: Schedule) => api.put(`/api/schedules/${p.id}`, { ...p, enabled: !p.enabled }), { onDone: refresh });
  const run = useAction((p: Schedule) => api.post(`/api/schedules/${p.id}/run`), { success: tr("Test plan started"), onDone: refresh });
  const del = useAction((p: Schedule) => api.del(`/api/schedules/${p.id}`), { success: tr("Test plan deleted"), onDone: refresh });
  const data = info.data;
  if (info.isLoading) return <Spinner />;
  if (info.error || !data) return <ErrorBox error={info.error} />;
  const all = results.data ?? [];
  // The disks with their results: the ones plugged in, then the others seen.
  const keys = [...data.disks.filter((d) => !d.external || all.some((r) => r.disk === d.key)).map((d) => d.key), ...all.map((r) => r.disk)].filter((k, i, a) => a.indexOf(k) === i);

  return (
    <div className="space-y-5" data-test-plans>
      <Card title={tr("Test plans")} actions={<Button size="sm" variant="primary" icon={<Plus size={14} />} onClick={() => setEdit("new")} data-new-test-plan>{tr("New plan")}</Button>} pad={false}>
        {!data.plans.length ? (
          <Empty icon={<CalendarClock />} title={tr("No test plan")} text={tr("A test plan checks the disks regularly: a quick test every week and an extended test every month find a failing disk before it loses data.")} />
        ) : (
          <div className="divide-y divide-line">
            {data.plans.map((p) => {
              const last = all.filter((r) => r.plan === p.id);
              const failed = last.filter((r) => r.status === "failed" && last.find((x) => x.disk === r.disk) === r);
              return (
                <div key={p.id} className="flex flex-wrap items-center gap-3 px-5 py-3.5" data-test-plan={p.name}>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2 text-[14px] font-medium">
                      {p.name}
                      <Badge tone={p.smartTest === "long" ? "accent" : "neutral"}>{kindText(p.smartTest)}</Badge>
                      {p.recommended && <Badge tone="ok">{tr("Maintenance plan")}</Badge>}
                      {failed.length > 0 && <Badge tone="danger" dot>{tr("A disk failed its test")}</Badge>}
                    </div>
                    <div className="mt-0.5 text-[12.5px] text-muted">
                      {[freqText(p.cron), disksText(p.target, data.disks), p.enabled && p.nextRun ? tr("next {0}", dateTime(p.nextRun)) : !p.enabled ? tr("Paused") : ""].filter(Boolean).join(" · ")}
                    </div>
                    {!simple && p.history[0] && <div className="mt-0.5 text-[12px] text-muted">{tr("Last run {0}: {1}", ago(p.history[0].started), srv(p.history[0].message ?? p.history[0].status))}</div>}
                  </div>
                  <Switch checked={p.enabled} onChange={() => toggle.mutate(p)} aria-label={tr("Plan active")} />
                  <IconButton title={tr("Run now")} onClick={() => run.mutate(p)} disabled={p.running}><Play size={15} /></IconButton>
                  <IconButton title={tr("Edit")} onClick={() => setEdit(p)}><Edit3 size={15} /></IconButton>
                  <IconButton title={tr("Delete")} onClick={async () => { if (await confirm({ title: tr("Delete the plan {0}?", p.name), text: tr("The disks will no longer be tested on this schedule. Their past results stay."), confirm: tr("Delete"), danger: true })) del.mutate(p); }}><Trash2 size={15} /></IconButton>
                </div>
              );
            })}
          </div>
        )}
      </Card>
      <Notice><Moon size={15} className="mt-0.5 shrink-0" /><span>{tr("A quick test leaves a sleeping disk asleep when it was tested less than {0} days ago. Extended tests always run, at night is best.", data.skipDays)}</span></Notice>

      <Card title={tr("Results by disk")} pad={false}>
        {!keys.length ? <div className="px-5 py-4 text-[13px] text-muted">{tr("No test has run yet.")}</div> : (
          <div className="divide-y divide-line" data-smart-results>
            {keys.map((k) => {
              const list = all.filter((r) => r.disk === k);
              const d = data.disks.find((x) => x.key === k);
              const name = d?.model || list[0]?.model || k;
              return (
                <details key={k} className="group px-5 py-3" data-smart-disk={k}>
                  <summary className="flex cursor-pointer list-none flex-wrap items-center gap-2">
                    <span className="min-w-0 flex-1 truncate text-[13.5px] font-medium">{name}{!simple && (d?.device || list[0]?.device) && <span className="ml-2 font-normal text-muted mono text-[12px]">{d?.device || list[0]?.device}</span>}{!d && <span className="ml-2 font-normal text-muted text-[12px]">{tr("not connected")}</span>}</span>
                    {list[0] ? <><span className="text-[12px] text-muted">{kindText(list[0].kind)} · {ago(list[0].started)}</span><ResultBadge r={list[0]} /></> : <span className="text-[12px] text-muted">{tr("Never tested")}</span>}
                  </summary>
                  {list.length > 0 && (
                    <div className="mt-2 overflow-x-auto">
                      <table className="table text-[12.5px]">
                        <thead><tr><th>{tr("Date")}</th><th>{tr("Test")}</th><th>{tr("Started by")}</th><th>{tr("Result")}</th></tr></thead>
                        <tbody>
                          {list.map((r) => (
                            <tr key={r.id}>
                              <td className="whitespace-nowrap">{dateTime(r.started)}</td>
                              <td>{kindText(r.kind)}</td>
                              <td>{r.planName || tr("Test now")}</td>
                              <td><ResultBadge r={r} />{r.message && r.status !== "passed" && <div className="mt-0.5 text-muted">{srv(r.message)}</div>}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  )}
                </details>
              );
            })}
          </div>
        )}
      </Card>
      {edit && <PlanModal initial={edit === "new" ? null : edit} disks={data.disks} simple={simple} onClose={() => setEdit(null)} onSaved={refresh} />}
    </div>
  );
}

function PlanModal({ initial, disks, simple, onClose, onSaved }: { initial: Schedule | null; disks: DiskOption[]; simple: boolean; onClose: () => void; onSaved: () => void }) {
  const [kind, setKind] = useState<"short" | "long">(initial?.smartTest ?? "short");
  const [name, setName] = useState(initial?.name ?? "");
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);
  const initialTargets = !initial || !initial.target || initial.target === "all" ? [] : initial.target.split(/[,\s]+/).filter(Boolean);
  const [chosen, setChosen] = useState<string[] | null>(initialTargets.length ? initialTargets : null);
  const [freq, setFreq] = useState<TestFreq>(initial ? freqOf(initial.cron) : defaultFreq("short"));
  const cron = cronOf(freq);
  const autoName = kind === "long" ? tr("Extended disk test") : tr("Quick disk test");
  const save = useAction(() => {
    const body: Schedule = { ...(initial ?? { id: "", history: [] }), name: name.trim() || autoName, type: "smart", targetKind: "disks", target: chosen?.length ? chosen.join(",") : "all", smartTest: kind, cron, enabled } as Schedule;
    return initial ? api.put(`/api/schedules/${initial.id}`, body) : api.post("/api/schedules", body);
  }, { success: tr("Test plan saved"), onDone: () => { onSaved(); onClose(); } });
  const toggleDay = (d: number) => freq.kind === "weekly" && setFreq({ ...freq, days: freq.days.includes(d) ? freq.days.filter((x) => x !== d) : [...freq.days, d] });
  const time = freq.kind !== "custom" && (
    <Field label={tr("Time")}>
      <Input type="time" value={hm(freq.hour, freq.minute)} onChange={(e) => { const [h, m] = e.target.value.split(":").map(Number); if (!isNaN(h) && !isNaN(m)) setFreq({ ...freq, hour: h, minute: m }); }} />
    </Field>
  );
  const internal = disks.filter((d) => !d.external);
  const choosable = [...internal, ...disks.filter((d) => d.external)];
  return (
    <Modal open onClose={onClose} title={initial ? tr("Edit the test plan") : tr("New test plan")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!cron || (chosen !== null && !chosen.length)} onClick={() => save.mutate()} data-save-test-plan>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <div>
          <div className="mb-1.5 text-[12.5px] font-medium">{tr("Test")}</div>
          <div className="grid gap-2 sm:grid-cols-2">
            {(["short", "long"] as const).map((k) => (
              <button key={k} type="button" onClick={() => { setKind(k); if (!initial) setFreq(defaultFreq(k)); }} className={cx("rounded-[var(--radius-ctl)] border px-3 py-2.5 text-left", kind === k ? "border-accent bg-accent-soft" : "border-line hover:bg-panel-2")} aria-pressed={kind === k}>
                <div className="text-[13.5px] font-medium">{kindText(k)}</div>
                <div className="text-[12px] text-muted">{k === "short" ? tr("About two minutes, the disk keeps working. Weekly is a good rhythm.") : tr("Reads the whole disk: several hours, slower meanwhile. Monthly, at night.")}</div>
              </button>
            ))}
          </div>
        </div>
        <Field label={tr("Name")}><Input value={name} placeholder={autoName} onChange={(e) => setName(e.target.value)} maxLength={80} /></Field>
        <div>
          <div className="mb-1.5 text-[12.5px] font-medium">{tr("Disks")}</div>
          <div className="space-y-1.5">
            <label className="flex items-center gap-2 text-[13px]"><input type="radio" checked={chosen === null} onChange={() => setChosen(null)} /> {tr("All internal disks, also the ones added later")}</label>
            <label className="flex items-center gap-2 text-[13px]"><input type="radio" checked={chosen !== null} onChange={() => setChosen(chosen ?? [])} /> {tr("Only these disks")}</label>
            {chosen !== null && (
              <div className="ml-6 space-y-1" data-plan-disks>
                {choosable.map((d) => (
                  <Checkbox key={d.id} checked={chosen.includes(d.id) || chosen.includes(d.device)} onChange={(on) => setChosen(on ? [...chosen.filter((x) => x !== d.device), d.id] : chosen.filter((x) => x !== d.id && x !== d.device))}
                    label={<span>{d.model}{d.external && <> <Badge>USB</Badge></>}{!simple && <span className="ml-1.5 mono text-[11.5px] text-muted">{d.device}{d.serial ? ` · ${d.serial}` : ""}</span>}</span>} />
                ))}
                {chosen.filter((c) => !disks.some((d) => d.id === c || d.device === c)).map((c) => (
                  <Checkbox key={c} checked onChange={() => setChosen(chosen.filter((x) => x !== c))} label={<span className="text-muted">{tr("{0} (not connected)", c.replace(/^.*\//, ""))}</span>} />
                ))}
              </div>
            )}
          </div>
        </div>
        <div>
          <div className="mb-1.5 text-[12.5px] font-medium">{tr("When")}</div>
          {freq.kind === "custom" ? (
            simple ? <Notice>{tr("This plan has a custom schedule ({0}): change it in advanced mode or in Scheduled tasks.", freq.cron)}</Notice>
              : <Field label={tr("Cron expression")} hint={tr("minute hour day month weekday — e.g. 0 */6 * * * (every 6 h), 30 1 * * 1-5")}><Input className="mono" value={freq.cron} onChange={(e) => setFreq({ kind: "custom", cron: e.target.value })} /></Field>
          ) : (
            <div className="space-y-3">
              <Select value={freq.kind} onChange={(e) => setFreq(e.target.value === "monthly" ? { kind: "monthly", day: 1, hour: freq.hour, minute: freq.minute } : { kind: "weekly", days: [0], hour: freq.hour, minute: freq.minute })} aria-label={tr("Frequency")}>
                <option value="weekly">{tr("Weekly, on the days chosen")}</option>
                <option value="monthly">{tr("Monthly")}</option>
              </Select>
              {freq.kind === "weekly" && (
                <div className="flex flex-wrap gap-1.5" role="group" aria-label={tr("Days")}>
                  {WEEK.map((d) => (
                    <button key={d} type="button" aria-pressed={freq.days.includes(d)} onClick={() => toggleDay(d)} className={cx("min-w-11 rounded-lg px-2.5 py-1.5 text-[12.5px]", freq.days.includes(d) ? "bg-accent text-white" : "bg-panel-2 text-muted hover:text-fg")}>{dayName(d)}</button>
                  ))}
                </div>
              )}
              <div className="grid gap-3 sm:grid-cols-2">
                {freq.kind === "monthly" && <Field label={tr("Day of the month")} hint={tr("1 to 28 to fall on every month")}><Input type="number" min={1} max={31} value={freq.day} onChange={(e) => setFreq({ ...freq, day: Math.min(31, Math.max(1, +e.target.value || 1)) })} /></Field>}
                {time}
              </div>
              {freq.kind === "weekly" && !freq.days.length && <div className="text-[12px] text-danger">{tr("Choose at least one day")}</div>}
            </div>
          )}
        </div>
        <Switch checked={enabled} onChange={setEnabled} label={tr("Plan active")} />
      </div>
    </Modal>
  );
}

/** Storage › Disks › Advanced: the settings of the disks that exist elsewhere. */
export function DiskAdvanced() {
  const info = useTestPlans();
  const min = info.data?.spindownMin ?? 0;
  return (
    <div className="space-y-4">
      <Card title={tr("Disk sleep")}>
        <div className="flex flex-wrap items-center gap-3 text-[13px]">
          <Moon size={18} className="text-muted" />
          <span className="flex-1">{info.isLoading ? "…" : min > 0 ? tr("Hard disks go to sleep after {0} minutes without activity.", min) : tr("Hard disks never go to sleep.")}</span>
          <AppLink to="/system/energy" className="text-[13px] text-accent hover:underline">{tr("Change in Power")}</AppLink>
        </div>
        <div className="mt-2 text-[12.5px] text-muted">{tr("Test plans respect it: a quick test does not wake a disk tested recently.")}</div>
      </Card>
      <Card title={tr("When a disk test fails")}>
        <div className="flex flex-wrap items-center gap-3 text-[13px]">
          <Bell size={18} className="text-muted" />
          <span className="flex-1">{tr("A notification is sent, with the disk and what failed, to the notification channels.")}</span>
          <AppLink to="/system/notifications" className="text-[13px] text-accent hover:underline">{tr("Notification settings")}</AppLink>
        </div>
      </Card>
    </div>
  );
}
