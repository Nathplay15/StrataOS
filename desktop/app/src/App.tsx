import { useEffect, useMemo, useState, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { AlertTriangle, ChevronsUpDown, Loader2, Plus } from "lucide-react";
import { PageBoundary, UIProvider, Button } from "@nas/components/ui";
import { JobsProvider } from "@nas/lib/jobs";
import { cx } from "@nas/lib/format";
import { AppProvider, onVolume, rootClient, takeLead, useApp } from "./lib/state";
import { PlayerProvider } from "./lib/player";
import { useFeatures } from "./lib/features";
import { VolumePrompt } from "./pages/Computer";
import { NowPlaying } from "./pages/Music";
import { t } from "./lib/i18n";
import { pages, groups, type PageId } from "./pages";
import { PairingPage } from "./pages/Pairing";
import { openWeb, useShellBridge } from "./lib/shell";
import { NavCtx, useNav, type Nav } from "./lib/nav";
import logo from "@nas/logo.svg";
import { useUIStyleRoot } from "@nas/lib/uistyle";
import { openUrl } from "@tauri-apps/plugin-opener";
import { OpenPath } from "@nas/desktop/context";
import { currentAccount } from "./lib/nasapi";


export function App() {
  return (
    <QueryClientProvider client={rootClient}>
      <UIProvider>
        <AppProvider>
          <PlayerProvider>
            <Shell />
          </PlayerProvider>
        </AppProvider>
      </UIProvider>
    </QueryClientProvider>
  );
}


function Shell() {
  useUIStyleRoot();
  const { state, error, accountId, isAdmin, setAccountId } = useApp();
  const [nav, setNav] = useState<Nav>({ page: "home" });
  const [adding, setAdding] = useState(false);
  const [pairLink, setPairLink] = useState("");
  const [volume, setVolume] = useState<{ id: string; name: string } | null>(null);
  const go = (page: PageId, params?: Record<string, string>) => setNav({ page, params });
  useShellBridge({ go, pair: (link) => { setPairLink(link); setAdding(true); } });
  const openWebPath = (path: string) => { void openWeb(currentAccount(), path).catch(() => {}); return true; };
  // Links to other sites (an app's website in the shared dialogs of the
  // NAS web interface) open in the browser, not in the window.
  useEffect(() => {
    const h = (e: MouseEvent) => {
      const a = (e.target as Element | null)?.closest?.("a[href]") as HTMLAnchorElement | null;
      if (!a || !/^https?:$/.test(a.protocol) || a.origin === location.origin) return;
      e.preventDefault();
      void openUrl(a.href).catch(() => {});
    };
    document.addEventListener("click", h, true);
    return () => document.removeEventListener("click", h, true);
  }, []);
  // A camera plugged: ask (the agent asks once per device).
  useEffect(() => onVolume((id, name) => setVolume({ id, name })), []);
  // Coming to the window after a notification opens its page (desktop
  // notifications do not say they were clicked everywhere).
  useEffect(() => {
    const back = () => {
      const l = takeLead();
      if (!l) return;
      if (l.account) setAccountId(l.account);
      setNav({ page: l.page as PageId, params: l.params });
    };
    window.addEventListener("focus", back);
    const vis = () => document.visibilityState === "visible" && back();
    document.addEventListener("visibilitychange", vis);
    return () => {
      window.removeEventListener("focus", back);
      document.removeEventListener("visibilitychange", vis);
    };
  }, [setAccountId]);

  if (!state) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 text-muted">
        {error ? <AlertTriangle className="text-warn" /> : <Loader2 className="animate-spin" />}
        <div>{error ? t("The sync engine does not answer: {0}", String((error as Error).message ?? error)) : t("Starting…")}</div>
      </div>
    );
  }
  if (!accountId || adding) {
    return <PairingPage link={pairLink} onCancel={accountId ? () => { setAdding(false); setPairLink(""); } : undefined} onDone={() => { setAdding(false); setPairLink(""); go("home"); }} />;
  }
  const page = pages.find((p) => p.id === nav.page && (!p.admin || isAdmin)) ?? pages[0];
  const Page = page.component;
  return (
    <NavCtx.Provider value={{ nav, go, addNas: () => setAdding(true) }}>
    {/* Links of the shared web interface files open that page in a web interface window. */}
    <OpenPath.Provider value={openWebPath}>
      <div className="flex h-full">
        <Sidebar current={page.id} />
        <main className="min-w-0 flex-1 overflow-y-auto">
          <AccountScope key={accountId}>
            <div className="mx-auto max-w-[1180px] px-6 py-5">
              <div key={page.id + accountId} className="shell-page">
                <PageBoundary>
                  <Page params={nav.params ?? {}} />
                </PageBoundary>
              </div>
            </div>
          </AccountScope>
        </main>
      </div>
      <VolumePrompt vol={volume} onClose={() => setVolume(null)} />
    </OpenPath.Provider>
    </NavCtx.Provider>
  );
}

