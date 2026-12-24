import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./index.css";
import { initI18n } from "./lib/i18n";
import { applySavedAccent } from "./lib/appearance";
import { watchErrors } from "./lib/errlog";
import { adoptFirstRunDefaults, savedTheme } from "./lib/uistyle";

watchErrors();

// Apply the saved theme before the first paint (loading screens included);
// a new browser starts in the light theme and the standard style.
adoptFirstRunDefaults();
document.documentElement.dataset.theme = savedTheme();
applySavedAccent();

// Opened from the "new address" link after a network change: confirm it, then clean the URL.
const netToken = new URLSearchParams(location.search).get("netconfirm");
if (netToken) {
  fetch("/api/system/network/confirm", { method: "POST", headers: { "Content-Type": "application/json", "X-Strata": "1" }, body: JSON.stringify({ token: netToken }) }).finally(() => history.replaceState(null, "", location.pathname));
}

// Installable web app: register the service worker in production only (the
// shell is cached, the NAS data never is).
if (import.meta.env.PROD && "serviceWorker" in navigator) {
  addEventListener("load", () => navigator.serviceWorker.register("/sw.js").catch(() => {}));
}

// The dictionaries must be loaded before the interface modules run (some build
// their labels when imported), hence the dynamic import of App.
initI18n().then(async () => {
  const { App } = await import("./App");
  const { RootBoundary } = await import("./components/ui");
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <RootBoundary>
        <App />
      </RootBoundary>
    </StrictMode>,
  );
});
