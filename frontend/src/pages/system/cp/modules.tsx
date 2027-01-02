import { lazy, type ComponentType } from "react";
import { useQuery } from "@tanstack/react-query";
import { Bell, Clock, Gauge, Info } from "lucide-react";
import type { Me, SystemInfo } from "../../../lib/types";
import { api } from "../../../lib/api";
import { tr } from "../../../lib/i18n";
import { bytes, duration } from "../../../lib/format";
import { Card, ErrorBox, Spinner } from "../../../components/ui";
import { AdvancedFeaturesCard } from "../../../components/AdvancedFeatures";
import { ExperimentalFeaturesCard } from "../../../components/Experimental";
import { AdminTwoFactorPolicy } from "../../../components/AdminTwoFactorPolicy";
import { AccountSecurityRows } from "../../../components/AccountSecurityRows";
import { PortsInUse } from "../../../components/PortsInUse";
import { SignInProviders } from "../../../components/SignInProviders";
import { OfficeSettingsCard } from "../../../components/OfficeSettings";
import { LoginBackgroundCard } from "../../../components/LoginBackground";
import { ApplianceConsoleCard, HDMIOutputCard, TvRemotePad } from "../../../components/ApplianceConsole";
import { TvAccessoriesCard, TvAppsCard, TvCecCard, TvProfilesCard, TvScreensaverCard } from "../../../components/TvSettings";
import { TvFlathubCard } from "../../../components/TvFlathub";
import { NotificationHistory } from "../../../components/NotificationCenter";
import { ConfigBackupCard } from "../ConfigBackup";
import { EmailCard } from "../EmailAlerts";
import {
  AssistantSettingsCard, CertificatesCard, ComponentsCard, MetricsCard, NotificationsCard, PerformanceCard, SessionSecurityCard, SmbCard,
  SpeechToTextSettingsCard, SubtitlesCard, TimeCard, useSettingsForm,
} from "../Settings";
import { CardGrid, CpModule, SettingsFormCards, type CpTab } from "./Module";
import { InModuleTab } from "../module";
import { NfsHelp, SmbHelp } from "../../../components/ProtocolHelp";

// The Control Panel modules (desktop/suites/control.tsx): the existing
// pages and Settings cards, put in tabs. Nothing here changes what a card
// or a page does.

type P = ComponentType<{ me: Me }>;
const pg = (C: ComponentType<object>) => C as P;
// A page of pages/system shown as a module tab: it drops its own big title
// (SubHead) and keeps its subtitle and buttons.
const tabPage = (C: ComponentType<object>): P => function TabPage() { return <InModuleTab><C /></InModuleTab>; };

const HardwarePage = lazy(() => import("../Hardware"));
const EnergyPage = lazy(() => import("../Energy"));
const UPSPage = lazy(() => import("../UPS"));
const SecurityAdvisorPage = lazy(() => import("../SecurityAdvisor"));
const GuardPage = lazy(() => import("../Guard"));
const FirewallPage = lazy(() => import("../firewall/FirewallPage"));
const DirectoryPage = lazy(() => import("../Directory"));
const SingleSignOn = lazy(() => import("../SingleSignOn"));
const Updates = lazy(() => import("../Updates"));

const grid = (...cards: ComponentType<object>[]): P => () => <CardGrid>{cards.map((C, i) => <C key={i} />)}</CardGrid>;

// --- Access & accounts ---

const FileServicesTab = lazy(() => import("../FileServices").then((m) => ({ default: m.FileServicesTab })));
const fsPart = (part: "webdav" | "ftp" | "other"): P => () => <FileServicesTab part={part} />;

// Each protocol: its settings, then "What it does" and "How to use it" with
// the addresses of this NAS (components/ProtocolHelp.tsx).
const FILEPROTOCOLS_TABS: CpTab[] = [
  { id: "smb", label: tr("Windows and Mac (SMB)"), component: () => <SettingsFormCards help={() => <SmbHelp />}>{(f) => <SmbCard s={f.s} set={f.set} />}</SettingsFormCards> },
  { id: "nfs", label: tr("Linux (NFS)"), component: NfsHelp, level: "advanced", feature: "fileservices" },
  { id: "webdav", label: tr("WebDAV and calendars"), component: fsPart("webdav"), level: "advanced", feature: "fileservices" },
  { id: "ftp", label: tr("FTP and SFTP"), component: fsPart("ftp"), level: "advanced", feature: "fileservices" },
  { id: "other", label: tr("S3 and more"), component: fsPart("other"), level: "advanced", feature: "fileservices" },
  ];

