// The family apps used for real (0.27.1, vm/e2e.d/99x-0271-apps-browser.sh):
// in each one, something is typed, saved, and looked for again after the page
// is loaded anew; the links for other people are opened by a phone without an
// account. Prints "<name>=kept" or "<name>=error …" lines, and:
//   pass_codes   number of QR codes of the guest pass (Wi-Fi, page)
//   pass_notice  how far its link goes, as said under it
// Run in the Playwright Docker image; STRATA_URL, APPS_USER=user:password (an
// account which can write in the shared folder APPS_SHARE), APPS_SHOTS
// (optional folder for pictures).
const { chromium, devices } = require("playwright");
const B = process.env.STRATA_URL || "http://localhost:7070";
const [user, pass] = (process.env.APPS_USER || "").split(":");
const SHARE = process.env.APPS_SHARE || "";
const SHOTS = process.env.APPS_SHOTS;
const out = (k, v) => console.log(`${k}=${v}`);
// The links may hold an address of the VM only it can reach: same path here.
const here = (u) => B + new URL(u).pathname;

(async () => {
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 }, locale: "en-US" });
  await ctx.addInitScript(() => localStorage.setItem("strata-lang", "en"));
  ctx.setDefaultTimeout(12000);
  const first = await ctx.newPage();
  await first.goto(B + "/");
  const login = await first.evaluate(async ([username, password]) => {
    const h = { "X-Strata": "1", "Content-Type": "application/json" };
    const r = await fetch("/api/login", { method: "POST", headers: h, body: JSON.stringify({ username, password }) });
    await fetch("/api/me/2fa/postpone", { method: "POST", headers: h });
    await fetch("/api/me/desktop", { method: "PUT", headers: h, body: JSON.stringify({ uiMode: "classic" }) });
    return r.status;
  }, [user, pass]);
  out("login", login);
  const phone = await browser.newContext({ ...devices["Pixel 7"], locale: "en-US", ignoreHTTPSErrors: true });
  phone.setDefaultTimeout(12000);

  const step = async (name, path, fn) => {
    const p = await ctx.newPage();
    const errs = [];
    p.on("pageerror", (e) => errs.push("script error: " + e.message));
    p.on("response", (r) => { if (r.status() >= 500) errs.push(`${r.status()} on ${new URL(r.url()).pathname}`); });
    const open = async () => { await p.goto(B + path, { waitUntil: "load" }); await p.locator("main h1").first().waitFor(); };
    const btn = (n, root = p) => root.getByRole("button", { name: n, exact: true });
    const dlg = p.getByRole("dialog").last();
    // After a fresh load, the page shows what was typed.
    const sees = async (text) => { await open(); await p.getByText(text).first().waitFor(); };
    try {
      await open();
      await fn({ p, open, btn, dlg, sees });
      out(name, errs.length ? "error " + errs[0] : "kept");
    } catch (e) {
      const text = await p.evaluate(() => (document.querySelector("[role=dialog]") || document.querySelector("main") || document.body).innerText).catch(() => "");
      out(name, `error ${String(e.message).split("\n")[0]} ${errs.join(" ")} | ${p.url().replace(B, "")}: ${text.replace(/\s+/g, " ").slice(0, 300)}`);
      if (SHOTS) await p.screenshot({ path: `${SHOTS}/failed-${name}.png` }).catch(() => {});
    }
    await p.close();
  };
  const visitor = async (url, text) => {
    const v = await phone.newPage();
    await v.goto(here(url), { waitUntil: "load" });
    await v.locator("body").getByText(text).first().waitFor().catch(async () => {
      if (SHOTS) await v.screenshot({ path: `${SHOTS}/failed-visitor.png` });
      throw new Error(`the visitor's phone shows, at ${new URL(url).pathname.slice(0, 5)}: ${(await v.locator("body").innerText()).replace(/\s+/g, " ").slice(0, 200)}`);
    });
    await v.close();
  };

  const STEPS = [
    ["notes", "/notes", async ({ p, btn, sees }) => {
      await btn("New note").first().click();
      await p.getByPlaceholder("Title", { exact: true }).fill("E2E holidays");
      await p.getByPlaceholder(/^Write here/).fill("Pack the tent and the stove");
      await p.waitForResponse((r) => r.request().method() === "PUT" && /\/api\/notes\//.test(r.url()) && r.status() === 200);
      await sees("E2E holidays");
      await p.getByText("E2E holidays").first().click();
      await p.getByText("Pack the tent and the stove").or(p.locator("textarea")).first().waitFor();
      const body = await p.evaluate(() => fetch("/api/notes", { headers: { "X-Strata": "1" } }).then((r) => r.json()));
      if (!JSON.stringify(body).includes("Pack the tent")) throw new Error("the text of the note is not kept");
    }],
    ["lists", "/lists", async ({ p, btn, dlg }) => {
      await btn(/shopping list/i).first().click();
      await dlg.getByLabel("Name").fill("E2E shopping");
      await btn("Create", dlg).click();
      const add = p.getByPlaceholder(/^Add a product/);
      await add.fill("E2E oat milk");
      await add.press("Enter");
      await p.getByText("E2E oat milk").first().waitFor();
      await p.reload();
      await p.getByText("E2E shopping").first().click();
      await p.getByText("E2E oat milk").first().waitFor();
    }],
    ["budget", "/budget", async ({ p, btn, dlg, sees }) => {
      await btn("Create our budget").click();
      await dlg.getByLabel("Name").fill("E2E budget");
      await btn("Create", dlg).click();
      await dlg.waitFor({ state: "hidden" });
      await btn("Add a transaction").click();
      await dlg.getByLabel(/^Amount/).fill("12.50");
      await dlg.getByLabel("Label").fill("E2E bakery");
      await btn(/^(Add|Save)$/, dlg).click();
      await dlg.waitFor({ state: "hidden" });
      await sees("E2E bakery");
    }],
    ["meals", "/meals", async ({ p, btn, dlg, sees }) => {
      await btn("Start a meal plan").click();
      await dlg.getByLabel("Name").fill("E2E plan");
      await btn("Create", dlg).click();
      await dlg.waitFor({ state: "hidden" });
      await p.getByRole("button", { name: /^Add a meal for/ }).first().click();
      await dlg.getByRole("radio", { name: "Something else" }).click();
      await dlg.getByPlaceholder(/pizza night/).fill("E2E pizza night");
      await btn(/^(Add|Save)$/, dlg).click();
      await sees("E2E pizza night");
    }],
    ["chat", "/chat", async ({ p, sees }) => {
      await p.getByText("Family", { exact: true }).last().click();
      const w = p.getByPlaceholder("Write a message");
      await w.fill("E2E hello all");
      await w.press("Enter");
      await sees("E2E hello all");
    }],
    ["parcels", "/parcels", async ({ p, btn, sees }) => {
      await p.getByPlaceholder("6A12345678901").fill("1Z999AA10123456784");
      await p.getByPlaceholder(/Shoes for/).fill("E2E boots");
      await btn("Follow this parcel").click();
      await p.getByText("E2E boots").first().waitFor();
      await sees("E2E boots");
    }],
    ["library", "/library", async ({ btn, dlg, sees }) => {
      await btn("Add by hand").click();
      await dlg.getByLabel("Title").fill("E2E atlas");
      await btn("Add", dlg).click();
      await sees("E2E atlas");
    }],
    ["upkeep", "/upkeep", async ({ btn, dlg, sees }) => {
      await btn("Add to the logbook").click();
      await dlg.getByLabel(/^Name/).fill("E2E old van");
      await btn("Add", dlg).click();
      await sees("E2E old van");
    }],
    ["garden", "/garden", async ({ p, open, btn, dlg }) => {
      await btn("Add a plant").first().click();
      await dlg.getByPlaceholder("The big monstera").fill("E2E basil");
      await btn("Add", dlg).click();
      await dlg.getByText("E2E basil").first().waitFor();
      await open();
      await p.getByRole("button", { name: "My plants" }).click();
      await p.getByText("E2E basil").first().waitFor();
    }],
    ["warranty", "/warranty", async ({ btn, dlg, sees }) => {
      await btn("Add an item").first().click();
      await dlg.getByPlaceholder("Washing machine").fill("E2E dishwasher");
      await btn("Add", dlg).click();
      await sees("E2E dishwasher");
    }],
    // A link for the pet-sitter, opened by a phone without an account.
    ["pets", "/pets", async ({ p, btn, dlg, sees }) => {
      await btn("Add a pet").first().click();
      await dlg.getByLabel("Name").first().fill("E2E Filou");
      await btn(/^(Add|Save)$/, dlg).click();
      await sees("E2E Filou");
      await p.getByText("E2E Filou").first().click();
      await btn("Pet-sitter sheet").click();
      await btn("Make a guest link").click();
      const url = await dlg.getByLabel("Guest link").inputValue();
      await dlg.locator("[data-link-reach=home]").waitFor();
      await visitor(url, "E2E Filou");
    }],
    ["emergency", "/emergency", async ({ p, btn, dlg, sees }) => {
      await p.locator("main section, main .card").filter({ hasText: /^Instructions/ }).getByRole("button", { name: "Add" }).first().click();
      await dlg.locator("input:visible").first().fill("E2E call grandma");
      await btn(/^(Add|Save)$/, dlg).click();
      await sees("E2E call grandma");
    }],
    ["papers", "/papers", async ({ p, sees }) => {
      await p.locator("input[type=file]").first().setInputFiles({ name: "E2E invoice.pdf", mimeType: "application/pdf", buffer: Buffer.from("%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj 2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj 3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF\n") });
      await p.getByText("E2E invoice").first().waitFor();
      await sees("E2E invoice");
    }],
    // A file sent, then shared with someone who has no account.
    ["files", "/files", async ({ p, open, btn, dlg }) => {
      await p.getByText(SHARE, { exact: true }).last().click();
      await p.locator("button:enabled").filter({ hasText: /^Upload/ }).first().waitFor();
      await p.locator("input[type=file]").first().setInputFiles({ name: "e2e-letter.txt", mimeType: "text/plain", buffer: Buffer.from("dear all") });
      await p.getByText("e2e-letter.txt").first().waitFor();
      await open();
      await p.getByText(SHARE, { exact: true }).last().click();
      await p.getByText("e2e-letter.txt").first().waitFor();
      await p.getByText("e2e-letter.txt").first().click({ button: "right" });
      await p.getByText(/^Share a link/).first().click();
      await btn("Create link", dlg).click();
      const url = await dlg.locator("input[readonly]").inputValue();
      await dlg.locator("[data-link-reach=home]").waitFor();
      await visitor(url, "e2e-letter.txt");
    }],
    // The Wi-Fi first, then the page; the guest's phone opens it.
    ["guests", "/guests", async ({ p, open, btn, dlg }) => {
      await p.getByRole("button", { name: "House book", exact: true }).click();
      await p.getByLabel("Wi-Fi for guests").selectOption("manual");
      await p.getByLabel("Network name").fill("E2E Box");
      await p.getByLabel("Password").fill("e2e-wifi-pass");
      await p.locator("main textarea").first().fill("E2E feed the cat");
      const saved = p.waitForResponse((r) => r.request().method() === "PUT" && r.url().includes("/api/guests/") && r.ok());
      await btn("Save the house book").click();
      await saved;
      await open();
      await btn("Give a pass").first().click();
      await dlg.locator("input:visible").first().fill("E2E sitter");
      await btn("Give the pass", dlg).click();
      const codes = p.locator("[data-pass-codes]");
      await codes.waitFor();
      await codes.locator("img").nth(1).waitFor();
      out("pass_codes", await codes.locator("img").count());
      out("pass_notice", (await codes.locator("[data-link-reach]").getAttribute("data-link-reach")));
      if (SHOTS) await p.screenshot({ path: `${SHOTS}/guests.png` });
      await visitor((await codes.locator("code").innerText()).trim(), "E2E feed the cat");
      await p.setViewportSize({ width: 390, height: 840 });
      await p.waitForTimeout(300);
      if (SHOTS) await p.screenshot({ path: `${SHOTS}/guests-phone.png` });
      const wide = await p.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      if (wide > 6) throw new Error(`too wide on a phone by ${wide}px`);
    }],
  ];
  // Three at a time: each has its own page.
  const only = (process.env.APPS_ONLY || "").split(",").filter(Boolean);
  const todo = STEPS.filter((s) => !only.length || only.includes(s[0]));
  await Promise.all([0, 1, 2].map(async () => { for (let s = todo.shift(); s; s = todo.shift()) await step(...s); }));
  await browser.close();
})();
