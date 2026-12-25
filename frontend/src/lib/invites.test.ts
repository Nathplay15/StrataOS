import { describe, expect, it } from "vitest";
import { inviteToken, inviteURL, loginFrom } from "./invites";

const tok = "A".repeat(40) + "_b-";

describe("invitation links", () => {
  it("builds and reads the address", () => {
    expect(inviteURL("https://nas.example.org/", tok)).toBe("https://nas.example.org/invite/" + tok);
    expect(inviteToken("/invite/" + tok)).toBe(tok);
    expect(inviteToken("/invite/" + tok + "/")).toBe(tok);
  });
  it("refuses anything else", () => {
    expect(inviteToken("/invite/short")).toBe("");
    expect(inviteToken("/invite/" + tok + "x")).toBe("");
    expect(inviteToken("/invite/../api/" + tok)).toBe("");
    expect(inviteToken("/g/" + tok)).toBe("");
  });
  it("proposes a login name", () => {
    expect(loginFrom("Élodie Martin")).toBe("elodie");
    expect(loginFrom("  ")).toBe("");
    expect(loginFrom("2Pac")).toBe("pac");
  });
});
