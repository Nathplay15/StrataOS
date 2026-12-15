import { describe, expect, it } from "vitest";
import { httpInterfaceUrl, httpsInterfaceUrl, normalizeWebHttp, recommendedHttpsUrl, webHttpModes } from "./webAccess";

describe("the plain-HTTP choice", () => {
  it("defaults to the local network, as the server does", () => {
    expect(normalizeWebHttp(undefined)).toBe("local");
    expect(normalizeWebHttp(null)).toBe("local");
    expect(normalizeWebHttp("")).toBe("local");
    expect(normalizeWebHttp("local")).toBe("local");
  });
  it("keeps the administrator's explicit choices", () => {
    expect(normalizeWebHttp("https")).toBe("https");
    expect(normalizeWebHttp("any")).toBe("any");
  });
  it("an unknown stored value falls back to local, never to HTTPS-only", () => {
    expect(normalizeWebHttp("sometimes")).toBe("local");
    expect(normalizeWebHttp("HTTPS")).toBe("local");
  });
  it("plain HTTP stays one of the offered choices", () => {
    expect(webHttpModes).toContain("local");
    expect(webHttpModes).toContain("any");
    expect(webHttpModes[0]).toBe("local");
  });
});

describe("interface addresses", () => {
  it("builds the HTTPS and HTTP addresses of a name or an IPv4", () => {
    expect(httpsInterfaceUrl("strataos.local")).toBe("https://strataos.local:7443");
    expect(httpInterfaceUrl("192.168.1.20")).toBe("http://192.168.1.20:7070");
  });
  it("brackets IPv6, bare or already bracketed", () => {
    expect(httpsInterfaceUrl("fe80::1")).toBe("https://[fe80::1]:7443");
    expect(httpsInterfaceUrl("[fe80::1]")).toBe("https://[fe80::1]:7443");
  });
  it("no host, no address", () => {
    expect(httpsInterfaceUrl("")).toBeNull();
    expect(httpInterfaceUrl("  ")).toBeNull();
  });
});

describe("the HTTPS recommendation", () => {
  it("recommends HTTPS to someone who arrived over plain HTTP", () => {
    expect(recommendedHttpsUrl("http:", "strataos.local")).toBe("https://strataos.local:7443");
    expect(recommendedHttpsUrl("http:", "192.168.1.20")).toBe("https://192.168.1.20:7443");
  });
  it("says nothing when already on HTTPS", () => {
    expect(recommendedHttpsUrl("https:", "strataos.local")).toBeNull();
  });
  it("says nothing on the NAS's own loopback console", () => {
    expect(recommendedHttpsUrl("http:", "localhost")).toBeNull();
    expect(recommendedHttpsUrl("http:", "127.0.0.1")).toBeNull();
    expect(recommendedHttpsUrl("http:", "[::1]")).toBeNull();
  });
  it("says nothing without a host name", () => {
    expect(recommendedHttpsUrl("http:", "")).toBeNull();
  });
});
