import { describe, expect, it } from "vitest";
import { avatarInitial } from "./avatar";

describe("avatarInitial", () => {
  it("takes the full name first", () => expect(avatarInitial({ fullName: "Test Admin", username: "admin" })).toBe("T"));
  it("falls back to the user name", () => {
    expect(avatarInitial({ fullName: "", username: "admin" })).toBe("A");
    expect(avatarInitial({ fullName: "   ", username: "bob" })).toBe("B");
    expect(avatarInitial({ username: "carol" })).toBe("C");
  });
  it("keeps a letter outside the basic plane whole", () => expect(avatarInitial({ fullName: "𝒜lice", username: "a" })).toBe("𝒜"));
});
