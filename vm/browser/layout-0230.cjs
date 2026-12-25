// The new layout (0.23, vm/e2e.d/99x-0230-layout.sh) in a real browser,
// English, what the unit tests can only mock. Prints "<name>=<value>" lines:
//   phone_home, phone_apps, phone_menu   the phone home at 390 px
//   phone_tabs, phone_mainbar            Photos' own tabs replace the main bar
//   group, group_saved, group_menu, ungroup   drag an icon onto another
//   icon_menu                            right-click a desktop icon
//   paste, props                         Files: copy, paste, properties
//   cp_home, cp_firewall                 the Control Panel home, Security › Firewall
//   login_2fa                            the sign-in page with a two-factor code
// Run in the Playwright Docker image; STRATA_URL, LAY_ADMIN=user:password (an
// administrator: phone home, Control Panel), LAY_LOGIN=user:password (an account
// with a right on LAY_SHARE: desktop icons, Files), LAY_2FA=user:password:secret (TOTP secret), LAY_SHARE (a shared folder holding
// E2ELAY/src/a.txt and E2ELAY/dst), LAY_SHOTS (optional folder for pictures).
const { chromium } = require("playwright");
const crypto = require("crypto");
const B = process.env.STRATA_URL || "http://localhost:7070";
const ADMIN = (process.env.LAY_ADMIN || "").split(":");
const USER = (process.env.LAY_LOGIN || "").split(":");
const [user2, pass2, secret] = (process.env.LAY_2FA || "").split(":");
const SHARE = process.env.LAY_SHARE || "Photos";
const SHOTS = process.env.LAY_SHOTS;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const out = (k, v) => console.log(`${k}=${v}`);
const shot = async (page, name) => { if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}.png` }).catch(() => {}); };

// RFC 6238 code of a base32 secret (as vm/totp.py).
function totp(b32) {
  const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const ch of b32.replace(/=+$/, "").toUpperCase()) bits += alpha.indexOf(ch).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const ctr = Buffer.alloc(8);
  ctr.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 1000 / 30)));
  const h = crypto.createHmac("sha1", key).update(ctr).digest();
  const o = h[h.length - 1] & 15;
  return String(((h.readUInt32BE(o) & 0x7fffffff) % 1e6)).padStart(6, "0");
}

async function signIn(page, mode, [user, pass]) {
  await page.goto(B + "/", { waitUntil: "load" });
  await page.evaluate(async ([u, p, mode]) => {
    localStorage.setItem("strata-lang", "en");
    localStorage.setItem("strata-ui-mode", mode);
    await fetch("/api/login", { method: "POST", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ username: u, password: p }) });
    await fetch("/api/me/2fa/postpone", { method: "POST", headers: { "X-Strata": "1" } });
    await fetch("/api/me/desktop", { method: "PUT", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ uiMode: mode }) });
  }, [user, pass, mode]);
}

async function open(page, path) {
  await page.goto(B + path, { waitUntil: "load" });
  await page.waitForLoadState("networkidle", { timeout: 20000 }).catch(() => {});
  await sleep(1200);
}

const step = async (name, fn) => { try { await fn(); } catch (e) { out(name, "error " + String(e.message).split("\n")[0]); } };
const menuItems = (page) => page.locator("[role=menu] [role=menuitem]:visible").allInnerTexts().then((l) => l.map((s) => s.trim()).filter(Boolean).join("|"));

(async () => {
  const browser = await chromium.launch();

  // ---- Phone, 390 × 844 ----
  const ph = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true, locale: "en-US" });
  const p = await ph.newPage();
  await step("phone_home", async () => {
    await signIn(p, "classic", ADMIN);
    await open(p, "/");
    await p.locator("[data-mobile-home]").waitFor({ timeout: 15000 });
    out("phone_home", await p.locator("[data-mobile-device]").count());
    out("phone_apps", await p.locator("[data-mobile-app]").count());
    out("phone_menu", await p.getByRole("button", { name: "Menu", exact: true }).count());
    await shot(p, "phone-home");
  });
  await step("phone_tabs", async () => {
    await open(p, "/photos");
    out("phone_tabs", (await p.locator("nav[data-app-tabs] button").allInnerTexts()).map((s) => s.trim()).join("|"));
    out("phone_mainbar", await p.locator("nav.shell-tabbar:not([data-app-tabs])").count());
    await shot(p, "phone-photos");
  });
  await ph.close();

  // ---- Desktop mode, 1440 × 900 ----
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-US" });
  const page = await ctx.newPage();
  await signIn(page, "desktop", USER);
  await step("group", async () => {
    await page.evaluate(() => fetch("/api/me/desktop", { method: "PUT", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ groups: [], icons: {} }) }));
    await open(page, "/");
    const icons = page.locator("main [data-icon]:not([data-icon^='group:'])");
    await icons.nth(1).waitFor({ timeout: 15000 });
    const [a, b] = [await icons.nth(0).getAttribute("data-icon"), await icons.nth(1).getAttribute("data-icon")];
    const from = await page.locator(`[data-icon="${a}"]`).boundingBox();
    const to = await page.locator(`[data-icon="${b}"]`).boundingBox();
    // The middle of the target's picture (the upper part of the cell).
    const tx = to.x + to.width / 2, ty = to.y + 36;
    await page.mouse.move(from.x + from.width / 2, from.y + 36);
    await page.mouse.down();
    for (let i = 1; i <= 12; i++) { await page.mouse.move(from.x + from.width / 2 + ((tx - from.x - from.width / 2) * i) / 12, from.y + 36 + ((ty - from.y - 36) * i) / 12); await sleep(30); }
    await sleep(300);
    await page.mouse.up();
    await sleep(2000);
    out("group", await page.locator("main [data-icon^='group:']").count());
    const saved = await page.evaluate(() => fetch("/api/me/desktop", { headers: { "X-Strata": "1" } }).then((r) => r.json()));
    out("group_saved", (saved.groups || []).map((g) => g.apps.slice().sort().join("+")).join(",") === [a, b].sort().join("+") ? "yes" : JSON.stringify(saved.groups));
    await shot(page, "desktop-group");
    await page.locator("main [data-icon^='group:']").first().click({ button: "right" });
    await sleep(600);
    out("group_menu", await menuItems(page));
    await page.getByRole("menuitem", { name: "Ungroup" }).first().click();
    await sleep(1500);
    out("ungroup", await page.locator("main [data-icon^='group:']").count());
  });
  await step("icon_menu", async () => {
    await page.locator("main [data-icon]:not([data-icon^='group:'])").first().click({ button: "right" });
    await sleep(600);
    out("icon_menu", await menuItems(page));
    await shot(page, "desktop-icon-menu");
    await page.keyboard.press("Escape");
  });
  await ctx.close();
  const ac = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-US" });
  const adm = await ac.newPage();
  await signIn(adm, "desktop", ADMIN);
  await step("cp_home", async () => {
    const page = adm;
    await page.evaluate(() => sessionStorage.setItem("strata-open-windows", JSON.stringify([{ app: "control", maximized: true }])));
    await open(page, "/");
    await page.locator("[data-cp-home]").waitFor({ timeout: 15000 });
    out("cp_home", await page.locator("[data-cp-group]").count());
    await shot(page, "control-panel");
    await page.evaluate(() => sessionStorage.setItem("strata-open-windows", JSON.stringify([{ app: "control", section: "security", maximized: true }])));
    await open(page, "/");
    await page.getByRole("button", { name: "Firewall", exact: true }).first().click();
    await sleep(2500);
    out("cp_firewall", await page.getByText(/security groups|address sets/i).count() > 0 ? "yes" : "no");
    await page.evaluate(() => sessionStorage.setItem("strata-open-windows", "[]"));
  });
  await ac.close();

  // ---- Files (classic page): copy, paste, properties ----
  const fc = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-US" });
  const f = await fc.newPage();
  await signIn(f, "classic", USER);
  const row = (name) => f.locator(`tr[data-file="${name}"], div[data-file="${name}"]`).first();
  // A folder opens with a click on its name.
  const into = async (name) => {
    try {
      await row(name).locator("button").first().click({ timeout: 15000 });
    } catch (e) {
      out("files_seen", (await f.locator("[data-file]").evaluateAll((l) => l.map((x) => x.getAttribute("data-file")))).join(",") + " at " + (await f.locator("nav[aria-label=Path]").innerText().catch(() => "?")).replace(/\s+/g, " "));
      await shot(f, "files-error");
      throw e;
    }
    await sleep(1500);
  };
  await step("paste", async () => {
    await open(f, "/files");
    await f.locator("[data-files-app]").waitFor({ timeout: 15000 });
    // The shared folder from the places on the left, then the folders in the list.
    await f.locator("nav[aria-label=Places]").getByText(SHARE, { exact: true }).first().click({ timeout: 15000 }).catch(() => into(SHARE));
    await sleep(1500);
    await into("E2ELAY");
    await into("src");
    await row("a.txt").locator("input[type=checkbox], [role=checkbox]").first().click();
    await f.getByRole("button", { name: "Copy", exact: true }).first().click();
    await f.getByRole("button", { name: "Parent folder" }).first().click();
    await sleep(1500);
    await into("dst");
    await f.getByRole("button", { name: "Paste", exact: true }).first().click();
    await row("a.txt").waitFor({ timeout: 20000 });
    out("paste", "yes");
    await shot(f, "files-pasted");
  });
  await step("props", async () => {
    await row("a.txt").click({ button: "right" });
    await sleep(500);
    await f.getByRole("menuitem", { name: "Properties" }).first().click();
    await sleep(1200);
    out("props", (await f.locator("[role=dialog] .tabs button, [role=dialog] [role=tab]").allInnerTexts()).map((s) => s.trim()).join("|"));
    await shot(f, "files-properties");
    await f.keyboard.press("Escape");
  });
  await fc.close();

  // ---- Sign-in page with a two-factor code ----
  if (user2) {
    const lc = await browser.newContext({ viewport: { width: 1280, height: 800 }, locale: "en-US" });
    const l = await lc.newPage();
    await step("login_2fa", async () => {
      await l.addInitScript(() => localStorage.setItem("strata-lang", "en"));
      await open(l, "/");
      await l.locator("[data-auth-screen]").waitFor({ timeout: 15000 });
      await shot(l, "sign-in");
      await l.locator("input[autocomplete=username]").fill(user2);
      await l.locator("input[autocomplete=current-password]").fill(pass2);
      await l.getByRole("button", { name: "Sign in", exact: true }).click();
      await l.locator("input[autocomplete=one-time-code]").waitFor({ timeout: 10000 });
      await l.locator("input[autocomplete=one-time-code]").fill(totp(secret));
      await l.getByRole("button", { name: "Check", exact: true }).click();
      await l.waitForFunction(() => !document.querySelector("[data-auth-screen]"), null, { timeout: 15000 });
      const me = await l.evaluate(() => fetch("/api/me", { headers: { "X-Strata": "1" } }).then((r) => r.json()));
      out("login_2fa", me.username || me.name || "none");
    });
    await lc.close();
  }
  await browser.close();
})();
