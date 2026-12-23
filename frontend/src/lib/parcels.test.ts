import { describe, expect, it, vi } from "vitest";

vi.mock("./i18n", () => ({ tr: (s: string) => s }));
import { groups, lastEvent, needsYou, normalize, parcelName, spaced, step, statusTone, STATUSES, timeline, validNumber, type ParcelEvent } from "./parcels";

const ev = (time: string, status: ParcelEvent["status"]): ParcelEvent => ({ time, label: status, status });

describe("parcels", () => {
  it("normalizes pasted numbers like the server", () => {
    expect(normalize(" xs 1234-5678.5fr ")).toBe("XS123456785FR");
    expect(validNumber("6A 1234 5678 901")).toBe(true);
    expect(validNumber("<b>")).toBe(false);
    expect(validNumber("12345")).toBe(false);
  });

  it("orders the delivery steps", () => {
    expect(step("unknown")).toBeLessThan(step("transit"));
    expect(step("out")).toBe(step("pickup"));
    expect(step("delivered")).toBe(4);
    expect(step("problem")).toBe(-1);
    for (const s of STATUSES) expect(statusTone(s)).toBeTruthy();
    expect(statusTone("delivered")).toBe("ok");
    expect(statusTone("problem")).toBe("danger");
  });

  it("finds the last news and sorts the timeline", () => {
    const p = { events: [ev("2026-12-02T10:00:00Z", "out"), ev("2026-12-01T10:00:00Z", "transit"), ev("2026-12-02T12:00:00Z", "delivered")] };
    expect(lastEvent(p)?.status).toBe("delivered");
    expect(timeline(p).map((e) => e.status)).toEqual(["delivered", "out", "transit"]);
    expect(lastEvent({ events: [] })).toBeUndefined();
  });

  it("groups the list", () => {
    const list = [{ status: "transit" as const }, { status: "delivered" as const }, { status: "pickup" as const }, { status: "returned" as const }];
    const g = groups(list);
    expect(g.active.length).toBe(2);
    expect(g.done.length).toBe(2);
    expect(needsYou(list)).toEqual([{ status: "pickup" }]);
  });

  it("names and spaces", () => {
    expect(parcelName({ label: "", number: "6A12345678901" })).toBe("6A12345678901");
    expect(parcelName({ label: "Shoes", number: "X" })).toBe("Shoes");
    expect(spaced("6A12345678901")).toBe("6A12 3456 7890 1");
  });
});
