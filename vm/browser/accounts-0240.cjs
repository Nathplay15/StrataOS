// Password change asked at sign-in and the invitation page (0.24,
// vm/e2e.d/99x-0240-accounts-browser.sh) in a real browser, English. Prints
// "<name>=<value>" lines:
//   gate, gate_blocked          the sign-in page leads to "Choose a new password"; nothing else answers
//   weak_disabled, weak_rules   a weak new password: button disabled, rules marked as not met
//   changed, me                 the change goes through, the interface opens
//   inv_form, inv_done, inv_me  the invitation page on a phone makes an account that can sign in
// Run in the Playwright Docker image; STRATA_URL, ACC_FORCE=user:password:newpassword
// (an account whose password change is asked), ACC_INVITE=token:user:password
// (an invitation link without approval), ACC_SHOTS (optional folder for pictures).
const { chromium } = require("playwright");
const B = process.env.STRATA_URL || "http://localhost:7070";
const [fu, fp, fnew] = (process.env.ACC_FORCE || "").split(":");
const [tok, iu, ip] = (process.env.ACC_INVITE || "").split(":");
const SHOTS = process.env.ACC_SHOTS;
const out = (k, v) => console.log(`${k}=${v}`);
const shot = async (page, name) => { if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}.png` }).catch(() => {}); };
// A failed step says what the page showed (address and first words), so a
// failure in CI can be understood from the check's message alone.
let shown = null;
const step = async (name, fn) => {
  try {
    await fn();
  } catch (e) {
    let page = "";
    if (shown) {
      const text = await shown.evaluate(() => document.body.innerText).catch(() => "");
      page = ` | page ${shown.url().replace(B, "")}: ${text.replace(/\s+/g, " ").slice(0, 160)}`;
      await shot(shown, "failed-" + name);
    }
    out(name, "error " + String(e.message).split("\n")[0] + page);
  }
};
const me = (page) => page.evaluate(() => fetch("/api/me", { headers: { "X-Strata": "1" } }).then((r) => r.json()));

(async () => {
  const browser = await chromium.launch();

  // ---- Desktop: the change asked at the first sign-in ----
  const dc = await browser.newContext({ viewport: { width: 1280, height: 800 }, locale: "en-US" });
  const d = await dc.newPage();
  shown = d;
  await d.addInitScript(() => localStorage.setItem("strata-lang", "en"));
  await step("gate", async () => {
    // The sign-in, with the server's answer kept for the message. CI
    // runners are shared and slow at times: generous waits, and when the
    // page still shows the sign-in form afterwards (answer lost, or the form
    // drawn again under the click), the page is opened again once (the
    // session cookie, if set, leads straight to the change) and signed in
    // again if needed; gate_note says so in the test log.
    const signIn = async () => {
      await d.locator("[data-auth-screen]").waitFor({ timeout: 30000 });
      await d.locator("input[autocomplete=username]").fill(fu);
      await d.locator("input[autocomplete=current-password]").fill(fp);
      const answer = d.waitForResponse((r) => r.url().endsWith("/api/login") && r.request().method() === "POST", { timeout: 30000 });
      await d.getByRole("button", { name: "Sign in", exact: true }).click();
      return answer.then((r) => r.status(), (e) => "none (" + String(e.message).split("\n")[0] + ")");
    };
    const gateShown = () => d.locator("[data-password-change]").waitFor({ timeout: 30000 }).then(() => true, () => false);
    await d.goto(B + "/", { waitUntil: "load" });
    const answers = [await signIn()];
    if (!(await gateShown())) {
      out("gate_note", `no password change page after the sign-in (answer ${answers[0]}): page opened again`);
      await d.goto(B + "/", { waitUntil: "load" });
      await Promise.race([d.locator("[data-password-change]").waitFor({ timeout: 30000 }), d.locator("[data-auth-screen]").waitFor({ timeout: 30000 })]).catch(() => {});
      if (await d.locator("[data-auth-screen]").count()) answers.push(await signIn());
      if (!(await gateShown())) throw new Error(`no password change page (sign-in answers: ${answers.join(", ")})`);
    }
    out("gate", await d.locator("[data-password-change]").getAttribute("data-password-change"));
    out("gate_blocked", await d.evaluate(() => fetch("/api/shares", { headers: { "X-Strata": "1" } }).then((r) => r.status)));
    await shot(d, "password-change");
  });
  await step("weak_disabled", async () => {
    const g = d.locator("[data-password-change]");
    await g.locator("input[autocomplete=current-password]").fill(fp);
    const nw = g.locator("input[autocomplete=new-password]");
    await nw.nth(0).fill("weak1");
    await nw.nth(1).fill("weak1");
    out("weak_disabled", await g.getByRole("button", { name: "Change my password" }).isDisabled());
    out("weak_rules", await g.locator("[data-password-rules] li.text-danger").count());
    await shot(d, "password-change-weak");
  });
  await step("changed", async () => {
    const g = d.locator("[data-password-change]");
    const nw = g.locator("input[autocomplete=new-password]");
    await nw.nth(0).fill(fnew);
    await nw.nth(1).fill(fnew);
    await g.getByRole("button", { name: "Change my password" }).click();
    await d.waitForFunction(() => !document.querySelector("[data-password-change]"), null, { timeout: 30000 });
    out("changed", "yes");
    const m = await me(d);
    out("me", `${m.username}:${m.passwordChange || "none"}`);
    await d.waitForTimeout(1500);
    await shot(d, "password-changed");
  });
  await dc.close();

  // ---- Phone: the invitation page ----
  if (tok) {
    const pc = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true, locale: "en-US" });
    const p = await pc.newPage();
    shown = p;
    await p.addInitScript(() => localStorage.setItem("strata-lang", "en"));
    await step("inv_form", async () => {
      await p.goto(B + "/invite/" + tok, { waitUntil: "load" });
      const f = p.locator("[data-invite-form]");
      await f.waitFor({ timeout: 30000 });
      out("inv_form", 1);
      await f.locator("input[autocomplete=name]").fill("Browser Invited");
      await f.locator("input[autocomplete=username]").fill(iu);
      const nw = f.locator("input[autocomplete=new-password]");
      await nw.nth(0).fill(ip);
      await nw.nth(1).fill(ip);
      await shot(p, "invite-form");
      await f.getByRole("button", { name: "Create my account" }).click();
      await p.getByRole("button", { name: "Sign in" }).waitFor({ timeout: 30000 });
      out("inv_done", "yes");
      await shot(p, "invite-done");
      const st = await p.evaluate(async ([u, pw]) => {
        const r = await fetch("/api/login", { method: "POST", headers: { "X-Strata": "1", "Content-Type": "application/json" }, body: JSON.stringify({ username: u, password: pw }) });
        return r.status;
      }, [iu, ip]);
      const m = await me(p);
      out("inv_me", `${st}:${m.username}`);
    });
    await pc.close();
  }
  await browser.close();
})();
