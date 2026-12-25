import { useEffect, useRef, useState } from "react";
import { NavLink, Outlet, useLocation, useNavigate } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  LayoutGrid, ChevronDown, Database, FolderOpen, LayoutDashboard, ListChecks, History, LogOut, Menu, Moon, Power, RefreshCcw, Settings, ShieldCheck, Sun, User, X, Loader2, CheckCircle2, XCircle, CircleStop, KeyRound, Images, FingerprintPattern, Smartphone, TabletSmartphone, Palette, KeySquare, Mail,
} from "lucide-react";
import logo from "../logo.svg";
import { setUIMode } from "../desktop/mode";
import { TwoFactorModal } from "./TwoFactor";
import { PasskeysModal } from "./Passkeys";
import { SecurityKeysModal } from "./SecurityKeys";
import { S3KeysModal } from "./S3Keys";
import { MyMailModal, useMyMail } from "./MyMail";
import { ApiTokensModal } from "./ApiTokens";
import { MyAppsModal } from "./MyApps";
import { TwoFactorPrompt } from "./TwoFactorPrompt";
import { PasswordExpiryNotice } from "./PasswordChange";
import { PasswordRules, usePasswordPolicy } from "./PasswordRules";
import { meets } from "../lib/passpolicy";
import { MobileDevicesModal } from "./MobileDevices";
import { SessionsModal } from "./Sessions";
import { api, errorDetail } from "../lib/api";
import { useJobs } from "../lib/jobs";
import type { Me, Overview } from "../lib/types";
import { NotificationCenter } from "./NotificationCenter";
import { StopJobButton } from "./StopJob";
import { useDismiss } from "../lib/a11y";
import { cx, ago } from "../lib/format";
import { Button, Field, Input, Modal, PageBoundary, Popover, Progress, useUI } from "./ui";
import { tr, srv, jobLog } from "../lib/i18n";
import { LangSwitch } from "./LangSwitch";
import { GlobalSearch } from "./GlobalSearch";
import { AppearanceModal } from "./Appearance";
import { useAccountDialog } from "../lib/intent";
import { useAccent } from "../lib/appearance";
import { applyTheme, savedTheme } from "../lib/uistyle";
import { appOff, assistantShown, shown, simpleMode, useUILevel } from "../lib/uilevel";
import { placeOf, visibleMenu, type MenuSection } from "../lib/simpleMenu";
import { AdvancedBanner, AdvancedSwitchItem } from "./AdvancedFeatures";
import { InstallBanner } from "./InstallBanner";
import { MiniPlayer, useMusicActive } from "./music/MusicPlayer";
import { nav, type NavItem } from "./navItems";
import { useAppTabsShown, useIsPhone } from "./mobile/phone";
import { MobileHome } from "./mobile/MobileHome";
import { avatarInitial } from "../lib/avatar";

const navItem = (path: string) => nav.flatMap((g) => g.items).find((i) => i.to === path);

const navLink = ({ isActive }: { isActive: boolean }) => cx("flex items-center gap-3 rounded-lg px-3 py-2 text-[13.5px] transition", isActive ? "bg-accent-soft text-accent font-medium" : "text-muted hover:bg-panel-2 hover:text-fg");

