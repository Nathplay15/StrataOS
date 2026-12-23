import { describe, expect, it } from "vitest";
import { castEnded, clock, current, enqueue, hoursMinutes, makeQueue, move, nextPos, prevPos, setShuffle, shuffled, upcoming } from "./music";

// A fixed sequence of "random" numbers.
const seq = (...v: number[]) => { let i = 0; return () => v[i++ % v.length]; };

describe("queue", () => {
  const tracks = ["a", "b", "c", "d"];
  it("plays in order from the song chosen", () => {
    const q = makeQueue(tracks, 2, false);
    expect(current(q)).toBe("c");
    expect(nextPos(q, "off")).toBe(3);
    expect(nextPos({ ...q, pos: 3 }, "off")).toBe(-1);
    expect(nextPos({ ...q, pos: 3 }, "all")).toBe(0);
    expect(nextPos(q, "one", true)).toBe(2);
    expect(nextPos(q, "one", false)).toBe(3);
    expect(prevPos({ ...q, pos: 0 }, "off")).toBe(0);
    expect(prevPos({ ...q, pos: 0 }, "all")).toBe(3);
    expect(upcoming(q, 5)).toEqual(["c", "d"]);
  });
  it("shuffles with the chosen song first and every song once", () => {
    const q = makeQueue(tracks, 1, true, seq(0.9, 0.1, 0.5));
    expect(current(q)).toBe("b");
    expect([...q.order].sort()).toEqual([0, 1, 2, 3]);
    const back = setShuffle(q, false);
    expect(current(back)).toBe("b");
    expect(back.order).toEqual([0, 1, 2, 3]);
    expect(shuffled(0, undefined)).toEqual([]);
  });
  it("adds songs next or at the end", () => {
    const q = makeQueue(tracks, 1, false);
    const n = enqueue(q, ["x", "y"], true);
    expect(upcoming(n, 10)).toEqual(["b", "x", "y", "c", "d"]);
    const e = enqueue(q, ["x"], false);
    expect(upcoming(e, 10)).toEqual(["b", "c", "d", "x"]);
    expect(current(enqueue(makeQueue([], 0, false), ["z"], true))).toBe("z");
  });
  it("handles an empty queue", () => {
    const q = makeQueue([], 0, true);
    expect(current(q)).toBeUndefined();
    expect(nextPos(q, "all")).toBe(-1);
  });
});

describe("times", () => {
  it("formats durations", () => {
    expect(clock(0)).toBe("0:00");
    expect(clock(65.7)).toBe("1:05");
    expect(clock(3725)).toBe("1:02:05");
    expect(clock(NaN)).toBe("0:00");
    expect(hoursMinutes(3725)).toEqual([1, 2]);
  });
});

describe("cast end", () => {
  it("sees the end of a song, not a stop by hand", () => {
    const playing = { state: "PLAYING", position: 200, duration: 205 };
    expect(castEnded(playing, { state: "IDLE", position: 0, duration: 0 })).toBe(true);
    expect(castEnded({ ...playing, position: 20 }, { state: "IDLE", position: 0, duration: 0 })).toBe(false);
    expect(castEnded(undefined, { state: "IDLE", position: 0, duration: 0 })).toBe(false);
    expect(castEnded(playing, { state: "PAUSED", position: 200, duration: 205 })).toBe(false);
  });
});

describe("move", () => {
  it("reorders", () => {
    expect(move(["a", "b", "c"], 0, 2)).toEqual(["b", "c", "a"]);
    expect(move(["a", "b"], 0, 5)).toEqual(["a", "b"]);
  });
});
