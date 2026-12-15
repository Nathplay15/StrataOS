// Tracking for the one frontend dependency Dependabot cannot see.
//
// SheetJS ("xlsx") is not published on npm any more (the registry copy
// stopped at the vulnerable 0.18.5); the maintained releases are
// tarballs on the vendor's CDN, pinned by URL in package.json. So no
// bot proposes its updates and npm audit does not cover it: this check
// is the tracking. It pins the reviewed release — version, vendor URL
// and the sha512 fingerprint of the tarball — and fails when
// package.json, package-lock.json or the Dependabot note drift from
// that pin, so a bump is always a deliberate, reviewed change of all
// of them together. It runs with `npm test`, hence in CI.
//
//   node scripts/xlsx-check.mjs           offline: pin vs manifests
//   node scripts/xlsx-check.mjs --online  also download the tarball
//                                         from the vendor and verify
//                                         its sha512 against the pin
//
// To bump: check https://cdn.sheetjs.com/ for a newer release, read
// its changelog for security fixes, update the URL in package.json,
// regenerate package-lock.json (npm install), then update PIN below
// and the "current:" note in .github/dependabot.yml, and run this
// script with --online so the new fingerprint is verified against
// the vendor's bytes, not just copied from the lockfile.
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const PIN = {
  version: "0.20.3",
  url: "https://cdn.sheetjs.com/xlsx-0.20.3/xlsx-0.20.3.tgz",
  // sha512 of the vendor tarball, as npm records it in the lockfile.
  integrity: "sha512-oLDq3jw7AcLqKWH2AhCpVTZl8mf6X2YReP+Neh0SJUzV/BdZYjth94tG5toiMB1PPrYtxOCfaoUCkvtuH+3AJA==",
};

const here = dirname(fileURLToPath(import.meta.url));
const readJson = (p) => JSON.parse(readFileSync(p, "utf8"));
const problems = [];
const check = (what, got, want) => {
  if (got !== want) problems.push(`${what}: got ${JSON.stringify(got)}, pinned ${JSON.stringify(want)}`);
};

const pkg = readJson(join(here, "../package.json"));
check("package.json dependencies.xlsx", pkg.dependencies?.xlsx, PIN.url);

const lock = readJson(join(here, "../package-lock.json"));
check("package-lock.json root dependencies.xlsx", lock.packages?.[""]?.dependencies?.xlsx, PIN.url);
const entry = lock.packages?.["node_modules/xlsx"];
if (!entry) problems.push("package-lock.json has no node_modules/xlsx entry");
else {
  check("package-lock.json xlsx version", entry.version, PIN.version);
  check("package-lock.json xlsx resolved", entry.resolved, PIN.url);
  check("package-lock.json xlsx integrity", entry.integrity, PIN.integrity);
}

// The pin itself must be a well-formed sha512 fingerprint (64 bytes),
// and the URL must name the pinned version on the vendor's CDN.
if (!/^sha512-[A-Za-z0-9+/]{86}==$/.test(PIN.integrity) || Buffer.from(PIN.integrity.slice(7), "base64").length !== 64)
  problems.push("the pinned integrity is not a sha512 fingerprint");
check("pinned URL for the pinned version", PIN.url, `https://cdn.sheetjs.com/xlsx-${PIN.version}/xlsx-${PIN.version}.tgz`);

// The Dependabot note is where a human looks first: its "current:"
// version must be the pinned one.
const dependabot = readFileSync(join(here, "../../.github/dependabot.yml"), "utf8");
if (!dependabot.includes(`(current: ${PIN.version})`))
  problems.push(`.github/dependabot.yml does not say "(current: ${PIN.version})" for xlsx`);

if (process.argv.includes("--online")) {
  const res = await fetch(PIN.url);
  if (!res.ok) problems.push(`downloading ${PIN.url}: HTTP ${res.status}`);
  else {
    const bytes = Buffer.from(await res.arrayBuffer());
    const got = `sha512-${createHash("sha512").update(bytes).digest("base64")}`;
    check(`sha512 of the tarball served by the vendor (${bytes.length} bytes)`, got, PIN.integrity);
  }
}

if (problems.length) {
  console.error("xlsx tracking check failed:");
  for (const p of problems) console.error(`  - ${p}`);
  console.error("See the bump procedure at the top of frontend/scripts/xlsx-check.mjs.");
  process.exit(1);
}
console.log(`xlsx ${PIN.version}: vendor URL and sha512 fingerprint pinned and consistent${process.argv.includes("--online") ? ", tarball verified against the vendor" : ""}.`);
