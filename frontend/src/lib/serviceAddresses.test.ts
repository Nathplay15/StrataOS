import { describe, expect, it } from "vitest";
import { addressList, addressesFor, homeAddresses, nasNames } from "./serviceAddresses";

const info = { hostname: "maison", ips: ["192.0.2.10", "192.0.2.11"], httpPort: "7070", httpsPort: "7443" };
const labels = { name: "Name", local: "Local", ip: "IP" };

describe("service addresses", () => {
  it("names the NAS by name, .local name and first IP", () => {
    expect(nasNames(info)).toEqual({ host: "maison", local: "maison.local", ip: "192.0.2.10" });
    expect(nasNames({ hostname: " ", ips: [] })).toEqual({ host: "strataos", local: "strataos.local", ip: "" });
  });

  it("builds SMB addresses for the server and for one folder", () => {
    expect(addressesFor("smb", info)).toEqual({ name: "\\\\maison", local: "smb://maison.local", ip: "smb://192.0.2.10" });
    expect(addressesFor("smb", info, { path: "Photos de famille" })).toEqual({
      name: "\\\\maison\\Photos de famille", local: "smb://maison.local/Photos%20de%20famille", ip: "smb://192.0.2.10/Photos%20de%20famille",
    });
  });

  it("builds NFS, WebDAV, FTP, SFTP and web addresses with their ports", () => {
    expect(addressesFor("nfs", info, { path: "/srv/strata/Media" }).local).toBe("maison.local:/srv/strata/Media");
    expect(addressesFor("webdav", info).ip).toBe("https://192.0.2.10:7443/dav/");
    expect(addressesFor("webdav", { ...info, httpsPort: "443" }).local).toBe("https://maison.local/dav/");
    expect(addressesFor("caldav", info).local).toBe("https://maison.local:7443/caldav/");
    expect(addressesFor("carddav", info).local).toBe("https://maison.local:7443/carddav/");
    expect(addressesFor("ftp", info).local).toBe("ftp://maison.local");
    expect(addressesFor("sftp", info, { port: 2222 }).local).toBe("sftp://maison.local:2222");
    expect(addressesFor("sftp", info).ip).toBe("sftp://192.0.2.10");
    expect(addressesFor("web", info).local).toBe("http://maison.local:7070");
    expect(addressesFor("web", { hostname: "nas", ips: [] }).local).toBe("http://nas.local:7070");
  });

  it("puts IPv6 addresses in brackets in URLs", () => {
    expect(addressesFor("web", { hostname: "nas", ips: ["2001:db8::5"] }).ip).toBe("http://[2001:db8::5]:7070");
  });

  it("lists addresses without empty ones or duplicates", () => {
    expect(addressList({ name: "a", local: "b", ip: "" }, labels)).toEqual([{ label: "Name", value: "a" }, { label: "Local", value: "b" }]);
    expect(addressList({ name: "x", local: "x", ip: "y" }, labels)).toEqual([{ label: "Name", value: "x" }, { label: "IP", value: "y" }]);
    expect(addressList({ name: "x", local: "l", ip: "y" }, { local: "Local", ip: "IP" })).toEqual([{ label: "Local", value: "l" }, { label: "IP", value: "y" }]);
  });

  it("gives the .local name and every IP address for the home network", () => {
    expect(homeAddresses(info)).toEqual({ name: "http://maison.local:7070", ips: ["http://192.0.2.10:7070", "http://192.0.2.11:7070"] });
    expect(homeAddresses({ hostname: "nas", ips: [], httpPort: "80" })).toEqual({ name: "http://nas.local", ips: [] });
  });
});
