import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./index.css";
import { initTexts } from "./lib/i18n";
import { applyTheme, pref, setPref } from "./lib/prefs";
import { applyUIStyle, setUIStyle } from "@nas/lib/uistyle";

// 0.14: the look of the Android app (the "modern" style) becomes the
// app's default, once; Settings brings Glass back.
if (!pref("look-0140")) {
  setPref("look-0140", "1");
  setUIStyle("modern");
}
applyTheme();
applyUIStyle();

// The dictionaries load before the interface modules run (some build their
// labels when imported), hence the dynamic import of App.
initTexts().then(async () => {
  const { App } = await import("./App");
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
});
