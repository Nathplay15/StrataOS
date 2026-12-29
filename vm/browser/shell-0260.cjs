// The desktop shell of 0.26 (vm/e2e.d/99x-0260-shell.sh) in a real browser,
// English, desktop mode at 1440 × 900. Prints "<name>=<value>" lines:
//   pill_first, pill_windows       the left pill: apps first, open windows as icons inside
//   launch_bar, launch_esc         the apps hide the top bar; Esc closes them
//   edit_open, edit_count          desktop menu → Customize widgets: the edit mode and its n/limit
//   edit_add, edit_remove, edit_done   add a widget from the gallery, remove it with −, Done
//   notif_all                      the bell's "See all" opens the full list
//   tasks_tabs, tasks_empty        the Task Center tabs and the empty picture
//   search_chips, search_help, search_mark, search_only_help   the search overlay
// Run in the Playwright Docker image; STRATA_URL, SHELL_ADMIN=user:password, SHELL_SHOTS (optional).
const { chromium } = require("playwright");
const B = process.env.STRATA_URL || "http://localhost:7070";
const [user, pass] = (process.env.SHELL_ADMIN || "").split(":");
const SHOTS = process.env.SHELL_SHOTS;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const out = (k, v) => console.log(`${k}=${v}`);
const shot = async (page, name) => { if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}.png` }).catch(() => {}); };
const step = async (name, fn) => { try { await fn(); } catch (e) { out(name, "error " + String(e.message).split("\n")[0]); } };
const prefs = (page) => page.evaluate(() => fetch("/api/me/desktop", { headers: { "X-Strata": "1" } }).then((r) => r.json()));

async function open(page, path) {
  await page.goto(B + path, { waitUntil: "load" });
  await page.waitForLoadState("networkidle", { timeout: 20000 }).catch(() => {});
  await sleep(1200);
}

(async () => {
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-US" });
  const page = await ctx.newPage();
  await page.goto(B + "/", { waitUntil: "load" });
  await page.evaluate(async ([u, p]) => {
    localStorage.setItem("strata-lang", "en");
    localStorage.setItem("strata-ui-mode", "desktop");
    localStorage.setItem("strata-widgets-open", "1");
    await fetch("/api/login", { method: "POST", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ username: u, password: p }) });
    await fetch("/api/me/2fa/postpone", { method: "POST", headers: { "X-Strata": "1" } });
    await fetch("/api/me/desktop", { method: "PUT", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ uiMode: "desktop", widgets: ["device", "status"], widgetOpts: {} }) });
    sessionStorage.setItem("strata-open-windows", JSON.stringify([{ app: "files" }]));
  }, [user, pass]);
  await open(page, "/");
  await page.locator("#strata-taskbar").waitFor({ timeout: 15000 });

  await step("pill", async () => {
    out("pill_first", await page.locator("#strata-taskbar button").first().getAttribute("aria-label"));
    const w = page.locator('#strata-taskbar [data-bar="pill"] [data-bar-window]');
    await w.first().waitFor({ timeout: 10000 });
    out("pill_windows", `${await w.count()}:${await w.first().getAttribute("aria-label")}:${(await w.first().innerText()).trim() === "" ? "icon" : "text"}`);
    await shot(page, "topbar-pill");
  });

  await step("launch", async () => {
    await page.locator("#strata-taskbar button").first().click();
    await page.locator('[role=dialog][aria-label="Main menu"]').waitFor({ timeout: 10000 });
    out("launch_bar", await page.locator("#strata-taskbar").evaluate((el) => getComputedStyle(el).visibility));
    await shot(page, "launchpad");
    await page.keyboard.press("Escape");
    await sleep(500);
    out("launch_esc", await page.locator('[role=dialog][aria-label="Main menu"]').count());
  });

  await step("edit_open", async () => {
    // A right-click on the desktop itself (not on an icon or a widget).
    await page.evaluate(() => sessionStorage.setItem("strata-open-windows", "[]"));
    await open(page, "/");
    await page.evaluate(() => document.querySelector("main").dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 900, clientY: 500 })));
    await page.getByRole("menuitem", { name: "Customize widgets" }).click();
    await page.locator("[data-widget-editor]").waitFor({ timeout: 10000 });
    out("edit_open", "yes");
    out("edit_count", (await page.locator("[data-widget-count]").innerText()).trim());
    await shot(page, "widget-edit");
  });
  await step("edit_add", async () => {
    await page.getByRole("button", { name: "Add Network throughput" }).click();
    await page.locator('[data-edit-widget="network"]').waitFor({ timeout: 10000 });
    await sleep(800);
    out("edit_add", (await prefs(page)).widgets.join(","));
  });
  await step("edit_remove", async () => {
    await page.locator('[data-edit-widget="network"] button[aria-label^="Remove"]').click();
    await page.locator('[data-edit-widget="network"]').waitFor({ state: "detached", timeout: 10000 });
    await sleep(800);
    out("edit_remove", (await prefs(page)).widgets.join(","));
  });
  await step("edit_done", async () => {
    await page.getByRole("button", { name: "Done", exact: true }).click();
    await sleep(500);
    out("edit_done", await page.locator("[data-widget-editor]").count());
  });

  await step("notif_all", async () => {
    await page.locator('button[aria-haspopup="dialog"][aria-label^="Notifications"]').first().click();
    await sleep(800);
    await shot(page, "notifications");
    await page.locator("[data-notif-all]").click();
    await page.locator("[data-notif-history]").waitFor({ timeout: 15000 });
    out("notif_all", "yes");
    await page.evaluate(() => sessionStorage.setItem("strata-open-windows", "[]"));
    await open(page, "/");
  });

  await step("tasks", async () => {
    await page.locator('#strata-taskbar button[aria-label^="Tasks"]').first().click();
    await page.locator("[data-task-center]").waitFor({ timeout: 10000 });
    out("tasks_tabs", (await page.locator("[data-task-center] [role=tab]").allInnerTexts()).map((s) => s.replace(/\d+/g, "").trim()).join("|"));
    await page.locator('[data-task-tab="uploads"]').click();
    await sleep(300);
    out("tasks_empty", await page.locator("[data-task-center] [data-tasks-empty] svg").count());
    await shot(page, "task-center");
    await page.keyboard.press("Escape");
  });

  await step("search", async () => {
    await page.keyboard.press("Control+k");
    const box = page.getByRole("combobox");
    await box.fill("backup");
    await page.locator('[data-search-group="help"]').waitFor({ timeout: 15000 });
    out("search_chips", (await page.locator("[data-search-chip]").allInnerTexts()).map((s) => s.trim()).join("|"));
    out("search_help", "yes");
    out("search_mark", (await page.locator("#global-search-results mark").count()) > 0 ? "yes" : "no");
    await shot(page, "search");
    await page.locator('[data-search-chip="help"]').click();
    await sleep(500);
    out("search_only_help", (await page.locator("[data-search-group]").evaluateAll((l) => l.map((x) => x.getAttribute("data-search-group")))).join(","));
    await page.keyboard.press("Escape");
  });

  await page.evaluate(() => fetch("/api/me/desktop", { method: "PUT", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ widgets: null, widgetOpts: {}, uiMode: "classic" }) }));
  await browser.close();
})();
