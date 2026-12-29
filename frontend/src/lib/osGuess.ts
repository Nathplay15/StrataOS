// The system of the visitor, from the browser's user agent: the "How to use
// it" blocks show its steps first. Pure: unit tested in osGuess.test.ts.

export type Os = "windows" | "mac" | "linux" | "phone";

export function guessOs(ua: string): Os {
  const u = ua.toLowerCase();
  if (/iphone|ipad|ipod|android|mobile/.test(u)) return "phone";
  if (u.includes("windows")) return "windows";
  if (u.includes("mac os") || u.includes("macintosh")) return "mac";
  if (u.includes("linux") || u.includes("x11") || u.includes("cros")) return "linux";
  return "windows";
}
