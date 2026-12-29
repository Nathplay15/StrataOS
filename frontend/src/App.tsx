import { lazy, Suspense, useEffect, useState } from "react";
import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { api, ApiError } from "./lib/api";
import type { Me, SetupState } from "./lib/types";
import { JobsProvider } from "./lib/jobs";
import { Spinner, UIProvider } from "./components/ui";
import { Layout } from "./components/Layout";
import { AppBadge } from "./lib/badge";
import { Login } from "./pages/Auth";
import { Setup } from "./pages/Setup";
import { Desktop } from "./desktop/Desktop";
import { MusicPlayerProvider } from "./components/music/MusicPlayer";
import { Splash } from "./components/Splash";
import { PasswordChangeGate } from "./components/PasswordChange";
import { useAccountUIMode, useDesktopMode } from "./desktop/mode";
import { useUIStyleRoot } from "./lib/uistyle";
import { installLangToAdopt, lang, setLang, tr } from "./lib/i18n";
import { passToken } from "./lib/guests";
import { inviteToken } from "./lib/invites";

const Dashboard = lazy(() => import("./pages/Dashboard"));
const Disks = lazy(() => import("./pages/storage/Disks"));
const Raid = lazy(() => import("./pages/storage/Raid"));
const Volumes = lazy(() => import("./pages/storage/Volumes"));
const Zfs = lazy(() => import("./pages/storage/Zfs"));
const Lvm = lazy(() => import("./pages/storage/Lvm"));
const Iscsi = lazy(() => import("./pages/storage/Iscsi"));
const SpaceAnalyzer = lazy(() => import("./pages/storage/SpaceAnalyzer"));
const Duplicates = lazy(() => import("./pages/storage/Duplicates"));
const Trends = lazy(() => import("./pages/storage/Trends"));
const MediaOptimizer = lazy(() => import("./pages/storage/MediaOptimizer"));
const Ceph = lazy(() => import("./pages/storage/Ceph"));
const ExternalStorage = lazy(() => import("./pages/storage/External"));
const Shares = lazy(() => import("./pages/Shares"));
const Users = lazy(() => import("./pages/Users"));
const Files = lazy(() => import("./pages/Files"));
const RecycleBinPage = lazy(() => import("./pages/files/RecycleBin"));
const SnapshotsPage = lazy(() => import("./pages/files/Snapshots"));
const AppStore = lazy(() => import("./pages/docker/AppStore"));
const MediaServers = lazy(() => import("./pages/docker/MediaServers"));
const SyncthingPage = lazy(() => import("./pages/docker/Syncthing"));
const MailPage = lazy(() => import("./pages/mail/Mail"));
const Containers = lazy(() => import("./pages/docker/Containers"));
const Stacks = lazy(() => import("./pages/docker/Stacks"));
const StackPage = lazy(() => import("./pages/docker/StackPage"));
const Images = lazy(() => import("./pages/docker/Images"));
const DockerOverview = lazy(() => import("./pages/docker/Overview"));
const DockerNetworks = lazy(() => import("./pages/docker/Networks"));
const DockerLog = lazy(() => import("./pages/docker/DockerLog"));
const DockerSettings = lazy(() => import("./pages/docker/Management"));
const Monitor = lazy(() => import("./pages/system/Monitor"));
const Services = lazy(() => import("./pages/system/Services"));
const NetworkPage = lazy(() => import("./pages/system/Network"));
const Logs = lazy(() => import("./pages/system/Logs"));
const TerminalPage = lazy(() => import("./pages/system/TerminalPage"));
const SettingsPage = lazy(() => import("./pages/system/Settings"));
// Control Panel modules made of Settings cards (desktop): their addresses also open in the classic interface.
const cpModule = (name: "TimeModule" | "IndexingModule" | "NotificationsModule" | "TvModule" | "AppSettingsModule" | "AboutModule" | "FileProtocolsModule" | "HardwareModule" | "UpdateModule") =>
  lazy(() => import("./pages/system/cp/modules").then((m) => ({ default: m[name] })));
