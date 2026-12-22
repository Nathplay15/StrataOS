// The NAS at a glance: its system, volumes, alerts, and the sync state of
// this computer with it.
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, Box, Cpu, FolderSync, HardDrive, Power, Server, Users } from "lucide-react";
import { Badge, Button, Card, ErrorBox, Spinner, Stat, Health } from "@nas/components/ui";
import { bytes, duration } from "@nas/lib/format";
import type { Overview, SystemInfo } from "@nas/lib/types";
import { api } from "../lib/nasapi";
import { agent } from "../lib/agent";
import { problemText, useApp } from "../lib/state";
import { useNav } from "../lib/nav";
import { srv, t, tk } from "../lib/i18n";
import { summary } from "../lib/shell";
import { PageHeader, Section, UsageBar, WebButton } from "../components/kit";
import { pages } from "./index";
import { useFeatures } from "../lib/features";
import { backupLine, useBackup } from "./Computer";
import { ShieldCheck } from "lucide-react";
import { AlertKnownButton, KnownBadge } from "@nas/components/AlertKnown";

export function OverviewPage() {
  const { account, info, isAdmin, state } = useApp();
  const { go } = useNav();
  const sys = useQuery({ queryKey: ["system-info"], queryFn: () => api.get<SystemInfo>("/api/system/info"), refetchInterval: 30_000 });
  const ov = useQuery({ queryKey: ["overview"], queryFn: () => api.get<Overview>("/api/system/overview"), refetchInterval: 30_000, enabled: isAdmin });
  const s = summary(state ? { ...state, accounts: state.accounts.filter((a) => a.id === account?.id) } : undefined);
  const pairs = account?.config.pairs ?? [];
  return (
    <>
      <PageHeader title={account?.config.nasName || t("Overview")} subtitle={`${account?.config.server ?? ""} · ${info?.user?.fullName || account?.config.user || ""}`} actions={<WebButton path="/" />} />
      <ErrorBox error={sys.error || ov.error} />
      {sys.error && account?.wake && <WakeCard onSent={() => setTimeout(() => sys.refetch(), 45_000)} />}
      <Problems />
      <Places />
      <BackupStrip />
      {sys.isLoading && <Spinner />}
      {sys.data && (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <Stat label={t("System")} value={`StrataOS ${sys.data.version}`} sub={sys.data.os} icon={<Server size={18} />} />
          <Stat label={t("Processor")} value={t("{0} cores", sys.data.cores)} sub={`${t("Load")} ${sys.data.load.map((x) => x.toFixed(2)).join(" · ")}`} icon={<Cpu size={18} />} />
          <Stat label={t("Memory")} value={bytes(sys.data.memTotal)} sub={`${t("Uptime")} ${duration(sys.data.uptime)}`} icon={<Box size={18} />} />
          <Stat label={t("Folder sync")} value={pairs.length ? s.text : t("None")} sub={t("{0} folder(s) of this computer", pairs.length)} tone={s.state === "error" ? "danger" : s.state === "syncing" ? "accent" : "ok"} icon={<FolderSync size={18} />} />
        </div>
      )}
      {ov.data && (
        <>
          {ov.data.alerts.length > 0 && (
            <Section title={t("Alerts")}>
              <Card pad={false}>
                {ov.data.alerts.map((a, i) => (
                  <div key={i} className="flex items-start gap-2.5 border-b border-line px-4 py-3 text-[13px] last:border-0">
                    <AlertTriangle size={16} className={a.level === "error" ? "text-danger" : "text-warn"} />
                    <span className="flex-1">{srv(a.message)}</span>
                    <KnownBadge alert={a} />
                    {a.replace && <Button size="sm" onClick={() => go("storage")}>{t("Storage")}</Button>}
                    {/* "I know, stop reminding me" (NAS 0.17.1: the alerts carry an id). */}
                    <AlertKnownButton alert={a} className={a.level === "error" ? "text-danger" : "text-warn"} />
                  </div>
                ))}
              </Card>
            </Section>
          )}
          <Section title={t("Volumes")} actions={<Button size="sm" variant="ghost" onClick={() => go("storage")}>{t("Storage")} →</Button>}>
            <div className="grid gap-3 sm:grid-cols-2">
              {ov.data.volumes.map((v) => (
                <Card key={v.mountPoint}>
                  <div className="mb-2 flex items-center gap-2"><HardDrive size={16} className="text-accent" /><span className="font-medium">{v.name}</span><Badge>{v.kind}</Badge><span className="ml-auto"><Health value={v.health} /></span></div>
                  <UsageBar used={v.used} total={v.total} />
                  <div className="mt-1.5 text-[12px] text-muted">{t("{0} used of {1}, {2} free", bytes(v.used), bytes(v.total), bytes(v.free))}</div>
                </Card>
              ))}
            </div>
          </Section>
          <Section title={t("At a glance")}>
            <div className="grid gap-3 sm:grid-cols-4">
              <Stat label={t("Disks")} value={ov.data.disks} icon={<HardDrive size={18} />} />
              <Stat label={t("Shared folders")} value={ov.data.shares} icon={<FolderSync size={18} />} />
              <Stat label={t("Users")} value={ov.data.users} icon={<Users size={18} />} />
              <Stat label={t("Containers")} value={`${ov.data.containers.running} / ${ov.data.containers.total}`} icon={<Box size={18} />} />
            </div>
          </Section>
        </>
      )}
      {!pairs.length && <div className="mt-6"><Card><div className="flex items-center gap-3"><FolderSync className="text-accent" /><div className="flex-1 text-[13px]">{tk("status.nofolder")}</div><Button variant="primary" onClick={() => go("sync")}>{tk("folders.add")}</Button></div></Card></div>}
    </>
  );
}

