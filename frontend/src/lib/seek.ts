// Seeking in the video players (components/media/SeekVideo.tsx), kept apart
// for its test: node --experimental-strip-types frontend/scripts/seek-test.ts

/** The seconds a key moves (0: not a seeking key). */
export function seekKey(e: { key: string; shiftKey?: boolean }): number {
  switch (e.key) {
    case "ArrowLeft": return e.shiftKey ? -60 : -10;
    case "ArrowRight": return e.shiftKey ? 60 : 10;
    case "PageUp": return 60;
    case "PageDown": return -60;
  }
  return 0;
}

/** Where a seek lands in a converted stream: inside what was received (move
 * in it), or elsewhere (restart the stream there). */
export function seekPlan(target: number, offset: number, buffered: number, duration: number): { restart: boolean; at: number } {
  const t = Math.max(0, duration > 0 ? Math.min(duration - 1, target) : target);
  if (t >= offset && t - offset <= buffered) return { restart: false, at: t - offset };
  return { restart: true, at: Math.floor(t) };
}

