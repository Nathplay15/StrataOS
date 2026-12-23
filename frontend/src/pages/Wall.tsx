import { useEffect, useState } from "react";
import { Maximize } from "lucide-react";
import { ApiError, setBearerToken } from "../lib/api";
import { tr } from "../lib/i18n";
import { wallTokenFrom } from "../lib/dashboard";
import { DashboardScreen, useDashboard } from "./tv/TvDashboard";

// A wall tablet (/wall#stwall_…): the family dashboard of the account that
// made the link, full screen, without signing in. The token only opens the
// dashboard (h_dashboard.go). The screen is kept awake while it is shown.

function useWakeLock() {
  useEffect(() => {
    type Sentinel = { release: () => Promise<void> };
    const nav = navigator as Navigator & { wakeLock?: { request: (t: "screen") => Promise<Sentinel> } };
    let lock: Sentinel | null = null;
    const take = () => { if (document.visibilityState === "visible") nav.wakeLock?.request("screen").then((l) => { lock = l; }).catch(() => {}); };
    take();
    document.addEventListener("visibilitychange", take);
    return () => { document.removeEventListener("visibilitychange", take); lock?.release().catch(() => {}); };
  }, []);
}

export default function Wall() {
  const [token] = useState(() => wallTokenFrom(location.hash));
  useState(() => setBearerToken(token || null));
  useWakeLock();
  if (!token) return <WallMessage text={tr("This wall screen link is not complete. Make a new one from the Family dashboard page of StrataOS.")} />;
  return <WallScreen token={token} />;
}

function WallScreen({ token }: { token: string }) {
  const q = useDashboard("wall");
  const [full, setFull] = useState(!!document.fullscreenElement);
  useEffect(() => {
    const h = () => setFull(!!document.fullscreenElement);
    document.addEventListener("fullscreenchange", h);
    return () => document.removeEventListener("fullscreenchange", h);
  }, []);
  const status = q.error instanceof ApiError ? q.error.status : 0;
  if (status === 401 || status === 403) {
    return <WallMessage text={tr("This wall screen link no longer works: it was removed, or the family dashboard is turned off. Make a new one from the Family dashboard page of StrataOS.")} />;
  }
  if (!q.data) return <WallMessage text={q.error ? tr("The NAS cannot be reached. The screen tries again by itself.") : tr("Loading…")} />;
  return (
    <div className="fixed inset-0 overflow-auto bg-neutral-950">
      <DashboardScreen data={q.data} token={token} />
      {!full && document.fullscreenEnabled && (
        <button onClick={() => document.documentElement.requestFullscreen().catch(() => {})}
          className="fixed right-3 top-3 flex items-center gap-2 rounded-full bg-white/10 px-3 py-2 text-sm text-white/80 hover:bg-white/20">
          <Maximize size={16} />{tr("Full screen")}
        </button>
      )}
    </div>
  );
}

function WallMessage({ text }: { text: string }) {
  return <div className="fixed inset-0 flex items-center justify-center bg-neutral-950 p-8 text-center text-lg text-white/70">{text}</div>;
}
