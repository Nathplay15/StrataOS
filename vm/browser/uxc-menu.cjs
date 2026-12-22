// UX batch C (0.19.1, vm/e2e.d/99x-0191-uxc): in a real browser, simple
// mode, French. Prints one line per fact, "<name>=<value>":
//   menu      the places of the classic menu (six)
//   tabs      the tabs above the space analyzer
//   launcher  the places of the desktop's main menu
//   steps     the steps of the getting-started list
//   essentials, strata  the cards of the App Center rows
//   docker    the word Docker in those rows and the kind menu (simple mode: none)
// Run in the Playwright Docker image; STRATA_URL, UXC_LOGIN=user:password.
const { chromium } = require("playwright");
const B = process.env.STRATA_URL || "http://localhost:7070";
const [user, pass] = (process.env.UXC_LOGIN || "").split(":");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const out = (k, v) => console.log(`${k}=${v}`);
// UXC_SHOTS: a folder for screenshots (documentation), none by default.
const SHOTS = process.env.UXC_SHOTS;
const shot = async (page, name) => { if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}.png` }).catch(() => {}); };

async function open(page, path) {
  await page.goto(B + path, { waitUntil: "load" });
  await page.waitForLoadState("networkidle", { timeout: 20000 }).catch(() => {});
  await sleep(1000);
}

(async () => {
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "fr" });
  const page = await ctx.newPage();
  await page.addInitScript(() => { localStorage.setItem("strata-lang", "fr"); if (!localStorage.getItem("strata-ui-mode")) localStorage.setItem("strata-ui-mode", "classic"); });
  await page.goto(B + "/", { waitUntil: "load" });
  await page.evaluate(async ([u, p]) => {
    await fetch("/api/login", { method: "POST", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ username: u, password: p }) });
    await fetch("/api/me/2fa/postpone", { method: "POST", headers: { "X-Strata": "1" } });
  }, [user, pass]);
  const step = async (name, fn) => { try { await fn(); } catch (e) { out(name, "error " + String(e.message).split("\n")[0]); } };

  await step("menu", async () => {
    await open(page, "/");
    const places = await page.locator("aside [data-simple-menu] > div > a").allInnerTexts();
    out("menu", places.map((s) => s.trim()).join("|"));
    out("steps", await page.locator("[data-start-list] [data-step]").count());
    await shot(page, "01-menu-overview-start");
    if (SHOTS) { await page.locator("[data-start-list]").screenshot({ path: `${SHOTS}/02-getting-started.png` }).catch(() => {}); }
  });
  await step("tabs", async () => {
    await open(page, "/storage/analyzer");
    out("tabs", (await page.locator("nav[aria-label='Pages de cette rubrique'] a").allInnerTexts()).map((s) => s.trim()).join("|"));
    await shot(page, "03-storage-tabs");
  });
  await step("essentials", async () => {
    await open(page, "/apps");
    await page.locator("[data-strata-apps]").waitFor({ timeout: 20000 });
    out("essentials", (await page.locator("[data-essentials] [data-app]").evaluateAll((l) => l.map((e) => e.getAttribute("data-app")))).join(","));
    out("strata", await page.locator("[data-strata-apps] [data-strata-app]").count());
    const text = (await page.locator("[data-essentials]").innerText()) + (await page.locator("[data-strata-apps]").innerText()) + (await page.locator("select[aria-label]").first().innerText());
    out("docker", /docker/i.test(text) ? "yes" : "none");
    await shot(page, "04-appcenter");
    if (SHOTS) {
      await page.locator("[data-strata-apps]").scrollIntoViewIfNeeded();
      await shot(page, "05-appcenter-strata-apps");
      await page.locator("[data-app=plex] button").first().click().catch(() => {});
      await sleep(800);
      await shot(page, "06-app-details-plex");
      await page.keyboard.press("Escape");
      await page.locator("[data-app=actual] button", { hasText: /Installer/ }).click().catch(() => {});
      await sleep(800);
      await shot(page, "07-before-installing");
      await page.keyboard.press("Escape");
    }
  });
  await step("launcher", async () => {
    const mode = (m) => page.evaluate(async (m) => { localStorage.setItem("strata-ui-mode", m); await fetch("/api/me/desktop", { method: "PUT", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ uiMode: m }) }); }, m);
    await mode("desktop");
    await open(page, "/");
    await page.locator("#strata-taskbar button").first().click();
    await page.locator("[role=dialog] [data-simple-menu]").waitFor({ timeout: 10000 });
    out("launcher", (await page.locator("[role=dialog] [data-simple-menu] section h3").allTextContents()).map((s) => s.trim()).join("|"));
    await shot(page, "08-desktop-launcher");
    await mode("classic");
  });
  if (SHOTS) {
    // A phone: the menu drawer and the App Center.
    const ph = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true, locale: "fr", storageState: await ctx.storageState() });
    const p2 = await ph.newPage();
    await p2.addInitScript(() => { localStorage.setItem("strata-lang", "fr"); localStorage.setItem("strata-ui-mode", "classic"); });
    await open(p2, "/system/network");
    await p2.getByRole("button", { name: "Menu" }).first().click().catch(() => {});
    await sleep(600);
    await shot(p2, "09-phone-menu");
    await open(p2, "/apps");
    await shot(p2, "10-phone-appcenter");
    await ph.close();
  }
  await browser.close();
})();
