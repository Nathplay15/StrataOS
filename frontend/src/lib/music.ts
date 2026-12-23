// The logic of the Music app's player (pages/Music.tsx): the queue, its
// shuffled order and repeat modes, and the times shown.

export type Repeat = "off" | "all" | "one";

/** A queue: the songs, the order they play in (indexes into tracks) and
 *  the position in that order. */
export interface Queue<T> {
  tracks: T[];
  order: number[];
  pos: number;
}

export const emptyQueue = <T>(): Queue<T> => ({ tracks: [], order: [], pos: 0 });

/** Shuffles a list of indexes (Fisher-Yates); first, when set, stays first. */
export function shuffled(n: number, first: number | undefined, rnd: () => number = Math.random): number[] {
  const out = Array.from({ length: n }, (_, i) => i).filter((i) => i !== first);
  for (let i = out.length - 1; i > 0; i--) {
    const j = Math.floor(rnd() * (i + 1));
    [out[i], out[j]] = [out[j], out[i]];
  }
  return first !== undefined && first >= 0 && first < n ? [first, ...out] : out;
}

/** A queue of tracks starting at start, shuffled or in order. */
export function makeQueue<T>(tracks: T[], start: number, shuffle: boolean, rnd?: () => number): Queue<T> {
  start = Math.min(Math.max(0, start), Math.max(0, tracks.length - 1));
  if (shuffle) return { tracks, order: shuffled(tracks.length, start, rnd), pos: 0 };
  return { tracks, order: tracks.map((_, i) => i), pos: start };
}

/** The song playing (undefined for an empty queue). */
export const current = <T>(q: Queue<T>): T | undefined => q.tracks[q.order[q.pos]];

/** The position after the current one: the next song, the first again with
 *  "repeat all", -1 at the end. "Repeat one" only applies when a song ends
 *  by itself (ended=true): the Next button still moves on. */
export function nextPos(q: Queue<unknown>, repeat: Repeat, ended = false): number {
  if (!q.order.length) return -1;
  if (repeat === "one" && ended) return q.pos;
  if (q.pos + 1 < q.order.length) return q.pos + 1;
  return repeat === "off" ? -1 : 0;
}

/** The position before: the previous song (the last one with "repeat all"). */
export function prevPos(q: Queue<unknown>, repeat: Repeat): number {
  if (!q.order.length) return -1;
  if (q.pos > 0) return q.pos - 1;
  return repeat === "all" ? q.order.length - 1 : 0;
}

/** Turns shuffle on or off, keeping the current song. */
export function setShuffle<T>(q: Queue<T>, on: boolean, rnd?: () => number): Queue<T> {
  if (!q.tracks.length) return q;
  const cur = q.order[q.pos];
  if (on) return { ...q, order: shuffled(q.tracks.length, cur, rnd), pos: 0 };
  return { ...q, order: q.tracks.map((_, i) => i), pos: cur };
}

/** Adds songs after the current one ("play next") or at the end. */
export function enqueue<T>(q: Queue<T>, add: T[], next: boolean): Queue<T> {
  if (!q.tracks.length) return makeQueue(add, 0, false);
  const base = q.tracks.length;
  const idx = add.map((_, i) => base + i);
  const order = next ? [...q.order.slice(0, q.pos + 1), ...idx, ...q.order.slice(q.pos + 1)] : [...q.order, ...idx];
  return { tracks: [...q.tracks, ...add], order, pos: q.pos };
}

/** The songs from the current one on, in playing order (for the speakers). */
export const upcoming = <T>(q: Queue<T>, max: number): T[] => q.order.slice(q.pos, q.pos + max).map((i) => q.tracks[i]);

/** m:ss, or h:mm:ss for an hour or more. */
export function clock(sec: number): string {
  if (!isFinite(sec) || sec < 0) sec = 0;
  sec = Math.floor(sec);
  const h = Math.floor(sec / 3600), m = Math.floor(sec / 60) % 60, s = sec % 60;
  return (h ? `${h}:${String(m).padStart(2, "0")}` : String(m)) + ":" + String(s).padStart(2, "0");
}

/** Total length in hours and minutes: [hours, minutes]. */
export function hoursMinutes(sec: number): [number, number] {
  const m = Math.round(Math.max(0, sec) / 60);
  return [Math.floor(m / 60), m % 60];
}

/** A cast receiver finished the song: it was playing and is now idle or
 *  stopped near the end (a stop by hand far from the end is not an end). */
export function castEnded(before: { state: string; position: number; duration: number } | undefined, now: { state: string; position: number; duration: number }): boolean {
  if (!before || before.state !== "PLAYING") return false;
  if (now.state !== "IDLE" && now.state !== "STOPPED") return false;
  const d = before.duration || now.duration;
  return d <= 0 || before.position >= d - 15;
}

/** Moves an item of a list (for reordering a playlist). */
export function move<T>(list: T[], from: number, to: number): T[] {
  if (from < 0 || from >= list.length || to < 0 || to >= list.length || from === to) return list;
  const out = list.slice();
  const [x] = out.splice(from, 1);
  out.splice(to, 0, x);
  return out;
}
