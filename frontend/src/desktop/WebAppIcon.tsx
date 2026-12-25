import { useState } from "react";
import { AppWindow, ExternalLink } from "lucide-react";
import { AppIcon } from "./AppIcon";

/** An App Center application with a web page (opens in a new tab). */
export interface WebApp { id: string; name: string; icon: string; url: string }

/** Gradients for an App Center app without a usable picture, picked from its name. */
const WEB_COLORS: [string, string][] = [["#60a5fa", "#2563eb"], ["#34d399", "#059669"], ["#a78bfa", "#7c3aed"], ["#fb923c", "#ea580c"], ["#f472b6", "#db2777"], ["#22d3ee", "#0891b2"], ["#94a3b8", "#475569"]];
export function webAppColors(name: string): [string, string] {
  let h = 0;
  for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return WEB_COLORS[h % WEB_COLORS.length];
}

/** The icon of an App Center app: its picture on a white tile; when it has
 *  none, or the picture does not load (no Internet, a missing file on the icon
 *  site), a StrataOS-style tile with a window glyph — never a blank tile. */
export function WebAppIcon({ app, size = 56 }: { app: WebApp; size?: number }) {
  const [broken, setBroken] = useState(false);
  const badge = <ExternalLink size={12} className="absolute -bottom-1 -right-1 rounded bg-black/60 p-0.5 text-white" />;
  if (!app.icon || broken) {
    return (
      <div aria-hidden data-icon-fallback className="relative shrink-0">
        <AppIcon app={{ icon: AppWindow, colors: webAppColors(app.name) }} size={size} />
        {badge}
      </div>
    );
  }
  return (
    <div aria-hidden className="relative flex shrink-0 items-center justify-center bg-white/95 p-2 shadow-lg" style={{ width: size, height: size, borderRadius: size * 0.28 }}>
      <img src={app.icon} alt="" referrerPolicy="no-referrer" className="h-full w-full object-contain" onError={() => setBroken(true)} />
      {badge}
    </div>
  );
}