const CpTime = cpModule("TimeModule");
const CpIndexing = cpModule("IndexingModule");
const CpNotifications = cpModule("NotificationsModule");
const CpTv = cpModule("TvModule");
const CpAppSettings = cpModule("AppSettingsModule");
const CpAbout = cpModule("AboutModule");
const CpFileProtocols = cpModule("FileProtocolsModule");
const CpHardware = cpModule("HardwareModule");
const CpUpdates = cpModule("UpdateModule");
const Schedules = lazy(() => import("./pages/system/Schedules"));
const Routines = lazy(() => import("./pages/system/Routines"));
const BackupShell = lazy(() => import("./pages/backup/BackupShell"));
const Migration = lazy(() => import("./pages/system/Migration"));
const UPSPage = lazy(() => import("./pages/system/UPS"));
const VirtualMachines = lazy(() => import("./pages/vms/VirtualMachines"));
const CloudSync = lazy(() => import("./pages/system/CloudSync"));
const CloudMounts = lazy(() => import("./pages/system/CloudMounts"));
const Tiering = lazy(() => import("./pages/system/Tiering"));
const DirectoryPage = lazy(() => import("./pages/system/Directory"));
const AntivirusPage = lazy(() => import("./pages/system/Antivirus"));
const HAPage = lazy(() => import("./pages/system/HighAvailability"));
const RemotePage = lazy(() => import("./pages/system/RemoteAccess"));
const MediaPage = lazy(() => import("./pages/Media"));
const MyVpnPage = lazy(() => import("./pages/system/MyVpn"));
const PasswordsPage = lazy(() => import("./pages/Passwords"));
const PhotosPage = lazy(() => import("./pages/Photos"));
const FamilyAlbumsPage = lazy(() => import("./pages/FamilyAlbums"));
const ListsPage = lazy(() => import("./pages/Lists"));
const JournalPage = lazy(() => import("./pages/Journal"));
const PetsPage = lazy(() => import("./pages/Pets"));
const PetSheetPage = lazy(() => import("./pages/PetSheet"));
const ParcelsPage = lazy(() => import("./pages/Parcels"));
const SurveillancePage = lazy(() => import("./pages/Surveillance"));
const LinksPage = lazy(() => import("./pages/Links"));
const NotesPage = lazy(() => import("./pages/Notes"));
const RecipesPage = lazy(() => import("./pages/Recipes"));
const BudgetPage = lazy(() => import("./pages/Budget"));
const WarrantyPage = lazy(() => import("./pages/Warranty"));
const PapersPage = lazy(() => import("./pages/Papers"));
const LoansPage = lazy(() => import("./pages/Loans"));
const SchoolPage = lazy(() => import("./pages/School"));
const UpkeepPage = lazy(() => import("./pages/Upkeep"));
const KittyPage = lazy(() => import("./pages/Kitty"));
const EmergencyPage = lazy(() => import("./pages/Emergency"));
const HealthPage = lazy(() => import("./pages/Health"));
const GardenPage = lazy(() => import("./pages/Garden"));
const SubscriptionsPage = lazy(() => import("./pages/Subscriptions"));
const ChatPage = lazy(() => import("./pages/Chat"));
const NewsPage = lazy(() => import("./pages/News"));
const LibraryPage = lazy(() => import("./pages/Library"));
const MusicPage = lazy(() => import("./pages/Music"));
const MealsPage = lazy(() => import("./pages/Meals"));
const FamilyTreePage = lazy(() => import("./pages/FamilyTree"));
const DownloadsPage = lazy(() => import("./pages/Downloads"));
const AgendaPage = lazy(() => import("./pages/Agenda"));
const FamilyDashboardPage = lazy(() => import("./pages/FamilyDashboard"));
const WallPage = lazy(() => import("./pages/Wall"));
const TvRemotePage = lazy(() => import("./pages/TvRemote"));
const ActivityPage = lazy(() => import("./pages/Activity"));
const MePage = lazy(() => import("./pages/Me"));
const EnergyPage = lazy(() => import("./pages/system/Energy"));
const GuardPage = lazy(() => import("./pages/system/Guard"));
const ParentalPage = lazy(() => import("./pages/system/Parental"));
const SecurityAdvisorPage = lazy(() => import("./pages/system/SecurityAdvisor"));
const FleetPage = lazy(() => import("./pages/Fleet"));
const HelpPage = lazy(() => import("./pages/Help"));
const AssistantPage = lazy(() => import("./pages/Assistant"));
const PublicLink = lazy(() => import("./pages/PublicLink"));
const GuestPass = lazy(() => import("./pages/GuestPass"));
const InvitePage = lazy(() => import("./pages/Invite"));
const GuestsPage = lazy(() => import("./pages/Guests"));
const HdmiPage = lazy(() => import("./pages/Hdmi"));
const SingleSignOn = lazy(() => import("./pages/system/SingleSignOn"));
const SSOFlow = lazy(() => import("./pages/SSOFlow").then((m) => ({ default: m.SSOFlow })));