/** The NAS does not answer: wake it up (Wake-on-LAN) when it sleeps or is off. */
function WakeCard({ onSent }: { onSent: () => void }) {
  const { accountId } = useApp();
  const [state, setState] = useState<"" | "sending" | "sent">("");
  const [error, setError] = useState<unknown>(null);
  const wake = async () => {
    setState("sending");
    setError(null);
    try {
      await agent.post(`/v1/accounts/${encodeURIComponent(accountId ?? "")}/wake`);
      setState("sent");
      onSent();
    } catch (e) {
      setError(e);
      setState("");
    }
  };
  return (
    <Card className="mb-4">
      <div className="flex items-center gap-3">
        <span className="nav-tile bg-accent/15 text-accent"><Power size={16} /></span>
        <div className="min-w-0 flex-1 text-[13px]">
          <div className="font-medium">{state === "sent" ? t("Wake-up packet sent: the NAS should answer within a minute") : t("The NAS may be asleep or off")}</div>
          <div className="text-[12px] text-muted">{t("Waking it works when this computer is on the same network as the NAS.")}</div>
        </div>
        <Button size="sm" variant="primary" loading={state === "sending"} onClick={wake}>{t("Wake the NAS")}</Button>
      </div>
      <ErrorBox error={error} />
    </Card>
  );
}

/** The problems the NAS reports to the app (the tray's badge). */
function Problems() {
  const { account } = useApp();
  const { go } = useNav();
  const list = account?.badge?.enabled ? account.badge.problems ?? [] : [];
  if (!list.length) return null;
  return (
    <Card pad={false} className="mb-4 border-warn/40">
      {list.map((p, i) => (
        <div key={i} className="flex items-center gap-3 border-b border-line px-4 py-3 text-[13px] last:border-0">
          <span className="nav-tile bg-warn/15 text-warn"><AlertTriangle size={15} /></span>
          <span className="flex-1">{problemText(p.message)}</span>
          <Button size="sm" onClick={() => go(p.kind === "backup" ? "backups" : "storage")}>{t("See")}</Button>
        </div>
      ))}
    </Card>
  );
}

/** The places of the NAS and of this computer, like the Android app's home. */
function Places() {
  const { isAdmin } = useApp();
  const { go } = useNav();
  const features = useFeatures();
  const list = pages.filter((p) => p.id !== "home" && !p.hidden && (p.group === "nas" || p.group === "computer") && (!p.admin || isAdmin) && (!p.feature || features[p.feature]));
  return (
    <div className="mb-5 grid grid-cols-[repeat(auto-fill,minmax(104px,1fr))] gap-1">
      {list.map((p) => (
        <button key={p.id} onClick={() => go(p.id)} className="place-tile flex flex-col items-center gap-2 px-1 py-3">
          <span className={`tile-icon tile-${p.tile} flex h-12 w-12 items-center justify-center rounded-2xl`}><p.icon size={22} /></span>
          <span className="w-full truncate text-center text-[12.5px] font-medium">{p.label()}</span>
        </button>
      ))}
    </div>
  );
}

/** The backup of this computer, in one line (or the offer to start it). */
function BackupStrip() {
  const { accountId } = useApp();
  const { go } = useNav();
  const b = useBackup(accountId).data;
  if (!b) return null;
  const line = backupLine(b);
  return (
    <Card className="mb-5">
      <div className="flex items-center gap-3">
        <span className="tile-icon tile-backup flex h-10 w-10 items-center justify-center rounded-xl"><ShieldCheck size={19} /></span>
        <div className="min-w-0 flex-1">
          <div className="text-[13.5px] font-medium">{line || t("This computer is not backed up yet")}</div>
          {!line && <div className="text-[12px] text-muted">{t("Documents, Desktop and Pictures to the NAS, in one click.")}</div>}
        </div>
        <Button size="sm" variant={line ? "secondary" : "primary"} onClick={() => go("computer")}>{line ? t("Open") : t("Set up")}</Button>
      </div>
    </Card>
  );
}
