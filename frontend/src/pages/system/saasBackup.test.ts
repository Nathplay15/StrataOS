import { describe, expect, it, vi } from "vitest";

// i18n.ts reads the browser at import time: English here.
vi.mock("../../lib/i18n", () => ({ tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])), lang: "en", locale: "en-GB" }));
import { dataLabel, defaultName, googleApis, kindOf } from "./saasBackup";

describe("account backups", () => {
  it("names the kind of connection", () => {
    expect(kindOf({ provider: "microsoft", mode: "org" })).toBe("ms-org");
    expect(kindOf({ provider: "google", mode: "user" })).toBe("g-user");
  });
  it("lists the Google APIs to turn on", () => {
    expect(googleApis(["files", "mail"], false)).toEqual(["Gmail API", "Google Drive API"]);
    expect(googleApis(["contacts"], true)).toEqual(["Admin SDK API", "People API"]);
  });
  it("uses the providers' names", () => {
    expect(dataLabel("files", "google")).toBe("Google Drive");
    expect(dataLabel("files", "microsoft")).toBe("OneDrive");
    expect(dataLabel("mail", "google")).toBe("Gmail");
  });
  it("proposes a name", () => {
    expect(defaultName("g-org", "", "admin@corp.example")).toContain("corp.example");
    expect(defaultName("ms-user", "lea@outlook.com", "")).toBe("lea@outlook.com");
  });
});