const qc = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (n, e) => !(e instanceof ApiError && e.status < 500) && n < 2,
      refetchOnWindowFocus: false,
      staleTime: 3000,
    },
  },
});

function Root() {
  const setup = useQuery({ queryKey: ["setup"], queryFn: () => api.get<{ needed: boolean; hostname: string; version: string; lang?: string }>("/api/setup") });
  // The first setup starts in the language chosen in the installer.
  const installLang = setup.data?.needed ? installLangToAdopt(setup.data.lang) : null;
  useEffect(() => {
    if (installLang) setLang(installLang);
  }, [installLang]);
  const meQ = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me"), retry: false, enabled: setup.data?.needed === false });
  const [me, setMe] = useState<Me | null>(null);
  const desktop = useDesktopMode();
  // The style chosen for the account (setup, Appearance) follows it between browsers.
  useAccountUIMode(!!me && !me.passwordChange && !(me.role === "admin" && me.setup && !me.setup.done && !me.setup.postponed));
  // Glass or modern look everywhere but in the desktop mode.
  useUIStyleRoot(!desktop);

  useEffect(() => {
    if (meQ.data) setMe(meQ.data);
  }, [meQ.data]);
  // Report the interface language: the first administrator's is the default
  // language of the notifications and reports.
  useEffect(() => {
    if (meQ.data && meQ.data.lang !== lang) api.put("/api/me/lang", { lang }).catch(() => {});
  }, [meQ.data]);
  useEffect(() => {
    // Session gone: drop every cached answer of the previous account, so
    // the next sign-in (possibly another user) never sees them.
    const h = () => { qc.clear(); setMe(null); };
    window.addEventListener("strata:unauthorized", h);
    return () => window.removeEventListener("strata:unauthorized", h);
  }, []);
  // The server asks for a new password (expired while signed in, or asked
  // by an administrator): that page replaces the interface.
  useEffect(() => {
    const h = (e: Event) => setMe((m) => (m ? { ...m, passwordChange: (e as CustomEvent<Me["passwordChange"]>).detail } : m));
    window.addEventListener("strata:password-change", h);
    return () => window.removeEventListener("strata:password-change", h);
  }, []);
  // "Finish setting up" (Overview): the wizard opens again.
  useEffect(() => {
    const h = (e: Event) => setMe((m) => (m ? { ...m, setup: (e as CustomEvent<SetupState>).detail } : m));
    window.addEventListener("strata:setup", h);
    return () => window.removeEventListener("strata:setup", h);
  }, []);

  if (setup.isLoading || installLang || (setup.data?.needed === false && meQ.isLoading)) return <Splash label={tr("Connecting to the NAS…")} />;
  if (setup.error) return <div className="p-10 text-center text-danger">{tr("Unable to reach the StrataOS server.")}</div>;
  const hostname = setup.data?.hostname ?? "NAS";
  // Clear the query cache before the new account lands: nothing cached
  // for a previous user (or an expired session) may leak into this one.
  const login = (m: Me) => { qc.clear(); setMe(m); };
  if (setup.data?.needed && !me) return <Setup hostname={hostname} onDone={login} />;
  // An app signing in with the NAS (sso.go): its own page, signed in or not.
  if (location.pathname.startsWith("/sso/")) return <Suspense fallback={<Splash label={tr("Connecting to the NAS…")} />}><SSOFlow hostname={hostname} me={me} onLogin={login} /></Suspense>;
  if (!me) return <Login hostname={hostname} onLogin={login} />;
  // A password to change first: nothing else until it is done.
  if (me.passwordChange) return <PasswordChangeGate me={me} onDone={setMe} />;
  // The wizard was left after the account (reload, closed tab): it opens
  // again where it stands until it is finished or postponed.
  if (me.role === "admin" && me.setup && !me.setup.done && !me.setup.postponed) return <Setup hostname={hostname} account={me} resume={me.setup} onDone={login} />;
  if (desktop) {
    return (
      <JobsProvider>
        <AppBadge />
        {/* Same place as in the classic interface: the music goes on when the mode changes. */}
        <MusicPlayerProvider>
          <Desktop me={me} />
        </MusicPlayerProvider>
      </JobsProvider>
    );
  }
  const admin = me.role === "admin";
  const A = (el: React.ReactNode) => (admin ? el : <Navigate to="/" replace />);

  return (
    <JobsProvider>
      <AppBadge />
      <MusicPlayerProvider>
      <Suspense fallback={<Spinner />}>
        <Routes>
          <Route element={<Layout me={me} />}>
            <Route index element={<Dashboard me={me} />} />
            <Route path="storage/disks" element={A(<Disks />)} />
            <Route path="storage/raid" element={A(<Raid />)} />
            <Route path="storage/volumes" element={A(<Volumes />)} />
            <Route path="storage/zfs" element={A(<Zfs />)} />
            <Route path="storage/lvm" element={A(<Lvm />)} />
            <Route path="storage/iscsi" element={A(<Iscsi />)} />
            <Route path="storage/analyzer" element={A(<SpaceAnalyzer />)} />
            <Route path="storage/duplicates" element={A(<Duplicates />)} />
            <Route path="storage/trends" element={A(<Trends />)} />
            <Route path="storage/media" element={A(<MediaOptimizer />)} />
            <Route path="storage/ceph" element={A(<Ceph />)} />
            <Route path="storage/external" element={A(<ExternalStorage />)} />
            <Route path="storage/tiering" element={A(<Tiering />)} />
            <Route path="files" element={<Files />} />
            <Route path="files/recycle" element={<RecycleBinPage me={me} />} />
            <Route path="files/snapshots" element={<SnapshotsPage me={me} />} />
            <Route path="photos" element={<PhotosPage me={me} />} />
            <Route path="albums" element={<FamilyAlbumsPage me={me} />} />
            <Route path="notes" element={<NotesPage me={me} />} />
            <Route path="lists" element={<ListsPage me={me} />} />
            <Route path="recipes" element={<RecipesPage me={me} />} />
            <Route path="budget" element={<BudgetPage me={me} />} />
            <Route path="warranty" element={<WarrantyPage me={me} />} />
            <Route path="journal" element={<JournalPage me={me} />} />
            <Route path="papers" element={<PapersPage me={me} />} />
            <Route path="pets" element={<PetsPage me={me} />} />
            <Route path="healthbook" element={<HealthPage me={me} />} />
            <Route path="parcels" element={<ParcelsPage me={me} />} />
            <Route path="garden" element={<GardenPage me={me} />} />
            <Route path="subscriptions" element={<SubscriptionsPage me={me} />} />
            <Route path="chat" element={<ChatPage me={me} />} />
            <Route path="news" element={<NewsPage me={me} />} />
            <Route path="music" element={<MusicPage me={me} />} />
            <Route path="links" element={<LinksPage me={me} />} />
            <Route path="loans" element={<LoansPage me={me} />} />
            <Route path="school" element={<SchoolPage me={me} />} />
            <Route path="upkeep" element={<UpkeepPage me={me} />} />
            <Route path="kitty" element={<KittyPage me={me} />} />
            <Route path="emergency" element={<EmergencyPage me={me} />} />
            <Route path="guests" element={<GuestsPage me={me} />} />
            <Route path="library" element={<LibraryPage me={me} />} />
            <Route path="meals" element={<MealsPage me={me} />} />
            <Route path="familytree" element={<FamilyTreePage me={me} />} />
            <Route path="downloads" element={<DownloadsPage me={me} />} />
            <Route path="agenda" element={<AgendaPage me={me} />} />
            <Route path="family-dashboard" element={<FamilyDashboardPage me={me} />} />
            <Route path="activity" element={<ActivityPage />} />
            <Route path="me" element={<MePage me={me} />} />
            <Route path="media" element={<MediaPage me={me} />} />
            <Route path="vpn" element={<MyVpnPage />} />
            <Route path="passwords" element={<PasswordsPage me={me} />} />
            <Route path="shares" element={A(<Shares />)} />
            <Route path="users" element={A(<Users me={me} />)} />
            <Route path="apps" element={A(<AppStore />)} />
            <Route path="apps/media-servers" element={A(<MediaServers />)} />
            <Route path="apps/syncthing" element={A(<SyncthingPage />)} />
            <Route path="apps/mail" element={A(<MailPage />)} />
            <Route path="docker/containers" element={A(<Containers />)} />
            <Route path="docker/stacks" element={A(<Stacks />)} />
            <Route path="docker/stacks/:name" element={A(<StackPage />)} />
            <Route path="docker/images" element={A(<Images />)} />
            <Route path="docker/overview" element={A(<DockerOverview />)} />
            <Route path="docker/networks" element={A(<DockerNetworks />)} />
            <Route path="docker/log" element={A(<DockerLog />)} />
            <Route path="docker/settings" element={A(<DockerSettings />)} />
            <Route path="system/monitor" element={A(<Monitor />)} />
            <Route path="system/services" element={A(<Services />)} />
            <Route path="system/network" element={A(<NetworkPage />)} />
            <Route path="system/updates" element={A(<CpUpdates me={me} />)} />
            <Route path="system/logs" element={A(<Logs />)} />
            <Route path="system/terminal" element={A(<TerminalPage />)} />
            <Route path="system/settings" element={A(<SettingsPage me={me} />)} />
            <Route path="system/time" element={A(<CpTime me={me} />)} />
            <Route path="system/indexing" element={A(<CpIndexing me={me} />)} />
            <Route path="system/notifications" element={A(<CpNotifications me={me} />)} />
            <Route path="system/tv" element={A(<CpTv me={me} />)} />
            <Route path="system/app-settings" element={A(<CpAppSettings me={me} />)} />
            <Route path="system/about" element={A(<CpAbout me={me} />)} />
            <Route path="system/schedules" element={A(<Schedules />)} />
            <Route path="system/routines" element={A(<Routines />)} />
            <Route path="backup/*" element={A(<BackupShell me={me} />)} />
            <Route path="migration" element={A(<Migration />)} />
            <Route path="system/ups" element={A(<UPSPage />)} />
            <Route path="system/energy" element={A(<EnergyPage />)} />
            <Route path="system/hardware" element={A(<CpHardware me={me} />)} />
            <Route path="system/guard" element={A(<GuardPage />)} />
            <Route path="system/parental" element={A(<ParentalPage />)} />
            <Route path="system/security" element={A(<SecurityAdvisorPage />)} />
            <Route path="fleet" element={A(<FleetPage />)} />
            <Route path="help" element={<HelpPage />} />
            <Route path="tv-remote" element={<TvRemotePage />} />
            <Route path="assistant" element={<AssistantPage />} />
            <Route path="vms" element={A(<VirtualMachines />)} />
            <Route path="surveillance" element={A(<SurveillancePage />)} />
            <Route path="cloudsync" element={A(<CloudSync />)} />
            <Route path="cloudmounts" element={A(<CloudMounts />)} />
            <Route path="tiering" element={A(<Tiering />)} />
            <Route path="system/fileservices" element={A(<CpFileProtocols me={me} />)} />
            <Route path="system/directory" element={A(<DirectoryPage />)} />
            <Route path="system/antivirus" element={A(<AntivirusPage />)} />
            <Route path="antivirus" element={A(<AntivirusPage />)} />
            <Route path="system/ha" element={A(<HAPage />)} />
            <Route path="system/remote" element={A(<RemotePage />)} />
            <Route path="system/sso" element={A(<SingleSignOn />)} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Route>
        </Routes>
      </Suspense>
      </MusicPlayerProvider>
    </JobsProvider>
  );
}

