// Disk serial numbers in alerts and notifications: useful to find the right
// disk in the box, noise for everything else. The parts naming them ("(S/N
// STRATA-HDD-2 (StrataVirtual HDD))", written by the server in every
// language) are taken out of the sentence and shown under "Details".
// No imports: unit tested (serials.test.ts).

/** The sentence without its serial numbers, and those as a detail ("" if none). */
export function splitSerials(text: string): { text: string; detail: string } {
  const details: string[] = [];
  let out = "";
  let i = 0;
  while (i < text.length) {
    if (text[i] === "(") {
      // The whole group, nested parentheses included.
      let depth = 0;
      let j = i;
      for (; j < text.length; j++) {
        if (text[j] === "(") depth++;
        else if (text[j] === ")" && --depth === 0) break;
      }
      const inner = text.slice(i + 1, j);
      if (j < text.length && /\bS\/N\b/.test(inner)) {
        details.push(inner.trim());
        out = out.replace(/\s+$/, "");
        i = j + 1;
        continue;
      }
    }
    out += text[i];
    i++;
  }
  return { text: out, detail: details.join(" · ") };
}