export function FileProtocolsModule({ me }: { me: Me }) {
  return <CpModule id="fileservices" title={tr("File sharing protocols")} tabs={FILEPROTOCOLS_TABS} me={me} />;
}

const DIRECTORY_TABS: CpTab[] = [
  { id: "providers", label: tr("Sign-in providers"), component: grid(SignInProviders) },
  { id: "ldap", label: tr("Domain / LDAP"), component: pg(DirectoryPage), level: "advanced", feature: "directory" },
  { id: "apps", label: tr("Single sign-on"), component: pg(SingleSignOn), level: "advanced", feature: "sso" },
  ];

export function DirectoryModule({ me }: { me: Me }) {
  return <CpModule id="directory" title={tr("Directory & SSO")} tabs={DIRECTORY_TABS} me={me} />;
}

// --- System ---

const HARDWARE_TABS: CpTab[] = [
  { id: "general", label: tr("General"), component: tabPage(HardwarePage) },
  { id: "power", label: tr("Power"), component: tabPage(EnergyPage) },
  { id: "ups", label: tr("UPS"), component: tabPage(UPSPage) },
  ];

export function HardwareModule({ me }: { me: Me }) {
  return <CpModule id="hardware" title={tr("Hardware & power")} tabs={HARDWARE_TABS} me={me} />;
}

const TIME_TABS: CpTab[] = [{ id: "time", label: tr("Time & region"), component: grid(TimeCard) }];

export function TimeModule({ me }: { me: Me }) {
  return <CpModule id="time" title={tr("Time & region")} icon={<Clock size={20} />} me={me} tabs={TIME_TABS} />;
}

const SECURITY_TABS: CpTab[] = [
  { id: "overview", label: tr("Overview"), component: tabPage(SecurityAdvisorPage) },
  { id: "general", label: tr("General"), component: () => <><div className="mb-5"><LoginBackgroundCard /></div><SettingsFormCards>{(f) => <SessionSecurityCard s={f.s} set={f.set} />}</SettingsFormCards></> },
  { id: "accounts", label: tr("Account security"), component: () => <><AccountSecurityRows /><CardGrid><AdminTwoFactorPolicy /></CardGrid></> },
  { id: "firewall", label: tr("Firewall"), component: tabPage(FirewallPage) },
  { id: "blocking", label: tr("Address blocking"), component: tabPage(GuardPage), level: "advanced", feature: "guard" },
  { id: "certificates", label: tr("Certificates"), component: grid(CertificatesCard) },
  ];

export function SecurityModule({ me }: { me: Me }) {
  return <CpModule id="security" title={tr("Security")} tabs={SECURITY_TABS} me={me} />;
}

const INDEXING_TABS: CpTab[] = [{ id: "indexing", label: tr("Indexing and performance"), component: () => <SettingsFormCards>{(f) => <PerformanceCard s={f.s} set={f.set} />}</SettingsFormCards> }];

export function IndexingModule({ me }: { me: Me }) {
  return <CpModule id="indexing" title={tr("Indexing and performance")} icon={<Gauge size={20} />} me={me} tabs={INDEXING_TABS} />;
}

function NotificationsCards() {
  return (
    <SettingsFormCards>{(f) => <>
      <EmailCard s={f.s} update={(x) => f.setS({ ...f.s, ...x })} saved={f.saved!} onSave={() => api.put("/api/settings", f.s)} />
      <NotificationsCard s={f.s} set={f.set} setS={f.setS} saved={f.saved} />
    </>}</SettingsFormCards>
  );
}

const NOTIFICATIONS_TABS: CpTab[] = [
  { id: "channels", label: tr("Notifications"), component: pg(NotificationsCards) },
  // "See all" of the bell opens this tab.
  { id: "history", label: tr("All notifications"), component: pg(NotificationHistory) },
];

export function NotificationsModule({ me }: { me: Me }) {
  return <CpModule id="notifications" title={tr("Notifications")} icon={<Bell size={20} />} me={me} tabs={NOTIFICATIONS_TABS} />;
}

/** The on-screen remote: keys sent to the menu shown on the TV. */
function TvRemote() {
  return (
    <Card title={tr("Remote control")}>
      <p className="mb-4 text-[12.5px] text-muted">{tr("Send a key to the menu shown on the TV.")}</p>
      <div className="mx-auto max-w-md"><TvRemotePad big /></div>
    </Card>
  );
}