/** Simple mode: the six places; the current one shows its entries. */
function SimpleNav({ menu, current, currentGroup }: { menu: MenuSection[]; current?: string; currentGroup?: string }) {
  return (
    <div className="flex-1 space-y-0.5 overflow-y-auto px-3 pb-6" data-simple-menu>
      {menu.map((s) => {
        const open = s.id === current;
        const Icon = s.icon;
        return (
          <div key={s.id}>
            <NavLink to={s.groups[0].paths[0]} end className={() => navLink({ isActive: open && s.groups.length === 1 })}>
              <Icon size={17} />
              <span className={cx(open && "font-medium text-fg")}>{s.label}</span>
            </NavLink>
            {open && s.groups.length > 1 && (
              <div className="mb-1 ml-[18px] space-y-0.5 border-l border-line pl-2">
                {s.groups.map((g) => (
                  <NavLink key={g.id} to={g.paths[0]} end className={() => cx("block rounded-lg px-3 py-1.5 text-[13px] transition", g.id === currentGroup ? "bg-accent-soft text-accent font-medium" : "text-muted hover:bg-panel-2 hover:text-fg")}>
                    {g.label}
                  </NavLink>
                ))}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

/** Simple mode: the pages of one menu entry, as tabs on top of the page. */
function PageTabs({ paths }: { paths: string[] }) {
  return (
    <nav aria-label={tr("Pages of this section")} className="-mx-1 mb-5 flex gap-1 overflow-x-auto border-b border-line px-1">
      {paths.map((p) => {
        const i = navItem(p);
        return i && (
          <NavLink key={p} to={p} end className={({ isActive }) => cx("flex shrink-0 items-center gap-2 border-b-2 px-3 py-2 text-[13px] transition", isActive ? "border-accent text-accent font-medium" : "border-transparent text-muted hover:text-fg")}>
            {i.label}
          </NavLink>
        );
      })}
    </nav>
  );
}

export function useTheme() {
  const [theme, setTheme] = useState<string>(savedTheme);
  useEffect(() => {
    applyTheme(theme);
    try {
      localStorage.setItem("strata-theme", theme);
    } catch {
      /* storage unavailable */
    }
  }, [theme]);
  return [theme, setTheme] as const;
}

function JobIcon({ status }: { status: string }) {
  if (status === "running") return <Loader2 size={16} className="mt-0.5 shrink-0 animate-spin text-accent" />;
  if (status === "success") return <CheckCircle2 size={16} className="mt-0.5 shrink-0 text-ok" />;
  if (status === "cancelled") return <CircleStop size={16} className="mt-0.5 shrink-0 text-warn" />;
  return <XCircle size={16} className="mt-0.5 shrink-0 text-danger" />;
}

export function JobsMenu() {
  const { jobs } = useJobs();
  const [open, setOpen] = useState(false);
  const [detail, setDetail] = useState<string | null>(null);
  const running = jobs.filter((j) => j.status === "running");
  const ref = useRef<HTMLDivElement>(null);
  useDismiss(ref, open && !detail, () => setOpen(false));
  const { data: job } = useQuery({
    queryKey: ["job", detail],
    queryFn: () => api.get<import("../lib/types").Job>(`/api/jobs/${detail}`),
    enabled: !!detail,
    refetchInterval: (q) => (q.state.data?.status === "running" ? 1500 : false),
  });
  return (
    <div className="relative" ref={ref}>
      <button onClick={() => setOpen(!open)} aria-expanded={open} aria-label={running.length ? tr("Tasks ({0} running)", running.length) : tr("Tasks")} className="relative flex h-9 items-center gap-2 rounded-lg px-2.5 text-muted hover:bg-panel-2 hover:text-fg">
        {running.length > 0 ? <Loader2 size={17} className="animate-spin text-accent" /> : <ListChecks size={17} />}
        <span className="hidden text-[13px] sm:inline">{tr("Tasks")}</span>
        {running.length > 0 && <span className="rounded-full bg-accent px-1.5 text-[11px] font-semibold text-white">{running.length}</span>}
      </button>
      {open && (
        <div className="card absolute right-0 top-11 z-40 w-[380px] max-w-[calc(100vw-2rem)] p-2">
          <div className="px-2 py-1.5 text-[12px] font-medium text-muted">{tr("Background tasks")}</div>
          {jobs.length === 0 && <div className="px-2 py-6 text-center text-muted text-[13px]">{tr("No recent tasks")}</div>}
          <div className="max-h-[420px] overflow-y-auto">
            {jobs.slice(0, 20).map((j) => (
              <div key={j.id} className="flex w-full items-start gap-1 rounded-lg hover:bg-panel-2">
                <button onClick={() => setDetail(j.id)} className="flex min-w-0 flex-1 items-start gap-2.5 px-2 py-2 text-left">
                  <JobIcon status={j.status} />
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-[13px]">{srv(j.title)}</div>
                    <div className="text-[11.5px] text-muted">{ago(j.started)}{j.status === "cancelled" ? ` · ${tr("stopped by {0}", j.cancelledBy ?? "")}` : j.error ? ` · ${srv(j.error)}` : ""}</div>
                    {j.status === "running" && <Progress className="mt-1.5" value={j.progress} indeterminate={j.progress < 0} />}
                  </div>
                </button>
                {j.status === "running" && <StopJobButton job={j} className="mt-1.5 mr-1 shrink-0" />}
              </div>
            ))}
          </div>
        </div>
      )}
      <Modal open={!!detail} onClose={() => setDetail(null)} title={job ? srv(job.title) : tr("Task")} wide>
        {job && (
          <div className="space-y-3">
            {job.status === "running" && (
              <div className="flex items-center gap-3">
                <Progress className="flex-1" value={job.progress} indeterminate={job.progress < 0} />
                <StopJobButton job={job} variant="secondary" />
              </div>
            )}
            {job.status === "running" && job.cancellable === false && job.cancelReason && <div className="text-muted text-[12.5px]">{srv(job.cancelReason)}</div>}
            {job.status === "cancelled" && <div className="text-warn text-[13px]">{tr("Stopped by {0}", job.cancelledBy ?? "")}</div>}
            {job.error && <div className="text-danger text-[13px]">{srv(job.error)}</div>}
            <pre className="mono max-h-[50vh] overflow-auto whitespace-pre-wrap rounded-xl bg-[#0b0f1c] p-4 text-[#cbd3e6]">{jobLog(job.log, job.logKeys) || tr("(no output)")}</pre>
          </div>
        )}
      </Modal>
    </div>
  );
}

export function PasswordModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { toast } = useUI();
  const [cur, setCur] = useState("");
  const [pw, setPw] = useState("");
  const [busy, setBusy] = useState(false);
  const policy = usePasswordPolicy(open);
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me"), enabled: open }).data;
  const submit = async () => {
    setBusy(true);
    try {
      await api.post("/api/me/password", { current: cur, new: pw });
      toast(tr("Password changed"));
      onClose();
    } catch (e) {
      toast((e as Error).message, "error", errorDetail(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal open={open} onClose={onClose} title={tr("Change my password")} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={busy} onClick={submit} disabled={!meets(policy, me?.username ?? "", pw)}>{tr("Save")}</Button></>}>
      <div className="space-y-4">
        <Field label={tr("Current password")}><Input type="password" autoComplete="current-password" value={cur} onChange={(e) => setCur(e.target.value)} /></Field>
        <div>
          <Field label={tr("New password")}><Input type="password" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} /></Field>
          <PasswordRules policy={policy} name={me?.username ?? ""} password={pw} />
        </div>
      </div>
    </Modal>
  );
}

// The phone app's four tabs, shown at the bottom of small screens (the
// installed app then feels like its Android app) and hidden beside the
// sidebar on large ones. An app with its own bottom tabs on phones
// (components/mobile/MobileTabs) takes their place while it is shown.
function MainTabs() {
  const appTabs = useAppTabsShown();
  const phone = useIsPhone();
  const tabs = [
    { to: "/", label: "Home", icon: <LayoutDashboard size={21} /> },
    { to: "/files", label: "Files", icon: <FolderOpen size={21} /> },
    { to: "/photos", label: "Photos", icon: <Images size={21} /> },
    { to: "/me", label: "Me", icon: <User size={21} /> },
  ];
  if (appTabs && phone) return null;
  return (
    <nav className="shell-tabbar shell-bar lg:hidden" aria-label={tr("Main navigation")}>
      <div className="mx-auto flex max-w-[560px]">
        {tabs.map((t) => (
          <NavLink key={t.to} to={t.to} end={t.to === "/"} className="shell-tab hover:text-fg">
            <span className="shell-tab-icon">{t.icon}</span>
            {tr(t.label)}
          </NavLink>
        ))}
      </div>
    </nav>
  );
}

export function Layout({ me }: { me: Me }) {
  const [theme, setTheme] = useTheme();
  const [mobileNav, setMobileNav] = useState(false);
  const [userMenu, setUserMenu] = useState(false);
  const userMenuRef = useRef<HTMLDivElement>(null);
  const [pwModal, setPwModal] = useState(false);
  const [tfa, setTfa] = useState(false);
  const [passkeys, setPasskeys] = useState(false);
  const [keys, setKeys] = useState(false);
  const [s3, setS3] = useState(false);
  const [tokens, setTokens] = useState(false);
  const [myMail, setMyMail] = useState(false);
  const mailbox = useMyMail().data?.enabled;
  const [myApps, setMyApps] = useState(false);
  const [mobile, setMobile] = useState(false);
  const [sessions, setSessions] = useState(false);
  const [look, setLook] = useState(false);
  useAccent();
  useAccountDialog((d) => {
    if (d === "appearance") setLook(true);
    else if (d === "password") setPwModal(true);
    else if (d === "2fa") setTfa(true);
    else if (d === "passkeys") setPasskeys(true);
    else if (d === "securitykeys") setKeys(true);
    else if (d === "s3") setS3(true);
    else if (d === "tokens") setTokens(true);
    else if (d === "mail") setMyMail(true);
    else if (d === "apps") setMyApps(true);
    else if (d === "devices") setMobile(true);
    else if (d === "sessions") setSessions(true);
  });
  const loc = useLocation();
  const phone = useIsPhone();
  // Phones open on the app-like home (device card, apps, cards); larger screens on the Overview.
  const phoneHome = phone && loc.pathname === "/";
  const initial = avatarInitial(me);
  // The music goes on between pages: a small player everywhere but in Music (which has the full one).
  const miniPlayer = useMusicActive() && loc.pathname !== "/music";
  const nav_ = useNavigate();
  const ui = useUILevel(me);
  // An advanced page opened from a link in simple mode says why it is not in the menu.
  const hiddenPage = nav.some((g) => g.items.some((i) => i.to === loc.pathname && !shown(ui, i)));
  const qc = useQueryClient();
  const { confirm } = useUI();
  const { data: info } = useQuery({ queryKey: ["setup"], queryFn: () => api.get<{ hostname: string; version: string }>("/api/setup"), staleTime: 60000 });
  useEffect(() => setMobileNav(false), [loc.pathname]);
  const { data: overview } = useQuery({ queryKey: ["overview"], queryFn: () => api.get<Overview>("/api/system/overview"), refetchInterval: 30000 });

  const logout = async () => {
    await api.post("/api/logout").catch(() => {});
    qc.clear();
    window.location.href = "/";
  };
  const power = async (action: "reboot" | "poweroff") => {
    const ok = await confirm({ title: action === "reboot" ? tr("Restart the NAS?") : tr("Shut down the NAS?"), text: tr("Shares and applications will be interrupted."), danger: true, confirm: action === "reboot" ? tr("Restart") : tr("Shut down") });
    if (ok) await api.post(`/api/system/power/${action}`);
  };

  // Shown to this user at this level (rights, simple mode, the Assistant once set up).
  const visible = (i: NavItem) => (!i.admin || me.role === "admin") && shown(ui, i) && !appOff(ui, i.app, me.role === "admin") && (i.to !== "/assistant" || assistantShown(ui, me.role === "admin"));
  const simple = simpleMode(ui);
  const menu = simple ? visibleMenu((p) => { const i = navItem(p); return !!i && visible(i); }) : [];
  const place = simple ? placeOf(menu, loc.pathname) : undefined;

  const sidebar = (
    <nav className="flex h-full flex-col">
      <div className="flex items-center gap-2.5 px-5 py-5">
        <img src={logo} alt="" className="h-9 w-9" />
        <div>
          <div className="font-semibold tracking-tight text-[16px]">{tr("Strata")}<span className="text-accent">OS</span></div>
          <div className="text-[11px] text-muted">{info?.hostname ?? "NAS"}</div>
        </div>
      </div>
      {simple ? <SimpleNav menu={menu} current={place?.section.id} currentGroup={place?.group.id} /> : <div className="flex-1 space-y-5 overflow-y-auto px-3 pb-6">
        {nav.map((g) => {
          const items = g.items.filter(visible);
          if (!items.length) return null;
          return (
            <div key={g.title}>
              {g.title && <div className="mb-1.5 px-3 text-[11px] font-semibold uppercase tracking-wider text-muted/80">{g.title}</div>}
              <div className="space-y-0.5">
                {items.map((i) => (
                  <NavLink key={i.to} to={i.to} end={i.to === "/"} className={navLink}>
                    {i.icon}
                    {i.label}
                  </NavLink>
                ))}
              </div>
            </div>
          );
        })}
      </div>}
      <div className="border-t border-line px-5 py-3 text-[11px] text-muted">StrataOS {info?.version}</div>
    </nav>
  );

  return (
    <div className="flex h-full">
      <aside className="shell-bar hidden w-[248px] shrink-0 border-r border-line bg-panel lg:block">{sidebar}</aside>
      {mobileNav && (
        <div className="fixed inset-0 z-40 lg:hidden">
          <div className="absolute inset-0 bg-black/50 backdrop-blur-[2px]" onClick={() => setMobileNav(false)} />
          <aside className="shell-drawer shell-bar absolute inset-y-0 left-0 flex w-[260px] flex-col overflow-hidden border-r border-line bg-panel pt-[env(safe-area-inset-top)]">
            {/* Who is signed in, and the way to the account (the Me page). */}
            <button type="button" onClick={() => nav_("/me")} className="mx-3 mt-3 flex items-center gap-3 rounded-[var(--radius-ctl)] bg-field px-3 py-2.5 text-left hover:bg-field-hover" data-drawer-account>
              <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-accent to-accent-2 text-[14px] font-semibold text-white">{initial}</span>
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[13.5px] font-medium">{me.fullName || me.username}</span>
                <span className="block truncate text-[11.5px] text-muted">{me.role === "admin" ? tr("Administrator") : tr("User")} · {tr("My account")}</span>
              </span>
            </button>
            <div className="min-h-0 flex-1">{sidebar}</div>
          </aside>
        </div>
      )}
      <div className="flex min-w-0 flex-1 flex-col">
        {/* Phones: the avatar opens the menu, then a search pill, tasks and notifications
            and the theme (language and account are in the menu and on the Me page). The notch and
            the rounded corners of an installed app are left free (safe areas). */}
        <header className="shell-bar relative z-20 flex h-[calc(3.5rem+env(safe-area-inset-top))] shrink-0 items-center justify-between gap-2 border-b border-line bg-panel/80 pl-[max(1rem,env(safe-area-inset-left))] pr-[max(1rem,env(safe-area-inset-right))] pt-[env(safe-area-inset-top)] backdrop-blur">
          <button className="shrink-0 rounded-lg text-muted hover:bg-panel-2 md:p-2 lg:hidden" onClick={() => setMobileNav(true)} aria-label={tr("Menu")} aria-expanded={mobileNav}>
            <span className="flex h-8 w-8 items-center justify-center rounded-full bg-gradient-to-br from-accent to-accent-2 text-[13px] font-semibold text-white md:hidden" aria-hidden>{initial}</span>
            <span className="hidden md:block">{mobileNav ? <X size={18} /> : <Menu size={18} />}</span>
          </button>
          <div className="flex min-w-0 flex-1 justify-start lg:justify-center max-md:[&>button]:w-full max-md:[&>button]:rounded-full max-md:[&>button>span]:inline"><GlobalSearch me={me} openPage={(p) => nav_(p)} /></div>
          <JobsMenu />
          <NotificationCenter me={me} ov={overview} openPage={(p) => nav_(p)} />
          <button onClick={() => setTheme(theme === "dark" ? "light" : "dark")} className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-muted hover:bg-panel-2 hover:text-fg" title={tr("Theme")} aria-label={tr("Theme")}>
            {theme === "dark" ? <Sun size={17} /> : <Moon size={17} />}
          </button>
          <div className="relative hidden md:block" ref={userMenuRef}>
            <button onClick={() => setUserMenu(!userMenu)} className="flex items-center gap-2 rounded-lg py-1.5 pl-1.5 pr-2 hover:bg-panel-2">
              <span className="flex h-7 w-7 items-center justify-center rounded-full bg-gradient-to-br from-accent to-accent-2 text-[12px] font-semibold text-white">{initial}</span>
              <span className="hidden text-[13px] sm:inline">{me.fullName || me.username}</span>
              <ChevronDown size={14} className="text-muted" />
            </button>
            {userMenu && (
              <Popover anchor={userMenuRef} onClose={() => setUserMenu(false)} className="w-56 p-1.5 text-left text-[13px]">
                <div>
                  <div className="px-3 py-2 text-muted text-[12px]">{me.role === "admin" ? tr("Administrator") : tr("User")}</div>
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setLook(true); }}><Palette size={15} /> {" "}{tr("Appearance")}</button>
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setPwModal(true); }}><KeyRound size={15} /> {" "}{tr("Password")}</button>
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setTfa(true); }}><ShieldCheck size={15} /> {" "}{tr("Two-factor authentication")}</button>
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setPasskeys(true); }}><FingerprintPattern size={15} /> {" "}{tr("Passkeys")}</button>
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setKeys(true); }}><KeyRound size={15} /> {" "}{tr("Security keys and sign-in")}</button>
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setS3(true); }}><Database size={15} /> {" "}{tr("S3 access keys")}</button>
                  {mailbox && <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setMyMail(true); }}><Mail size={15} /> {" "}{tr("My mail")}</button>}
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setTokens(true); }}><KeyRound size={15} /> {" "}{tr("API tokens")}</button>
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setMyApps(true); }}><KeySquare size={15} /> {" "}{tr("Apps signed in with the NAS")}</button>
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setMobile(true); }}><TabletSmartphone size={15} /> {" "}{tr("Phones and computers")}</button>
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); setSessions(true); }}><History size={15} /> {" "}{tr("Sessions and sign-ins")}</button>
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); nav_("/vpn"); }}><Smartphone size={15} /> {" "}{tr("My VPN devices")}</button>
                  <button className="hidden w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2 lg:flex" onClick={() => setUIMode("desktop")}><LayoutGrid size={15} /> {" "}{tr("Desktop mode")}</button>
                  {me.role === "admin" && (
                    <>
                      <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); power("reboot"); }}><RefreshCcw size={15} /> {" "}{tr("Restart")}</button>
                      <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); power("poweroff"); }}><Power size={15} /> {" "}{tr("Shut down")}</button>
                      <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onClick={() => { setUserMenu(false); nav_("/system/settings"); }}><Settings size={15} /> {" "}{tr("Settings")}</button>
                      <AdvancedSwitchItem me={me} className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" onDone={() => setUserMenu(false)} />
                    </>
                  )}
                  <LangSwitch className="flex w-full items-center gap-2 rounded-lg px-3 py-2 hover:bg-panel-2" />
                  <div className="my-1 border-t border-line" />
                  <button className="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-danger hover:bg-panel-2" onClick={logout}><LogOut size={15} /> {" "}{tr("Sign out")}</button>
                </div>
              </Popover>
            )}
          </div>
        </header>
        <main className="flex-1 overflow-y-auto">
          <div className="mx-auto max-w-[1400px] px-4 py-6 sm:px-6 lg:px-8">
            <InstallBanner />
            {place && place.group.paths.length > 1 && !phoneHome && <PageTabs paths={place.group.paths} />}
            <div key={loc.pathname} className="shell-page">{hiddenPage && <AdvancedBanner me={me} />}<PageBoundary>{phoneHome ? <MobileHome me={me} ov={overview} /> : <Outlet />}</PageBoundary></div>
            <div className="shell-tab-space lg:hidden" aria-hidden />
            {miniPlayer && <div className="h-20" aria-hidden />}
          </div>
        </main>
      </div>
      <MainTabs />
      {miniPlayer && <MiniPlayer />}
      <PasswordModal open={pwModal} onClose={() => setPwModal(false)} />
      <TwoFactorModal open={tfa} onClose={() => setTfa(false)} />
      <PasskeysModal open={passkeys} onClose={() => setPasskeys(false)} />
      <SecurityKeysModal open={keys} onClose={() => setKeys(false)} />
      <S3KeysModal open={s3} onClose={() => setS3(false)} />
      <MyMailModal open={myMail} onClose={() => setMyMail(false)} />
      <ApiTokensModal open={tokens} onClose={() => setTokens(false)} />
      <MyAppsModal open={myApps} onClose={() => setMyApps(false)} />
      <MobileDevicesModal open={mobile} onClose={() => setMobile(false)} />
      <SessionsModal open={sessions} onClose={() => setSessions(false)} me={me} />
      <AppearanceModal open={look} onClose={() => setLook(false)} />
      <TwoFactorPrompt me={me} />
      <PasswordExpiryNotice me={me} />
    </div>
  );
}
