import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { CalendarClock, CheckCircle2, ChevronRight, Download, LifeBuoy, FlaskConical, History, Plus, RefreshCcw, Trash2, Undo2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { Badge, Button, Card, Empty, ErrorBox, Field, Notice, Select, Spinner, Switch, useUI } from "../../components/ui";
import { cx, dateTime } from "../../lib/format";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { locale, tr, trn } from "../../lib/i18n";
import { RPiKernelCard } from "./RPiKernel";
import { DistUpgradeCard } from "./DistUpgrade";
import { SystemSpaceCard } from "./SystemSpace";
import { SubHead } from "./module";
import { askNow, availableVersion, type StrataVersion } from "../../lib/updateCheck";

const MarkdownPreview = lazy(() => import("../../components/files/MarkdownPreview"));

type Up = { package: string; current: string; new: string; source: string };

type CheckAnswer = { started: boolean; running: boolean; job: string | null; lastCheck: string | null };

/** Waits for a job of the NAS to end (the check runs apt in the background). */
async function waitJob(id: string) {
  for (let i = 0; i < 150; i++) {
    const j = await api.get<{ status: string }>(`/api/jobs/${id}`).catch(() => null);
    if (!j || j.status !== "running") return;
    await new Promise((r) => setTimeout(r, 2000));
  }
}

/** The StrataOS version: checked for updates when the page opens (at most
 *  every few minutes, lib/updateCheck.ts), with a toast saying whether an
 *  update is available, the time of the last check, and the buttons. */
function StrataCard({ onMore }: { onMore: () => void }) {
  const { toast, confirm } = useUI();
  const qc = useQueryClient();
  const { data, refetch } = useQuery({ queryKey: ["strata-version"], queryFn: () => api.get<StrataVersion>("/api/system/updates/strata") });
  const [waiting, setWaiting] = useState(false);
  const [checking, setChecking] = useState(false);
  const upgrade = useAction(() => api.post("/api/system/updates/strata"), { onDone: () => setWaiting(true) });
  // force: the button (a new check even if one ran a moment ago).
  const check = useCallback(async (force: boolean) => {
    setChecking(true);
    try {
      const r = force
        ? await api.post<{ id: string }>("/api/system/updates/refresh").then((j) => ({ job: j?.id ?? null }))
        : await api.post<CheckAnswer>("/api/system/updates/check");
      if (r?.job) await waitJob(r.job);
      const v = await refetch();
      qc.invalidateQueries({ queryKey: ["updates"] });
      const next = availableVersion(v.data);
      toast(next ? tr("StrataOS {0} is available", next) : tr("StrataOS is up to date"), next ? "info" : undefined);
    } catch (e) {
      // The check on opening stays quiet when it cannot run (the card shows
      // the last result); the button says why.
      if (force) toast(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setChecking(false);
    }
  }, [refetch, qc, toast]);
  useEffect(() => { if (askNow(Date.now())) void check(false); }, [check]);
  // The service restarts during the update: wait for a new version to answer.
  useEffect(() => {
    if (!waiting || !data) return;
    const from = data.running;
    const t = setInterval(async () => {
      try {
        const r = await fetch("/api/setup").then((x) => x.json());
        if (r.version && r.version !== from) {
          clearInterval(t);
          toast(tr("StrataOS updated: {0} → {1}", from, r.version));
          setTimeout(() => location.reload(), 1500);
        }
      } catch {
        /* restarting */
      }
    }, 3000);
    return () => clearInterval(t);
  }, [waiting, data, toast]);
  if (!data) return null;
  const available = availableVersion(data);
  return (
    <Card id="updates-strata" title="StrataOS" className="mb-5">
      <div className="flex flex-wrap items-center gap-x-6 gap-y-3">
        <div><div className="text-muted text-[12px]">{tr("Installed version")}</div><div className="mono text-[15px] font-semibold">{data.running}</div></div>
        {available && <div><div className="text-muted text-[12px]">{tr("Available")}</div><div className="mono text-[15px] font-semibold text-ok">{available}</div></div>}
        <div data-update-last-check>
          <div className="text-muted text-[12px]">{tr("Last check")}</div>
          <div className="text-[13px]">{checking ? tr("Checking for updates…") : data.lastCheck ? dateTime(data.lastCheck) : tr("Never")}</div>
        </div>
        <div className="flex-1" />
        {waiting ? <Spinner label={tr("Updating and restarting the service…")} /> : (
          <div className="flex flex-wrap items-center gap-2">
            <Button onClick={onMore}>{tr("More settings")}</Button>
            <Button icon={<RefreshCcw size={14} />} loading={checking} onClick={() => check(true)}>{tr("Check now")}</Button>
            {available && <Button variant="primary" loading={upgrade.isPending} onClick={async () => { if (await confirm({ title: tr("Update to {0}?", available), text: tr("The StrataOS service restarts at the end: the interface reloads automatically. Shares and applications are not interrupted.") })) upgrade.mutate(); }}>{tr("Update StrataOS")}</Button>}
          </div>
        )}
      </div>
      {!available && !checking && <div className="mt-3 flex items-center gap-2 text-[13px] text-ok"><CheckCircle2 size={15} />{tr("StrataOS is up to date")}</div>}
      {available && data.repository && <ReleaseNotes version={available} />}
      {!data.repository && <div className="mt-3 text-muted text-[12.5px]">{tr("No StrataOS repository configured: updates are installed by uploading a new .deb package.")}</div>}
    </Card>
  );
}

export default function Updates() {
  const { confirm } = useUI();
  const { data, isLoading, error } = useQuery({ queryKey: ["updates"], queryFn: () => api.get<Up[]>("/api/system/updates") });
  const refresh = useAction(() => api.post("/api/system/updates/refresh"));
  const upgrade = useAction(() => api.post("/api/system/updates/upgrade"));
  const security = data?.filter((u) => u.source.includes("security")).length ?? 0;
  // The policies, the channel and the Debian details: open at once when
  // every feature is shown (as before), folded in simple mode.
  const ui = useUILevel();
  const auto = useAutoUpdates();
  const [advanced, setAdvanced] = useState<boolean | null>(null);
  const open = advanced ?? ui.level === "advanced";
  // "More settings": opens the Advanced part and shows it.
  const moreRef = useRef<HTMLDivElement>(null);
  const more = () => { setAdvanced(true); setTimeout(() => moreRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 50); };
  return (
    <div>
      <SubHead title={tr("Updates")} subtitle={tr("Debian and StrataOS packages")} icon={<RefreshCcw size={20} />} />
      <StrataCard onMore={more} />
      <SimpleAutoCard onAdvanced={more} />
      <RPiKernelCard />
      <div className="mt-5"><RestorePoints /></div>
      <SystemSpaceCard className="mt-5" />
      <div ref={moreRef} id="updates-advanced" className="mt-5 rounded-2xl border border-line">
        <button type="button" className="flex w-full items-center gap-2 px-5 py-3.5 text-left text-[14px] font-medium" aria-expanded={open} onClick={() => setAdvanced(!open)}>
          <ChevronRight size={16} className={cx("shrink-0 text-muted transition-transform", open && "rotate-90")} />
          <span className="flex-1">{tr("Advanced")}</span>
          <span className="text-muted text-[12px] font-normal">{tr("Each kind of update, the maintenance window, the update channel, Debian packages and release upgrade")}</span>
        </button>
        {open && <div className="border-t border-line p-4">
      <DistUpgradeCard />
      <div className="@container"><div className="mb-5 grid gap-5 @3xl:grid-cols-2">
        <ChannelCard />
        {/* Taken again when the switch above changed the policies. */}
        <AutoUpdatesCard key={auto.data ? [auto.data.strata, auto.data.security, auto.data.system, auto.data.containers, auto.data.hour, auto.data.days.join()].join("|") : ""} />
      </div></div>
      <ErrorBox error={error} />
      <Card pad={false} title={data ? trn(data.length, "{0} update available{1}", "{0} updates available{1}", security ? tr(" including {0} security", security) : "") : undefined} actions={<>
        <Button size="sm" icon={<RefreshCcw size={14} />} loading={refresh.isPending} onClick={() => refresh.mutate()}>{tr("Search")}</Button>
        <Button size="sm" variant="primary" disabled={!data?.length} loading={upgrade.isPending} onClick={async () => { if (await confirm({ title: tr("Install updates?"), text: trn(data?.length ?? 0, "{0} package will be updated. Some services may restart.", "{0} packages will be updated. Some services may restart.") })) upgrade.mutate(); }}>{tr("Update all")}</Button>
      </>}>
        {isLoading ? <Spinner /> : !data?.length ? <Empty icon={<CheckCircle2 />} title={tr("The system is up to date")} text={tr("Click \"Search\" to refresh the package list.")} /> : (
          <div className="overflow-x-auto">
            <table className="table">
              <thead><tr><th>{tr("Package")}</th><th>{tr("Current version")}</th><th>{tr("New version")}</th><th>{tr("Source")}</th></tr></thead>
              <tbody>{data.map((u) => <tr key={u.package}><td className="font-medium">{u.package}</td><td className="mono text-muted">{u.current}</td><td className="mono text-ok">{u.new}</td><td className="text-muted text-[12.5px]">{u.source}</td></tr>)}</tbody>
            </table>
          </div>
        )}
      </Card>
        </div>}
      </div>
      <div className="mt-5"><SupportCard /></div>
    </div>
  );
}

/** The one switch most people need: updates installed at night, after a restore point. */
function SimpleAutoCard({ onAdvanced }: { onAdvanced: () => void }) {
  const { data } = useAutoUpdates();
  const save = useAction((on: boolean) => {
    const d = data!;
    const policy = on
      ? { strata: "install", security: "install", system: "install" }
      : { strata: "notify", security: "", system: "notify" };
    // A first window at 3 AM; an existing window and the other choices stay.
    const hour = on && !d.strata && !d.security && !d.system && !d.containers && d.hour === 0 && d.days.length === 0 ? 3 : d.hour;
    return api.put("/api/system/updates/auto", { ...policy, containers: d.containers, days: d.days, hour, reboot: d.reboot, early: d.early, waitDays: d.waitDays }).then(() => on);
  }, { success: (on: boolean) => (on ? tr("Updates will be installed automatically") : tr("Automatic updates turned off: you will be told when updates are available")) });
  if (!data) return null;
  const on = data.strata === "install" && data.security === "install" && data.system === "install";
  const custom = !on && (!!data.strata || !!data.security || !!data.system) && !(data.strata === "notify" && !data.security && data.system === "notify");
  return (
    <Card className="mb-5" title={<span className="flex items-center gap-2"><CalendarClock size={16} className="text-accent" />{tr("Automatic updates")}</span>}>
      <Switch checked={on} disabled={save.isPending} onChange={(v) => save.mutate(v)} label={tr("Install updates automatically (recommended)")}
        hint={tr("StrataOS, the security fixes and the other system updates are installed at night, after a restore point. You are told when a restart is needed.")} />
      {custom && <div className="mt-3"><Notice>{tr("Your own choices are in use for each kind of update.")}{" "}<button type="button" className="text-accent underline" onClick={onAdvanced}>{tr("See them under Advanced")}</button></Notice></div>}
      {(on || custom) && data.nextWindow && <div className="mt-3 text-muted text-[12.5px]">{tr("Next window: {0}", dateTime(data.nextWindow))}</div>}
      {data.strata === "install" && <div className="mt-1 text-muted text-[12.5px]"><RolloutText data={data} /></div>}
    </Card>
  );
}

type Points = { supported: boolean; reason: string; mode?: string; root: { fsType: string; subvol: string }; points: { name: string; created: string; label: string; info?: string; invalid?: boolean }[] };

function RestorePoints() {
  const { confirm } = useUI();
  const { data } = useQuery({ queryKey: ["restore-points"], queryFn: () => api.get<Points>("/api/system/restore-points") });
  const create = useAction(() => api.post("/api/system/restore-points"), { success: tr("Restore point created") });
  const del = useAction((n: string) => api.del(`/api/system/restore-points/${n}`), { success: tr("Restore point deleted") });
  const rollback = useAction((n: string) => api.post(`/api/system/restore-points/${n}/rollback`), { success: tr("Rolled back to restore point: the NAS is restarting") });
  if (!data) return null;
  const label = (l: string) => (l === "before-update" || l === "avant-mise-a-jour" ? tr("Before an update") : l === "manual" || l === "manuel" ? tr("Manual") : l === "before-rpi-kernel" ? tr("Before the switch to the Raspberry Pi kernel") : l);
  return (
    <Card title={<span className="flex items-center gap-2"><History size={16} className="text-accent" />{tr("System restore points")}</span>} actions={data.supported && <Button size="sm" icon={<Plus size={14} />} loading={create.isPending} onClick={() => create.mutate()}>{tr("Create now")}</Button>}>
      {!data.supported ? (
        <Notice>{tr("Unavailable on this NAS: {0}", data.reason)}</Notice>
      ) : (
        <div className="space-y-3">
          <div className="text-muted text-[13px]">{tr("A restore point is created automatically before each update. Reverting to a point restores the system and its programs, then restarts; your data and StrataOS settings do not change.")}</div>
          <div className="text-muted text-[12px]">{data.mode === "btrfs" ? tr("System Btrfs snapshots (the last 6 are kept).") : data.mode === "lvm" ? tr("LVM snapshots of the system volume (the last 3 are kept; a full snapshot becomes unusable).") : tr("System without snapshots: the versions of the packages about to change, and of StrataOS, are kept before each update (the last 3 restore points are kept).")}</div>
          {data.points.length === 0 ? <div className="text-muted text-[13px]">{tr("No restore points yet.")}</div> : (
            <div className="divide-y divide-line rounded-xl border border-line">
              {data.points.map((p) => (
                <div key={p.name} className="flex flex-wrap items-center gap-3 px-4 py-2.5 text-[13px]">
                  <div className="flex-1"><b>{dateTime(p.created)}</b> <span className="text-muted">· {label(p.label)}{p.info ? ` · ${p.info}` : ""}</span>{p.invalid && <span className="ml-2 text-danger">{tr("unusable (snapshot full)")}</span>}</div>
                  <Button size="sm" icon={<Undo2 size={14} />} disabled={p.invalid} onClick={async () => { if (await confirm({ title: tr("Revert to this point?"), text: tr("The system returns to its state of {0} and the NAS restarts. Programs installed or updated since then will be rolled back; accounts created since then will need their password reset.", dateTime(p.created)), confirm: tr("Restore and restart"), danger: true })) rollback.mutate(p.name); }}>{tr("Restore")}</Button>
                  <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={() => del.mutate(p.name)} />
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </Card>
  );
}

type Mode = "" | "notify" | "install";
type AutoRun = {
  window: string; started: string; finished?: string; status: "running" | "success" | "failed" | "skipped"; dryRun?: boolean; message?: string;
  security?: number; others?: number; strataTo?: string; available?: number; offered?: string; restart?: "" | "required" | "done";
  held?: string; heldUntil?: string;
};
type Rollout = { offers: { version: string; released: string; security?: boolean }[]; next: string; held?: string; heldUntil?: string };
type AutoData = {
  strata: Mode; security: "" | "install"; system: Mode; containers: "" | "install"; days: number[]; hour: number; reboot: boolean;
  channel: "stable" | "beta"; repository: boolean; installed: string; beta: boolean;
  nextWindow?: string; last?: AutoRun; latestStable?: string; downgrade?: string;
  early: boolean; waitDays: number; rollout?: Rollout;
  mirror?: { available: boolean; enabled?: boolean; active?: boolean; url?: string };
};

/** When new StrataOS versions go in (staged rollout, api/staged.go). */
function RolloutText({ data }: { data: AutoData }) {
  const early = data.early || data.channel === "beta";
  const r = data.rollout;
  return <>
    {early ? tr("New StrataOS versions are installed as soon as they are published (early group).")
      : trn(data.waitDays, "New StrataOS versions are installed {0} day after their release; security fixes at once.", "New StrataOS versions are installed {0} days after their release; security fixes at once.")}
    {r?.held && r.heldUntil && <span className="block">{tr("StrataOS {0} will be installed automatically from {1}.", r.held, dateTime(r.heldUntil))}</span>}
    {r?.next && <span className="block">{tr("StrataOS {0} will be installed at the next window.", r.next)}</span>}
  </>;
}

function useAutoUpdates() {
  return useQuery({ queryKey: ["updates-auto"], queryFn: () => api.get<AutoData>("/api/system/updates/auto") });
}

/** Stable or beta versions of StrataOS. An expert choice: hidden in simple
 *  mode, unless this NAS already uses or runs a beta version. */
function ChannelCard() {
  const { confirm } = useUI();
  const { data } = useAutoUpdates();
  const ui = useUILevel();
  const qc = useQueryClient();
  // The channel is saved at once; the package lists are refreshed by a task
  // after it: the card shows the new channel without waiting for that task.
  const setChannel = useAction((channel: string) => api.put("/api/system/updates/channel", { channel }), { success: tr("Update channel changed"), onDone: () => qc.invalidateQueries({ queryKey: ["updates-auto"] }) });
  const downgrade = useAction((version: string) => api.post("/api/system/updates/downgrade", { version }));
  const setMirror = useAction((enabled: boolean) => api.put("/api/system/updates/mirror", { enabled }), { success: tr("Backup update source saved"), onDone: () => qc.invalidateQueries({ queryKey: ["updates-auto"] }) });
  if (!data || (simpleMode(ui) && data.channel === "stable" && !data.beta)) return null;
  const choose = async (ch: "stable" | "beta") => {
    if (ch === data.channel) return;
    if (ch === "beta" && !(await confirm({ title: tr("Switch to the beta channel?"), text: tr("Beta versions bring new features before everyone else, but they may have bugs, and an update may need a manual fix. Keep backups of your data, and don't use the beta channel on a NAS you can't afford to lose for a while."), confirm: tr("Use beta versions"), danger: true }))) return;
    if (ch === "stable" && data.beta && !(await confirm({ title: tr("Go back to the stable channel?"), text: tr("StrataOS {0} (beta) stays installed: the NAS moves to the next stable version newer than it, as soon as it is published. You can also go back to the latest stable version right away below.", data.installed) }))) return;
    setChannel.mutate(ch);
  };
  return (
    <Card title={<span className="flex items-center gap-2"><FlaskConical size={16} className="text-accent" />{tr("Update channel")}</span>}>
      {!data.repository ? (
        <div className="text-muted text-[13px]">{tr("No StrataOS repository configured: updates are installed by uploading a new .deb package.")}</div>
      ) : (
        <div className="space-y-3">
          <div className="text-muted text-[13px]">{tr("Which versions of StrataOS this NAS installs.")}</div>
          <div className="flex gap-2" role="radiogroup" aria-label={tr("Update channel")}>
            {(["stable", "beta"] as const).map((ch) => (
              <button key={ch} type="button" role="radio" aria-checked={data.channel === ch} disabled={setChannel.isPending} onClick={() => choose(ch)} className={`flex-1 rounded-xl border px-3 py-2 text-left text-[13px] ${data.channel === ch ? "border-accent bg-accent-soft" : "border-line"}`}>
                <div className="font-semibold">{ch === "stable" ? tr("Stable (recommended)") : tr("Beta (early versions, may have bugs)")}</div>
              </button>
            ))}
          </div>
          {data.channel === "beta" && <Notice tone="warn">{tr("You get early versions as soon as they are published. They may have bugs: keep backups. If you go back to Stable later, the NAS keeps its beta version until a newer stable version comes out.")}</Notice>}
          {data.channel === "stable" && data.beta && (
            <Notice>
              <div>{tr("StrataOS {0} is a beta version. It stays installed until a stable version newer than it is published.", data.installed)}</div>
              {data.downgrade && (
                <div className="mt-2">
                  <Button size="sm" loading={downgrade.isPending} onClick={async () => { if (await confirm({ title: tr("Go back to StrataOS {0}?", data.downgrade!), text: tr("StrataOS {0} replaces {1} now, after a restore point. Settings made with features of the beta version may not work in {0}. The service restarts: the interface reloads.", data.downgrade!, data.installed), confirm: tr("Downgrade"), danger: true, typeToConfirm: data.downgrade })) downgrade.mutate(data.downgrade!); }}>{tr("Go back to the latest stable version ({0})", data.downgrade)}</Button>
                </div>
              )}
            </Notice>
          )}
          {!simpleMode(ui) && data.mirror?.available && (
            <div className="border-line border-t pt-3">
              <Switch checked={!!data.mirror.enabled} disabled={setMirror.isPending} onChange={(v) => setMirror.mutate(v)} label={tr("Backup update source")}
                hint={tr("A copy of the StrataOS updates on another server (Cloudsmith), used only when the main one cannot be reached. Same versions; it never installs anything else.")} />
              {data.mirror.enabled && data.mirror.url && <div className="text-muted mt-1 break-all text-[12px]">{data.mirror.url}</div>}
            </div>
          )}
        </div>
      )}
    </Card>
  );
}

function AutoUpdatesCard() {
  const { data } = useAutoUpdates();
  const [c, setC] = useState<AutoData | null>(null);
  useEffect(() => { if (data && !c) setC(data); }, [data, c]);
  const save = useAction(() => api.put("/api/system/updates/auto", { strata: c!.strata, security: c!.security, system: c!.system, containers: c!.containers, days: c!.days, hour: c!.hour, reboot: c!.reboot, early: c!.early, waitDays: c!.waitDays }), { success: tr("Automatic update settings saved"), onDone: () => setC(null) });
  if (!data || !c) return null;
  const set = (p: Partial<AutoData>) => setC({ ...c, ...p });
  const days = Array.from({ length: 7 }, (_, i) => (i + 1) % 7); // Monday first
  const dayName = (d: number) => new Intl.DateTimeFormat(locale, { weekday: "short" }).format(new Date(2026, 0, 4 + d));
  const everyDay = c.days.length === 0;
  const toggleDay = (d: number) => {
    const cur = everyDay ? [0, 1, 2, 3, 4, 5, 6] : c.days;
    const next = cur.includes(d) ? cur.filter((x) => x !== d) : [...cur, d];
    if (next.length > 0) set({ days: next.length === 7 ? [] : next });
  };
  const installs = c.strata === "install" || c.security === "install" || c.system === "install" || c.containers === "install";
  const enabled = c.strata !== "" || c.security !== "" || c.system !== "" || c.containers !== "";
  const modes = (withNotify: boolean) => <>
    <option value="">{tr("Off")}</option>
    {withNotify && <option value="notify">{tr("Notify only")}</option>}
    <option value="install">{tr("Install automatically")}</option>
  </>;
  const last = data.last;
  const lastText = (r: AutoRun) => {
    const n = (r.security ?? 0) + (r.others ?? 0) + (r.strataTo ? 1 : 0);
    if (r.status === "running") return tr("In progress");
    if (r.status === "skipped") return tr("Skipped: a task was running ({0})", r.message ?? "");
    if (r.status === "failed") return tr("Failed: {0}", r.message ?? "");
    if (r.dryRun) return trn(n, "Simulation: {0} package would be updated", "Simulation: {0} packages would be updated");
    return n ? trn(n, "{0} package updated", "{0} packages updated") : tr("Nothing to install");
  };
  return (
    <Card title={<span className="flex items-center gap-2"><CalendarClock size={16} className="text-accent" />{tr("Automatic updates")}</span>} actions={<Button size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>}>
      <div className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <Field label={tr("StrataOS")}><Select value={c.strata} onChange={(e) => set({ strata: e.target.value as Mode })}>{modes(true)}</Select></Field>
          <Field label={tr("Debian security updates")}><Select value={c.security} onChange={(e) => set({ security: e.target.value as "" | "install" })}>{modes(false)}</Select></Field>
          <Field label={tr("Other system updates")}><Select value={c.system} onChange={(e) => set({ system: e.target.value as Mode })}>{modes(true)}</Select></Field>
          <Field label={tr("Docker containers")}><Select value={c.containers} onChange={(e) => set({ containers: e.target.value as "" | "install" })}>{modes(false)}</Select></Field>
        </div>
        {enabled && <>
          <div>
            <div className="mb-1.5 text-[12.5px] font-medium text-muted">{tr("Maintenance window")}</div>
            <div className="flex flex-wrap items-center gap-1.5">
              {days.map((d) => {
                const on = everyDay || c.days.includes(d);
                return <button key={d} onClick={() => toggleDay(d)} className={`rounded-lg border px-2.5 py-1 text-[12.5px] capitalize ${on ? "border-accent bg-accent-soft" : "border-line text-muted"}`}>{dayName(d)}</button>;
              })}
              <Select className="ml-2 w-auto" value={c.hour} onChange={(e) => set({ hour: +e.target.value })}>
                {Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{tr("From {0} to {1}", `${String(h).padStart(2, "0")}:00`, `${String((h + 3) % 24).padStart(2, "0")}:00`)}</option>)}
              </Select>
            </div>
            <div className="mt-1 text-muted text-[11.5px]">{tr("A restore point is taken first. A backup, scrub or other task in progress postpones the updates by 10 minutes, until the end of the window.")}</div>
          </div>
          {c.strata === "install" && <div className="space-y-2 rounded-xl border border-line p-3">
            <div className="text-[12.5px] font-medium text-muted">{tr("New versions of StrataOS")}</div>
            {c.channel === "beta" ? <div className="text-muted text-[12.5px]">{tr("On the beta channel, new versions are installed as soon as they are published.")}</div> : <>
              <Switch checked={c.early} onChange={(v) => set({ early: v })} label={tr("Install them as soon as they are published (early group)")}
                hint={tr("This NAS gets them first. Otherwise it waits a few days after a release, so that a problem found by the early group is fixed first. Security fixes are always installed at once. Nothing is sent to anyone.")} />
              {!c.early && <Field label={tr("Wait after a release")}>
                <Select className="!w-auto" value={c.waitDays} onChange={(e) => set({ waitDays: +e.target.value })}>
                  {[...new Set([1, 3, 7, 14, 30, c.waitDays])].sort((a, b) => a - b).map((d) => <option key={d} value={d}>{trn(d, "{0} day", "{0} days", d)}</option>)}
                </Select>
              </Field>}
            </>}
          </div>}
          {installs && <Switch checked={c.reboot} onChange={(v) => set({ reboot: v })} label={tr("Restart the NAS when an update requires it")} hint={tr("Otherwise you are notified that a restart is required.")} />}
        </>}
        <div className="divide-y divide-line rounded-xl border border-line text-[13px]">
          <div className="flex justify-between gap-3 px-4 py-2"><span className="text-muted">{tr("Next window")}</span><span>{data.nextWindow ? dateTime(data.nextWindow) : "—"}</span></div>
          <div className="flex justify-between gap-3 px-4 py-2">
            <span className="text-muted">{tr("Last automatic run")}</span>
            {last ? (
              <span className="text-right">
                <Badge tone={last.status === "success" ? "ok" : last.status === "failed" ? "danger" : last.status === "skipped" ? "warn" : "accent"}>{dateTime(last.finished ?? last.started)}</Badge>
                <span className="block text-[12.5px]">{lastText(last)}</span>
                {last.offered && <span className="block text-[12px] text-muted">{tr("StrataOS {0} is available", last.offered)}</span>}
                {last.held && last.heldUntil && <span className="block text-[12px] text-muted">{tr("StrataOS {0} will be installed automatically from {1}.", last.held, dateTime(last.heldUntil))}</span>}
                {!!last.available && <span className="block text-[12px] text-muted">{trn(last.available, "{0} system update available", "{0} system updates available")}</span>}
                {last.restart === "required" && <span className="block text-[12px] text-warn">{tr("A restart is required")}</span>}
              </span>
            ) : <span>—</span>}
          </div>
        </div>
      </div>
    </Card>
  );
}

/** The notes of the version an update would install, before updating. */
function ReleaseNotes({ version }: { version: string }) {
  const [open, setOpen] = useState(false);
  const { data, isLoading } = useQuery({ queryKey: ["strata-notes", version], queryFn: () => api.get<{ version: string; notes: string }>("/api/system/updates/strata/notes"), staleTime: 3600_000 });
  if (isLoading || !data?.notes) return null;
  return (
    <div className="mt-3 rounded-xl border border-line">
      <button type="button" className="flex w-full items-center justify-between px-3 py-2 text-left text-[13px] font-medium" aria-expanded={open} onClick={() => setOpen(!open)}>
        {tr("What's new in {0}", data.version)}<span className="text-muted text-[12px]">{open ? tr("Hide") : tr("Show")}</span>
      </button>
      {open && <div className="h-[360px] border-t border-line"><Suspense fallback={<Spinner />}><MarkdownPreview text={data.notes} /></Suspense></div>}
    </div>
  );
}

/** A diagnostic archive for a bug report, every secret masked by the NAS. */
function SupportCard() {
  const [emails, setEmails] = useState(false);
  return (
    <Card title={<span className="flex items-center gap-2"><LifeBuoy size={16} className="text-accent" />{tr("Support")}</span>}>
      <div className="space-y-3 text-[13px]">
        <div className="text-muted">{tr("A diagnostic report holds the version, the components, a summary of the hardware, the recent logs, the state of the services and the health of the disks. Passwords, keys, tokens and hashes are masked. Attach it to a bug report.")}</div>
        <Switch checked={emails} onChange={setEmails} label={tr("Keep e-mail addresses")} />
        <a className="btn btn-secondary inline-flex items-center gap-2 rounded-[9px] border border-line bg-panel-2 px-3.5 py-2 text-[13.5px] font-medium hover:border-accent/50" href={`/api/system/support/report${emails ? "?emails=1" : ""}`} download><Download size={15} />{tr("Download a diagnostic report")}</a>
      </div>
    </Card>
  );
}