const TV_TABS: CpTab[] = [
  { id: "output", label: tr("Screen"), component: grid(HDMIOutputCard, ApplianceConsoleCard) },
  { id: "apps", label: tr("Apps on the TV"), component: grid(TvAppsCard, TvFlathubCard) },
  { id: "profiles", label: tr("Family profiles on the TV"), component: grid(TvProfilesCard) },
  { id: "remote", label: tr("Remote and accessories"), component: grid(TvCecCard, TvAccessoriesCard) },
  { id: "saver", label: tr("TV screen saver"), component: grid(TvScreensaverCard) },
  { id: "pad", label: tr("Remote control"), component: TvRemote },
  ];

export function TvModule({ me }: { me: Me }) {
  return <CpModule id="tv" title={tr("TV and HDMI")} tabs={TV_TABS} me={me} />;
}

const APPSETTINGS_TABS: CpTab[] = [
  { id: "assistant", label: tr("Assistant (AI)"), component: ({ me }) => <SettingsFormCards>{(f) => <AssistantSettingsCard s={f.s} set={f.set} me={me} />}</SettingsFormCards> },
  { id: "stt", label: tr("Speech to text"), component: grid(SpeechToTextSettingsCard) },
  { id: "subtitles", label: tr("Subtitles"), component: () => <SettingsFormCards>{(f) => <SubtitlesCard s={f.s} set={f.set} saved={f.saved} />}</SettingsFormCards> },
  { id: "office", label: tr("Office documents"), component: grid(OfficeSettingsCard) },
  ];

export function AppSettingsModule({ me }: { me: Me }) {
  return <CpModule id="appsettings" title={tr("App settings")} tabs={APPSETTINGS_TABS} me={me} />;
}

// --- Maintenance ---

/** About this NAS → General: the device in a few lines, and the interface level. */
function AboutGeneral({ me }: { me: Me }) {
  const info = useQuery({ queryKey: ["sysinfo"], queryFn: () => api.get<SystemInfo>("/api/system/info") });
  const d = info.data;
  const rows: [string, string][] = d ? [
    [tr("Name"), d.hostname],
    [tr("Version"), d.version],
    [tr("Model"), [d.vendor, d.product].filter(Boolean).join(" ") || "—"],
    [tr("Processor"), `${d.cpuModel} (${d.cores})`],
    [tr("Memory"), bytes(d.memTotal)],
    [tr("System"), `${d.os} · ${d.kernel} · ${d.arch}`],
    [tr("Running for"), duration(d.uptime)],
    [tr("Time zone"), d.timezone],
  ] : [];
  return (
    <CardGrid>
      <Card id="cp-about" title={<span className="flex items-center gap-2"><Info size={16} /> {tr("This NAS")}</span>}>
        <ErrorBox error={info.error} />
        {!d ? <Spinner /> : (
          <dl className="grid grid-cols-[minmax(7rem,auto)_1fr] gap-x-4 gap-y-2 text-[13px]">
            {rows.map(([k, v]) => <div key={k} className="contents"><dt className="text-muted">{k}</dt><dd className="min-w-0 break-words">{v}</dd></div>)}
          </dl>
        )}
      </Card>
      <AdvancedFeaturesCard me={me} />
      <ExperimentalFeaturesCard me={me} />
    </CardGrid>
  );
}

function MonitoringCards() {
  const f = useSettingsForm();
  if (f.isLoading) return <Spinner />;
  return <CardGrid><MetricsCard enabled={!!f.data?.metricsToken} /></CardGrid>;
}

const ABOUT_TABS: CpTab[] = [
  { id: "general", label: tr("General"), component: AboutGeneral },
  { id: "ports", label: tr("Ports in use"), component: grid(PortsInUse) },
  { id: "components", label: tr("Components"), component: grid(ComponentsCard) },
  { id: "monitoring", label: tr("Monitoring"), component: pg(MonitoringCards) },
  ];

export function AboutModule({ me }: { me: Me }) {
  return <CpModule id="about" title={tr("About this NAS")} tabs={ABOUT_TABS} me={me} />;
}

const UPDATE_TABS: CpTab[] = [
  { id: "update", label: tr("Updates"), component: tabPage(Updates) },
  { id: "backup", label: tr("Configuration backup"), component: grid(ConfigBackupCard) },
  ];

export function UpdateModule({ me }: { me: Me }) {
  return <CpModule id="updates" title={tr("Update & restore")} tabs={UPDATE_TABS} me={me} />;
}
