import { afterEach, describe, expect, it, vi } from "vitest";

// i18n.ts reads the browser when imported: each case gets a fresh module
// with its own browser (saved language, languages, storage).
async function load(opts: { saved?: string; browser?: string; storage?: boolean }) {
  vi.resetModules();
  const data = new Map<string, string>();
  if (opts.saved) data.set("strata-lang", opts.saved);
  const broken = () => {
    throw new Error("private mode");
  };
  vi.stubGlobal("localStorage", {
    getItem: (k: string) => data.get(k) ?? null,
    setItem: opts.storage === false ? broken : (k: string, v: string) => void data.set(k, v),
    removeItem: (k: string) => void data.delete(k),
  });
  vi.stubGlobal("navigator", { languages: [opts.browser ?? "en-US"], language: opts.browser ?? "en-US" });
  vi.stubGlobal("document", { documentElement: {} });
  return import("./i18n");
}

afterEach(() => vi.unstubAllGlobals());

describe("installLangToAdopt", () => {
  it("starts the first setup in the installer's language", async () => {
    const m = await load({ browser: "en-US" });
    expect(m.installLangToAdopt("fr")).toBe("fr");
    expect(m.installLangToAdopt("zh")).toBe("zh");
  });
  it("keeps a language chosen in this browser", async () => {
    const m = await load({ saved: "de", browser: "en-US" });
    expect(m.installLangToAdopt("fr")).toBeNull();
  });
  it("does nothing when already in that language, or for unknown values", async () => {
    const m = await load({ browser: "fr-FR" });
    expect(m.lang).toBe("fr");
    expect(m.installLangToAdopt("fr")).toBeNull();
    expect(m.installLangToAdopt(undefined)).toBeNull();
    expect(m.installLangToAdopt("ja")).toBeNull();
  });
  it("never when the browser cannot keep the choice (no reload loop)", async () => {
    const m = await load({ browser: "en-US", storage: false });
    expect(m.installLangToAdopt("fr")).toBeNull();
  });
});
