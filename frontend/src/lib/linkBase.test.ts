import { describe, expect, it } from "vitest";
import { linkBase, reachOf, type LinkInfo } from "./linkBase";

const info: LinkInfo = { hostname: "nas", ips: ["192.0.2.10"], httpPort: "7070", httpsPort: "7443", httpHome: true };

describe("reachOf", () => {
  it("knows the addresses of a home", () => {
    for (const h of ["192.168.1.9", "10.0.0.2", "172.20.1.1", "100.101.1.2", "nas", "nas.local", "nas.lan", "localhost", "[::1]", "[fd00::1]", "nas.tail1234.ts.net"]) expect(reachOf(h), h).toBe("home");
    for (const h of ["nas.example.org", "172.32.0.1", "8.8.8.8", "[2001:db8::1]"]) expect(reachOf(h), h).toBe("internet");
  });
});

describe("linkBase", () => {
  it("prefers the NAS's public address", () => {
    expect(linkBase("http://192.168.1.9:7070", { ...info, publicUrl: "https://nas.example.org/" })).toEqual({ base: "https://nas.example.org", reach: "internet" });
  });
  it("keeps the public address being used", () => {
    expect(linkBase("https://nas.example.org", info, true)).toEqual({ base: "https://nas.example.org", reach: "internet" });
  });
  it("never gives localhost or a .local name", () => {
    expect(linkBase("http://localhost:7070", info).base).toBe("http://192.0.2.10:7070");
    expect(linkBase("https://nas.local:7443", info).base).toBe("https://192.0.2.10:7443");
  });
  it("avoids the certificate warning for a page to read", () => {
    expect(linkBase("https://192.168.1.9:7443", info, true).base).toBe("http://192.168.1.9:7070");
    expect(linkBase("https://192.168.1.9:7443", info).base).toBe("https://192.168.1.9:7443");
    expect(linkBase("https://192.168.1.9:7443", { ...info, httpHome: false }, true).base).toBe("https://192.168.1.9:7443");
  });
  it("works before the NAS has answered", () => {
    expect(linkBase("https://nas.local:7443")).toEqual({ base: "https://nas.local:7443", reach: "home" });
  });
});
