// Takes the web screenshots of docs/screenshots/ from a demo VM (vm/demo-data.sh)
// with the Chromium of the Playwright Docker image (nothing to install on the host):
//   mkdir -p /tmp/pw && (cd /tmp/pw && npm i --no-save playwright@1.65.1)
//   docker run --rm --network host --ipc=host -u "$(id -u):$(id -g)" -e HOME=/tmp \
//     -e STRATA_URL=http://localhost:7070 -v /tmp/pw/node_modules:/pw/node_modules:ro \
//     -v $PWD/vm/screenshots.cjs:/pw/screenshots.cjs:ro -v $PWD/docs/screenshots:/out \
//     -v /usr/share/fonts/truetype/noto:/usr/share/fonts/truetype/noto-host:ro \
//     -w /pw mcr.microsoft.com/playwright:v1.65.1-noble node screenshots.cjs
// ONLY=desktop,backup retakes some. The image has no Inter: Noto Sans from the host
// (fonts-noto-core) avoids a CJK fallback font. Then shrink the files (pngquant,
// optipng). Credentials: the test-only demo administrator.
const { chromium } = require("playwright");
const path = require("path");
const B = process.env.STRATA_URL || "http://localhost:7070";
const OUT = process.env.OUT || "/out";
const ONLY = (process.env.ONLY || "").split(",").filter(Boolean);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// The new layout's defaults: the Standard style ("nas") in the light theme.
async function login(page, { mode = "desktop", windows = [], geometry = {}, theme = "light", style = "nas", path = "/", signedOut = false, level = "" }) {
  await page.goto(B + "/", { waitUntil: "load" });
  await page.evaluate(async ([mode, windows, geometry, theme, style, signedOut, level]) => {
    localStorage.clear();
    localStorage.setItem("strata-lang", "en");
    localStorage.setItem("strata-theme", theme);
    if (style !== "glass") localStorage.setItem("strata-style", style);
    for (const [app, g] of Object.entries(geometry)) localStorage.setItem(`strata-win-${app}`, JSON.stringify({ ...g, sw: window.innerWidth, sh: window.innerHeight - 40 }));
    localStorage.setItem("strata-ui-mode", mode);
    sessionStorage.setItem("strata-open-windows", JSON.stringify(windows));
    if (signedOut) { await fetch("/api/logout", { method: "POST", headers: { "X-Strata": "1" } }); return; }
    await fetch("/api/login", { method: "POST", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ username: "admin", password: "Strata-Test-2026" }) });
    await fetch("/api/me/2fa/postpone", { method: "POST", headers: { "X-Strata": "1" } });
    if (level) {
      // A picture of an advanced page: the NAS shows the advanced features, put back after the picture.
      sessionStorage.setItem("shot-level", (await (await fetch("/api/ui", { headers: { "X-Strata": "1" } })).json()).level);
      await fetch("/api/ui/level", { method: "PUT", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ level }) });
    }
  }, [mode, windows, geometry, theme, style, signedOut, level]);
  await page.goto(B + path, { waitUntil: "load" });
  await page.addStyleTag({ content: ':root{--font-sans:"Inter","Noto Sans",sans-serif !important}' });
  await sleep(5000); // charts and live data
}

const next = (p) => p.getByRole("button", { name: "Next", exact: true }).click();
const tab = (name) => async (p) => {
  await p.getByRole("button", { name, exact: true }).first().click();
  await sleep(2500);
};

