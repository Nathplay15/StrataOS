import { describe, expect, it, vi } from "vitest";

// i18n.ts reads the browser at import time: English here.
vi.mock("../../lib/i18n", () => ({ tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])), lang: "en", locale: "en-GB" }));
import { cleanDomain, dnsReady, quotaLabel, shownRecords, usedPct, validDomain, wizardConfig, type MailConfig, type MailRecord } from "./mail";
import { STRATA_APPS } from "../../lib/strataApps";

const base: MailConfig = { enabled: false, hostname: "", domains: [], accounts: [{ user: "alice", quotaMB: 500 }], aliases: [], spam: {}, relay: {} };

describe("mail page helpers", () => {
  it("cleans what a beginner types as a domain", () => {
    expect(cleanDomain(" https://www.Dupont-Family.com/contact ")).toBe("dupont-family.com");
    expect(cleanDomain("me@example.org")).toBe("example.org");
    expect(validDomain("example.org")).toBe(true);
    expect(validDomain("example")).toBe(false);
    expect(validDomain("192.0.2.1")).toBe(false);
  });
  it("builds the wizard's configuration", () => {
    const c = wizardConfig(base, "WWW.example.com", ["alice", "bob"], { host: "smtp.example.net", user: "u", password: "p" });
    expect(c.enabled).toBe(true);
    expect(c.hostname).toBe("mail.example.com");
    expect(c.domains).toEqual([{ name: "example.com" }]);
    expect(c.accounts).toEqual([{ user: "alice", quotaMB: 500 }, { user: "bob" }]);
    expect(c.relay.port).toBe(587);
    expect(wizardConfig(base, "example.com", ["alice"], null).relay).toEqual({});
  });
  it("words and sizes", () => {
    expect(quotaLabel(2048)).toBe("2 GB");
    expect(quotaLabel(500)).toBe("500 MB");
    expect(usedPct(512 * 1024 * 1024, 1024)).toBe(50);
    expect(usedPct(5, 0)).toBe(0);
  });
  it("records: advanced ones hidden in simple mode, ready when all are published", () => {
    const r = (kind: MailRecord["kind"], status?: MailRecord["status"], advanced?: boolean): MailRecord => ({ domain: "example.com", kind, type: "TXT", name: "", host: "", value: "", zone: "", status, advanced });
    const recs = [r("mx", "ok"), r("spf", "ok"), r("srv-imaps", "missing", true)];
    expect(shownRecords(recs, true)).toHaveLength(2);
    expect(dnsReady(recs)).toBe(true);
    expect(dnsReady([r("mx", "ok"), r("dkim", "missing")])).toBe(false);
  });
  it("is a StrataOS app installed from its own page", () => {
    const a = STRATA_APPS.find((x) => x.id === "mail")!;
    expect(a.component).toBe("mail");
    expect(a.setup).toBe(true);
    expect(a.open).toBe("/apps/mail");
  });
});
