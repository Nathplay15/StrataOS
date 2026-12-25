import { describe, expect, it, vi } from "vitest";

// shares.ts translates through i18n.ts, which reads the browser at
// import time; pin English like format.test.ts does.
vi.mock("./i18n", () => ({
  tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
  srv: (s: string) => s,
}));

const { accessOf, ALL_USERS, GUEST, modeWords, newShareDefaults, permWords, shareNameOK, whoLabel } = await import("./shares");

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

describe("accessOf (what the server applies)", () => {
  const sh = (permissions: Record<string, "rw" | "ro" | "none">, o: { guest?: boolean; quotaFull?: boolean; frozen?: boolean } = {}) => ({ permissions, ...o });
  it("the person's own right wins over the groups", () => {
    expect(accessOf(sh({ alice: "none", "@family": "rw" }), "alice", ["family"])).toEqual({ perm: "none" });
    expect(accessOf(sh({ alice: "ro", "@family": "rw" }), "alice", ["family"])).toEqual({ perm: "ro" });
  });
  it("otherwise the best group right, and where it comes from", () => {
    expect(accessOf(sh({ "@a": "ro", "@b": "rw" }), "bob", ["a", "b"])).toEqual({ perm: "rw", via: "@b" });
    expect(accessOf(sh({ [ALL_USERS]: "ro" }), "bob", [])).toEqual({ perm: "ro", via: ALL_USERS });
  });
  it("a share without any right: all users read", () => {
    expect(accessOf(sh({}), "bob", [])).toEqual({ perm: "ro", via: ALL_USERS });
  });
  it("a guest share lets everyone not named read and write", () => {
    expect(accessOf(sh({ alice: "ro" }, { guest: true }), "bob", [])).toEqual({ perm: "rw", via: GUEST });
    expect(accessOf(sh({ alice: "ro" }, { guest: true }), "alice", [])).toEqual({ perm: "ro" });
  });
  it("someone not named in a share with rights: no access", () => {
    expect(accessOf(sh({ alice: "rw" }), "bob", ["x"])).toEqual({ perm: "none" });
  });
  it("a read-only share caps writing", () => {
    expect(accessOf(sh({ bob: "rw" }, { quotaFull: true }), "bob", [])).toEqual({ perm: "ro", capped: true });
    expect(accessOf(sh({ "@f": "rw" }, { frozen: true }), "bob", ["f"])).toEqual({ perm: "ro", via: "@f", capped: true });
  });
  it("names who a right is for", () => {
    expect(whoLabel(ALL_USERS)).toBe("All StrataOS users");
    expect(whoLabel("@family")).toBe("Group family");
    expect(whoLabel(GUEST)).toBe("Guest access");
    expect(whoLabel("bob")).toBe("bob");
  });
});
