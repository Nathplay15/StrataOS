import { describe, expect, it } from "vitest";
import { BASE_POLICY, kinds, meets, rules, strength } from "./passpolicy";

describe("password rules", () => {
  it("keeps the old rule by default", () => {
    expect(meets(BASE_POLICY, "alice", "alice123")).toBe(true);
    expect(meets(BASE_POLICY, "alice", "short")).toBe(false);
    expect(meets(BASE_POLICY, "alice", "abc:defgh")).toBe(false);
  });
  it("checks the kinds and the login name", () => {
    const p = { ...BASE_POLICY, minLength: 10, mixed: true, noName: true };
    expect(rules(p, "alice", "abcdefghij").map((r) => [r.id, r.ok])).toEqual([["length", true], ["mixed", false], ["name", true]]);
    expect(meets(p, "alice", "My-Alice-2026")).toBe(false);
    expect(meets(p, "alice", "x-ecila-2026A")).toBe(false);
    expect(meets(p, "alice", "Correct horse 9")).toBe(true);
  });
  it("counts kinds of characters", () => {
    expect(kinds("abc")).toBe(1);
    expect(kinds("aB1!")).toBe(4);
    expect(kinds("ÉTÉ été")).toBe(3);
  });
  it("rates the strength", () => {
    expect(strength("short")).toBe(0);
    expect(strength("abcdefgh")).toBe(1);
    expect(strength("Abcdefgh-12")).toBe(2);
    expect(strength("Correct-Horse-Battery-9")).toBe(3);
  });
});
