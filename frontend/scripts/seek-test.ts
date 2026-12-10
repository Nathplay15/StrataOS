// Unit test of the video seeking: node --experimental-strip-types frontend/scripts/seek-test.ts
import { seekKey, seekPlan } from "../src/lib/seek.ts";
const eq = (a: unknown, b: unknown, m: string) => { if (JSON.stringify(a) !== JSON.stringify(b)) { console.error("FAIL", m, JSON.stringify(a)); process.exitCode = 1; } };
// A converted stream started at 600 s, 40 s received, film of 2 h.
eq(seekPlan(620, 600, 40, 7200), { restart: false, at: 20 }, "inside what was received: move in it");
eq(seekPlan(3600, 600, 40, 7200), { restart: true, at: 3600 }, "further: restart the stream there");
eq(seekPlan(300, 600, 40, 7200), { restart: true, at: 300 }, "before the start of the stream: restart");
eq(seekPlan(9999, 0, 10, 7200), { restart: true, at: 7199 }, "past the end: the last second");
eq(seekPlan(-30, 0, 10, 7200), { restart: false, at: 0 }, "before the beginning: the beginning");
eq(seekPlan(1234.7, 0, 0, 0), { restart: true, at: 1234 }, "unknown length: whole seconds");
eq([seekKey({ key: "ArrowLeft" }), seekKey({ key: "ArrowRight" }), seekKey({ key: "ArrowRight", shiftKey: true }), seekKey({ key: "PageDown" }), seekKey({ key: "a" })], [-10, 10, 60, -60, 0], "keys");
if (!process.exitCode) console.log("seek: ok");
