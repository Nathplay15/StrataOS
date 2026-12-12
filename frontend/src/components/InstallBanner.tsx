import { useEffect, useState } from "react";
import { Download, Share, X } from "lucide-react";
import { Button } from "./ui";
import { tr } from "../lib/i18n";

// Install banner (PWA parity): browsers that can install the app fire
// beforeinstallprompt — offer the button; on iOS Safari there is no such
// event, so show the "Share → Add to Home Screen" hint once. Dismissed for
// good in localStorage; never shown when the app already runs standalone.

const KEY = "strata-install-dismissed";

type BeforeInstallPromptEvent = Event & {
  prompt: () => void;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
};

export function InstallBanner() {
  const [evt, setEvt] = useState<BeforeInstallPromptEvent | null>(null);
  const [ios, setIos] = useState(false);
  const [dismissed, setDismissed] = useState(() => {
    try {
      return localStorage.getItem(KEY) === "1";
    } catch {
      return false;
    }
  });

  useEffect(() => {
    if (dismissed) return;
    // Already installed (standalone / home screen): nothing to offer.
    if (window.matchMedia("(display-mode: standalone)").matches || (navigator as unknown as { standalone?: boolean }).standalone) return;
    const onPrompt = (e: Event) => {
      e.preventDefault();
      setEvt(e as BeforeInstallPromptEvent);
    };
    addEventListener("beforeinstallprompt", onPrompt);
    if (/iPhone|iPad|iPod/.test(navigator.userAgent) && !(navigator as unknown as { standalone?: boolean }).standalone) setIos(true);
    return () => removeEventListener("beforeinstallprompt", onPrompt);
  }, [dismissed]);

  if (dismissed) return null;
  const dismiss = () => {
    try {
      localStorage.setItem(KEY, "1");
    } catch {
      /* private mode */
    }
    setDismissed(true);
  };

  if (evt) {
    return (
      <div className="mb-4 flex items-center gap-3 rounded-xl border border-line bg-panel-2 px-4 py-3">
        <Download size={17} className="shrink-0 text-accent" />
        <div className="min-w-0 flex-1 text-[13px]">{tr("Install StrataOS on this device: the dashboard then opens like an app, with its icon, even without network for the interface.")}</div>
        <Button size="sm" variant="primary" onClick={async () => { evt.prompt(); await evt.userChoice; dismiss(); }}>{tr("Install")}</Button>
        <Button size="sm" variant="ghost" icon={<X size={14} />} title={tr("Close")} onClick={dismiss} />
      </div>
    );
  }
  if (ios) {
    return (
      <div className="mb-4 flex items-center gap-3 rounded-xl border border-line bg-panel-2 px-4 py-3">
        <Share size={17} className="shrink-0 text-accent" />
        <div className="min-w-0 flex-1 text-[13px]">{tr("Add StrataOS to your home screen: Share button, then “Add to Home Screen”.")}</div>
        <Button size="sm" variant="ghost" icon={<X size={14} />} title={tr("Close")} onClick={dismiss} />
      </div>
    );
  }
  return null;
}
