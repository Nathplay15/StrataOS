// Experimental features of 0.27 (vm/e2e.d/99x-0270-experimental.sh) in a
// real browser, English, classic layout. Prints "<name>=<value>" lines,
// first with the setting off, then after the switch of the Settings card
// was clicked ("_on" suffix):
//   card, switch         the Settings card and its switch (aria-checked)
//   store, store_badge   the Android apps card of the App Center, its badge
//   tv                   the Android apps switch of the "Apps on the TV" card
//   chatgpt              the "Add a ChatGPT account" button of the assistant
// Run in the Playwright Docker image; STRATA_URL, EXP_ADMIN=user:password.
const { chromium } = require("playwright");
const B = process.env.STRATA_URL || "http://localhost:7070";
const [user, pass] = (process.env.EXP_ADMIN || "").split(":");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const out = (k, v) => console.log(`${k}=${v}`);
const step = async (name, fn) => { try { await fn(); } catch (e) { out(name, "error " + String(e.message).split("\n")[0]); } };

async function open(page, path) {
  await page.goto(B + path, { waitUntil: "load" });
  await page.waitForLoadState("networkidle", { timeout: 20000 }).catch(() => {});
  await sleep(1000);
}

async function look(page, sfx) {
  await step("settings" + sfx, async () => {
    await open(page, "/system/settings");
    await page.locator("#settings-tv-apps").waitFor({ timeout: 20000 });
    const card = page.locator("#settings-experimental");
    out("card" + sfx, await card.count());
    out("switch" + sfx, await card.locator("[role=switch]").getAttribute("aria-checked"));
    await sleep(1500); // the TV card reads the NAS
    out("tv" + sfx, await page.locator("#settings-tv-apps label", { hasText: "Android apps" }).count());
  });
  await step("store" + sfx, async () => {
    await open(page, "/apps");
    await page.locator("[data-strata-apps]").waitFor({ timeout: 20000 });
    const a = page.locator("[data-strata-apps] [data-strata-app=android]");
    out("store" + sfx, await a.count());
    out("store_badge" + sfx, (await a.count()) ? ((await a.innerText()).includes("Experimental") ? "yes" : "no") : "none");
  });
  await step("chatgpt" + sfx, async () => {
    await open(page, "/system/settings#settings-assistant");
    await page.locator("#settings-assistant").waitFor({ timeout: 20000 });
    await sleep(1000);
    // Not configured yet: the accounts are behind "Set up".
    const setup = page.locator("#settings-assistant").getByRole("button", { name: "Set up", exact: true });
    if (await setup.count()) await setup.click();
    await page.locator("#settings-assistant button", { hasText: "Add another address by hand" }).waitFor({ timeout: 20000 });
    await sleep(1000);
    out("chatgpt" + sfx, await page.locator("#settings-assistant button", { hasText: "Add a ChatGPT account" }).count());
  });
}

(async () => {
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-US" });
  const page = await ctx.newPage();
  await page.addInitScript(() => { localStorage.setItem("strata-lang", "en"); localStorage.setItem("strata-ui-mode", "classic"); });
  await page.goto(B + "/", { waitUntil: "load" });
  await page.evaluate(async ([u, p]) => {
    await fetch("/api/login", { method: "POST", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ username: u, password: p }) });
    await fetch("/api/me/2fa/postpone", { method: "POST", headers: { "X-Strata": "1" } });
    await fetch("/api/me/desktop", { method: "PUT", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ uiMode: "classic" }) });
  }, [user, pass]);

  await look(page, "");
  await step("toggle", async () => {
    await open(page, "/system/settings");
    const sw = page.locator("#settings-experimental [role=switch]");
    await sw.waitFor({ timeout: 20000 });
    await sw.click();
    await page.waitForFunction(() => document.querySelector("#settings-experimental [role=switch]")?.getAttribute("aria-checked") === "true", null, { timeout: 10000 });
    out("toggle", "done");
  });
  await look(page, "_on");
  await browser.close();
})();
