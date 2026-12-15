import { describe, expect, it, vi } from "vitest";

// shares.ts translates through i18n.ts, which reads the browser at
// import time; pin English like format.test.ts does.
vi.mock("./i18n", () => ({
  tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
  srv: (s: string) => s,
}));

const { modeWords, newShareDefaults, permWords, shareNameOK } = await import("./shares");

describe("shareNameOK (the server's rule, mirrored)", () => {
  it("accepts ordinary and accented names", () => {
    expect(shareNameOK("Photos")).toBe(true);
    expect(shareNameOK("Vidéos 2026")).toBe(true);
    expect(shareNameOK("a")).toBe(true);
    expect(shareNameOK("x".repeat(63))).toBe(true);
  });
  it("refuses what the server refuses", () => {
    expect(shareNameOK("")).toBe(false);
    expect(shareNameOK(" Foto's")).toBe(false);
    expect(shareNameOK("Foto's")).toBe(false); // the setup wizard strips the apostrophe first
    expect(shareNameOK("-hidden")).toBe(false);
    expect(shareNameOK("a/b")).toBe(false);
    expect(shareNameOK("x".repeat(64))).toBe(false);
  });
  it("refuses the reserved names, in any case", () => {
    for (const n of ["global", "homes", "printers", "print$", "ipc$", "Homes"]) expect(shareNameOK(n)).toBe(false);
  });
});

describe("newShareDefaults", () => {
  it("only its creator can open it, read and write", () => {
    const s = newShareDefaults("Photos", "/volume1", "nathan");
    expect(s.path).toBe("/volume1/Photos");
    expect(s.permissions).toEqual({ nathan: "rw" });
    expect(s.smb).toBe(true);
    expect(s.guest).toBe(false);
  });
  it("without a volume or a creator it stays unplaced and unshared", () => {
    const s = newShareDefaults("", "");
    expect(s.path).toBe("");
    expect(s.permissions).toEqual({});
    expect(newShareDefaults("", "/volume1").path).toBe("/volume1/share");
  });
});

describe("rights in words", () => {
  it("permWords", () => {
    expect(permWords("rw")).toBe("read and write");
    expect(permWords("ro")).toBe("read only");
    expect(permWords("none")).toBe("no access");
    expect(permWords(undefined)).toBe("");
  });
  it("modeWords reads the owner's and everyone's bits", () => {
    expect(modeWords("drwxr-xr-x")).toBe("Read and write · anyone can read it");
    expect(modeWords("-rw-------")).toBe("Read and write");
    expect(modeWords("dr-x------")).toBe("Read only");
    expect(modeWords("d---------")).toBe("No access");
    expect(modeWords("drwxrwxrwx")).toBe("Read and write · anyone can change it");
    expect(modeWords(undefined)).toBe("");
    expect(modeWords("short")).toBe("short");
  });
});