/** NAS data of one account: its own cache and jobs, cleared when switching. */
function AccountScope({ children }: { children: ReactNode }) {
  const client = useMemo(() => new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false, retry: 1, staleTime: 10_000 } } }), []);
  return (
    <QueryClientProvider client={client}>
      <JobsProvider>{children}</JobsProvider>
    </QueryClientProvider>
  );
}

function Sidebar({ current }: { current: PageId }) {
  const { isAdmin } = useApp();
  const { go } = useNav();
  const features = useFeatures();
  return (
    <nav className="app-sidebar shell-bar flex w-[236px] shrink-0 flex-col border-r border-line bg-panel">
      <AccountSwitcher />
      <div className="flex-1 overflow-y-auto px-2.5 pb-3">
        {groups.map((g) => {
          const items = pages.filter((p) => p.group === g.id && !p.hidden && (!p.admin || isAdmin) && (!p.feature || features[p.feature]));
          if (!items.length) return null;
          return (
            <div key={g.id} className="mt-3">
              {g.label && <div className="nav-group px-3 pb-1 text-[11px] font-semibold uppercase tracking-wide text-muted">{g.label()}</div>}
              {g.label && <div className="nav-sep" />}
              {items.map((p) => (
                <button key={p.id} onClick={() => go(p.id)} aria-current={p.id === current ? "page" : undefined} title={p.label()}
                  className={cx("nav-item flex w-full items-center gap-2.5 px-2 py-[5px] text-left text-[13px] transition",
                    p.id === current ? "font-medium" : "text-fg hover:bg-panel-2")}>
                  <span className={`nav-tile tile-icon tile-${p.tile}`}><p.icon size={15} /></span>
                  <span className="nav-label truncate">{p.label()}</span>
                </button>
              ))}
            </div>
          );
        })}
      </div>
      <MiniPlayer />
    </nav>
  );
}

/** The song playing, at the bottom of the side bar (wide window only). */
function MiniPlayer() {
  return <div className="nav-label hidden p-2.5 min-[1041px]:block"><NowPlaying compact /></div>;
}

function AccountSwitcher() {
  const { state, account, setAccountId, info } = useApp();
  const { addNas } = useNav();
  const [open, setOpen] = useState(false);
  const paired = (state?.accounts ?? []).filter((a) => a.paired);
  useEffect(() => {
    if (!open) return;
    const close = () => setOpen(false);
    window.addEventListener("click", close);
    return () => window.removeEventListener("click", close);
  }, [open]);
  const name = (a: typeof account) => a?.config.nasName || a?.config.server?.replace(/^https:\/\//, "") || "NAS";
  return (
    <div className="app-account relative border-b border-line p-2.5">
      <button onClick={(e) => { e.stopPropagation(); setOpen(!open); }} className="flex w-full items-center gap-2.5 rounded-lg px-2 py-2 text-left hover:bg-panel-2">
        <img src={logo} alt="" className="h-8 w-8" />
        <div className="account-text min-w-0 flex-1">
          <div className="truncate text-[13.5px] font-semibold">{name(account)}</div>
          <div className="truncate text-[11.5px] text-muted">{account?.config.user}{info?.version ? ` · ${info.version}` : ""}</div>
        </div>
        <ChevronsUpDown size={15} className="account-text text-muted" />
      </button>
      {open && (
        <div className="account-popup card absolute left-2.5 right-2.5 top-[60px] z-50 p-1.5" onClick={(e) => e.stopPropagation()}>
          {paired.map((a) => (
            <button key={a.id} onClick={() => { setAccountId(a.id); setOpen(false); }}
              className={cx("flex w-full flex-col rounded-md px-2.5 py-1.5 text-left hover:bg-panel-2", a.id === account?.id && "bg-accent-soft")}>
              <span className="truncate text-[13px] font-medium">{name(a)}</span>
              <span className="truncate text-[11.5px] text-muted">{a.config.user} · {a.config.server?.replace(/^https:\/\//, "")}</span>
            </button>
          ))}
          <div className="mt-1 border-t border-line pt-1">
            <Button variant="ghost" size="sm" className="w-full justify-start" icon={<Plus size={14} />} onClick={() => { setOpen(false); addNas(); }}>{t("Add a NAS")}</Button>
          </div>
        </div>
      )}
    </div>
  );
}
