// Global search with the names of other NAS brands (0.19, vm/e2e.d/99w): signs
// in, types each name in the search (Ctrl K) in the given language, opens the
// first result and prints the page it opened, one line per name:
//   <lang>|<name>|<path>
// Arguments: lang=name,name… groups (e.g. "fr=Centre de paquets,corbeille").
// Run by vm/e2e.d/99w-0190-ux-b.sh in the Playwright Docker image.
const { chromium } = require("playwright");
const B = process.env.STRATA_URL || "http://localhost:7070";
const [user, pass] = (process.env.SEARCH_LOGIN || "").split(":");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  const browser = await chromium.launch();
  for (const arg of process.argv.slice(2)) {
    const [lang, list] = [arg.slice(0, arg.indexOf("=")), arg.slice(arg.indexOf("=") + 1)];
    const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 }, locale: lang });
    const page = await ctx.newPage();
    await page.addInitScript((l) => { localStorage.setItem("strata-lang", l); localStorage.setItem("strata-ui-mode", "classic"); }, lang);
    await page.goto(B + "/", { waitUntil: "load" });
    await page.evaluate(async ([u, p]) => {
      await fetch("/api/login", { method: "POST", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ username: u, password: p }) });
      await fetch("/api/me/2fa/postpone", { method: "POST", headers: { "X-Strata": "1" } });
    }, [user, pass]);
    for (const name of list.split(",")) {
      let path = "none";
      try {
        await page.goto(B + "/", { waitUntil: "load" });
        await page.waitForLoadState("networkidle", { timeout: 20000 }).catch(() => {});
        await sleep(800);
        await page.keyboard.press("Control+k");
        const box = page.getByRole("combobox").or(page.locator("input[type=search]")).first();
        await box.fill(name);
        await page.getByRole("option").first().waitFor({ timeout: 10000 });
        await sleep(400);
        await page.keyboard.press("Enter");
        await sleep(1500);
        path = await page.evaluate(() => location.pathname + location.hash);
      } catch (e) {
        path = "error " + String(e.message).split("\n")[0];
      }
      console.log(`${lang}|${name}|${path}`);
    }
    await ctx.close();
  }
  await browser.close();
})();