const shots = {
  desktop: { theme: "dark", windows: [{ app: "storage", section: "volumes" }], geometry: { storage: { x: 150, y: 60, w: 960, h: 600 } } },
  dashboard: { windows: [{ app: "overview", maximized: true }] },
  shares: { windows: [{ app: "control", section: "shares", maximized: true }] },
  appcenter: { windows: [{ app: "appcenter", maximized: true }] },
  backup: { windows: [{ app: "backup", maximized: true }] },
  "security-advisor": { windows: [{ app: "control", section: "security", maximized: true }] },
  datastores: { windows: [{ app: "backup", section: "repositories", maximized: true }] },
  firewall: { windows: [{ app: "control", section: "security", maximized: true }], after: tab("Firewall") },
  "virtual-networks": { level: "advanced", windows: [{ app: "control", section: "network", maximized: true }], after: tab("Virtual networks") },
  restore: {
    windows: [{ app: "backup", section: "tasks", maximized: true }],
    after: async (p) => {
      // Restore… ▾ › From a backup → source → point in time → Documents → two folders → the restore step with its preview.
      await p.getByRole("button", { name: "Restore…" }).first().click();
      await p.getByRole("menuitem", { name: "From a backup or a version" }).first().click();
      await sleep(2500);
      await p.getByText("Family files → repository").last().click();
      await next(p);
      await sleep(3000);
      await p.getByText(/\d\d:\d\d (AM|PM)/).first().click();
      await next(p);
      await sleep(3000);
      await p.getByText("Documents", { exact: true }).first().click();
      await sleep(2500);
      for (const n of ["Recipes", "School"]) {
        const bb = await p.getByText(n, { exact: true }).last().boundingBox();
        await p.mouse.click(252, bb.y + bb.height / 2); // its checkbox
      }
      await next(p);
      await sleep(2500);
      await p.getByRole("button", { name: /Preview/ }).first().click().catch(() => {});
      await sleep(4000);
    },
  },
  "fleet-health": { windows: [{ app: "fleet", maximized: true }], wait: 8000 },
  notifications: {
    windows: [{ app: "overview" }],
    geometry: { overview: { x: 120, y: 50, w: 900, h: 640 } },
    after: async (p) => {
      await p.locator('button[aria-haspopup="dialog"][aria-label^="Notifications"]').first().click();
      await sleep(1500);
    },
  },
  launchpad: { after: async (p) => {
    await p.locator("#strata-taskbar button").first().click();
    await sleep(1500);
  } },
  "control-panel": { windows: [{ app: "control", maximized: true }] },
  "storage-overview": { windows: [{ app: "storage", maximized: true }] },
  files: { windows: [{ app: "files", maximized: true }], after: openFolder("Documents") },
  photos: { windows: [{ app: "photos", maximized: true }], wait: 4000 },
  "sign-in": { mode: "classic", signedOut: true },
  // One window, between the icons and the widgets, so neither is hidden.
  "desktop-light": { theme: "light", windows: [{ app: "files" }], geometry: { files: { x: 330, y: 70, w: 780, h: 560 } }, after: openFolder("Documents") },
  // The phone layout (Standard style unless said otherwise), 390 × 844 at 2×.
  mobile: phone({ theme: "dark" }),
  "mobile-home-light": phone({ theme: "light" }),
  "mobile-files-light": phone({ theme: "light", path: "/files", after: openFolder("Documents") }),
  "mobile-files-dark": phone({ theme: "dark", path: "/files", after: openFolder("Documents") }),
  "mobile-photos-light": phone({ theme: "light", path: "/photos", wait: 4000 }),
  "mobile-photos-dark": phone({ theme: "dark", path: "/photos", wait: 4000 }),
  "mobile-status-light": phone({ theme: "light", path: "/system/monitor" }),
  "mobile-status-dark": phone({ theme: "dark", path: "/system/monitor" }),
  "mobile-modern": phone({ theme: "light", style: "modern" }),
  "mobile-modern-dark": phone({ theme: "dark", style: "modern", path: "/files", after: openFolder("Documents") }),
  "mobile-appearance": phone({ theme: "light", path: "/me", after: async (p) => {
    await p.getByRole("button", { name: "Appearance", exact: true }).first().click();
    await sleep(1500);
  } }),
};

function phone(o) {
  return { width: 390, height: 844, mode: "classic", scale: 2, ...o };
}
function openFolder(...names) {
  return async (p) => {
    for (const name of names) {
      await p.locator(`text="${name}" >> visible=true`).first().click({ timeout: 8000 }).catch(() => console.log("  (no " + name + ")"));
      await sleep(2500);
    }
  };
}

(async () => {
  const browser = await chromium.launch();
  try {
    for (const [name, o] of Object.entries(shots)) {
      if (ONLY.length && !ONLY.includes(name)) continue;
      const phone = !!o.width && o.width < 600;
      const ctx = await browser.newContext({
        viewport: { width: o.width || 1440, height: o.height || 900 }, deviceScaleFactor: o.scale || 1, isMobile: phone, hasTouch: phone,
        locale: "en-US", timezoneId: process.env.TZ_NAS || "Europe/Paris", colorScheme: o.theme === "light" ? "light" : "dark",
      });
      const page = await ctx.newPage();
      try {
        await login(page, o);
        if (o.wait) await sleep(o.wait);
        if (o.after) await o.after(page);
        await page.screenshot({ path: path.join(OUT, name + ".png") });
        console.log("  " + name + ".png");
        if (o.level) await page.evaluate(() => fetch("/api/ui/level", { method: "PUT", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ level: sessionStorage.getItem("shot-level") }) }));
      } catch (e) {
        console.log("  FAILED " + name + ": " + e.message.split("\n")[0]);
      }
      await ctx.close();
    }
  } finally {
    await browser.close();
  }
})();
