import { describe, expect, it, vi } from "vitest";
import type { Rule } from "../pages/system/firewall/types";

// i18n.ts reads the browser at import time: pin English.
vi.mock("./i18n", () => ({ tr: (s: string) => s }));

import { appSets, GUEST_SERVICES, portRows, portsAsText, portsText, serviceName, serviceRules, withRules } from "./ports";

describe("ports of the services", () => {
  it("makes one allow rule per protocol", () => {
    const r = serviceRules("DLNA", [{ proto: "tcp", ports: "8200" }, { proto: "udp", ports: "1900" }], "lan");
    expect(r).toEqual([
      { dir: "in", action: "accept", proto: "tcp", ports: "8200", source: "lan", comment: "DLNA" },
      { dir: "in", action: "accept", proto: "udp", ports: "1900", source: "lan", comment: "DLNA" },
    ]);
    expect(serviceRules("RDP", [{ proto: "tcp", ports: "3389" }, { proto: "udp", ports: "3389" }], "")).toHaveLength(1);
  });

  it("only ever allows, and names every guest service", () => {
    for (const s of GUEST_SERVICES) {
      expect(serviceName(s.id)).not.toBe(s.id);
      expect(serviceRules(s.id, s.ports, "lan").every((r) => r.action === "accept" && r.dir === "in")).toBe(true);
    }
  });

  it("adds above a closing refuse-all rule, without touching or repeating the others", () => {
    const lan: Rule = { dir: "in", action: "accept", source: "lan" };
    const end: Rule = { dir: "in", action: "drop" };
    const partial: Rule = { dir: "in", action: "drop", source: "192.0.2.9" };
    const ssh = serviceRules("SSH", [{ proto: "tcp", ports: "22" }], "lan");
    expect(withRules([lan, end], ssh)).toEqual([lan, ...ssh, end]);
    expect(withRules([lan, partial], ssh)).toEqual([lan, partial, ...ssh]);
    expect(withRules([...ssh, end], ssh)).toEqual([...ssh, end]);
    expect(withRules([{ ...ssh[0], disabled: true }], ssh)).toHaveLength(2);
  });

  it("groups the ports of an app", () => {
    const a = { name: "x", ports: [{ host: 9000, container: 80, proto: "tcp" as const }, { host: 8443, container: 443, proto: "tcp" as const }, { host: 53, proto: "udp" as const }] };
    expect(appSets(a)).toEqual([{ proto: "tcp", ports: "8443,9000" }, { proto: "udp", ports: "53" }]);
    expect(appSets(a, true)[0].ports).toBe("80,443");
    expect(portsText(appSets(a))).toBe("TCP 8443, 9000 · UDP 53");
  });

  it("lists what runs, one line per protocol", () => {
    const rows = portRows({
      services: [{ id: "dlna", on: true, ports: [{ proto: "tcp", ports: "8200" }, { proto: "udp", ports: "1900" }] }, { id: "nfs", on: false, ports: [{ proto: "tcp", ports: "111,2049" }] }],
      apps: [{ name: "wiki", ports: [{ host: 8080, container: 80, proto: "tcp", in: "wiki-1" }] }],
      others: [{ name: "", ports: [{ host: 9999, proto: "udp" }] }],
    });
    expect(rows.map((r) => [r.ports, r.proto, !!r.app])).toEqual([["8200", "TCP", false], ["1900", "UDP", false], ["8080", "TCP", true], ["9999", "UDP", false]]);
    expect(portsAsText(rows).split("\n")).toHaveLength(4);
    expect(portsAsText(rows)).toContain("?\t9999\tUDP");
  });
});