// Share links (/s/<id>) and guest passes (/g/<token>) open without an
// account; /hdmi is the kiosk page of the HDMI console (token in the fragment).
// Share links (/s/<id>) open without an account; /hdmi is the kiosk page of
// the HDMI console (token in the fragment); /wall is a wall tablet's family
// dashboard (its token in the fragment too).
const publicLink = /^\/s\/([A-Za-z0-9_-]{10,64})\/?$/.exec(location.pathname)?.[1];
// The pet-sitter sheet (/pet/<token>) opens without an account too.
const petSheet = /^\/pet\/([A-Za-z0-9_-]{20,64})\/?$/.exec(location.pathname)?.[1];
const guestPass = passToken(location.pathname);
// An invitation link (/invite/<token>) opens without an account too.
const invite = inviteToken(location.pathname);
const hdmi = location.pathname === "/hdmi";
const wall = location.pathname === "/wall";

export function App() {
  return (
    <QueryClientProvider client={qc}>
      <UIProvider>
        {publicLink ? (
          <Suspense fallback={<Spinner />}><PublicLink id={publicLink} /></Suspense>
        ) : petSheet ? (
          <Suspense fallback={<Spinner />}><PetSheetPage token={petSheet} /></Suspense>
        ) : guestPass ? (
          <Suspense fallback={<Spinner />}><GuestPass token={guestPass} /></Suspense>
        ) : invite ? (
          <Suspense fallback={<Spinner />}><InvitePage token={invite} /></Suspense>
        ) : hdmi ? (
          <Suspense fallback={<Spinner />}><HdmiPage /></Suspense>
        ) : wall ? (
          <Suspense fallback={<Spinner />}><WallPage /></Suspense>
        ) : (
          <BrowserRouter>
            <Root />
          </BrowserRouter>
        )}
      </UIProvider>
    </QueryClientProvider>
  );
}
