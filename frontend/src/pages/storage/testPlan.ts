// The schedule of a disk test plan (0.24): on chosen days of the week, or
// on one day of the month, at a time. Written as the cron expression of the
// scheduled task of type "smart" it is (Control Panel › Scheduled tasks).

export type TestFreq =
  | { kind: "weekly"; days: number[]; hour: number; minute: number }
  | { kind: "monthly"; day: number; hour: number; minute: number }
  | { kind: "custom"; cron: string };

const num = (s: string) => /^\d+$/.test(s);

/** Reads a cron expression; anything else than the two forms is "custom". */
export function freqOf(cron: string): TestFreq {
  const f = cron.trim().split(/\s+/);
  const custom: TestFreq = { kind: "custom", cron };
  if (f.length !== 5) return custom;
  const [mi, h, dom, mon, dow] = f;
  if (!num(mi) || !num(h) || mon !== "*" || +mi > 59 || +h > 23) return custom;
  if (dom === "*" && dow === "*") return { kind: "weekly", days: [0, 1, 2, 3, 4, 5, 6], hour: +h, minute: +mi };
  if (dom === "*") {
    const days: number[] = [];
    for (const part of dow.split(",")) {
      const r = part.match(/^(\d)(?:-(\d))?$/);
      if (!r) return custom;
      const a = +r[1], b = r[2] === undefined ? a : +r[2];
      if (a > 7 || b > 7 || a > b) return custom;
      for (let d = a; d <= b; d++) if (!days.includes(d % 7)) days.push(d % 7);
    }
    return { kind: "weekly", days: days.sort((x, y) => x - y), hour: +h, minute: +mi };
  }
  if (num(dom) && dow === "*" && +dom >= 1 && +dom <= 31) return { kind: "monthly", day: +dom, hour: +h, minute: +mi };
  return custom;
}

/** Writes the cron expression; "" when the plan is not complete (no day). */
export function cronOf(f: TestFreq): string {
  switch (f.kind) {
    case "weekly":
      if (!f.days.length) return "";
      return `${f.minute} ${f.hour} * * ${f.days.length === 7 ? "*" : [...f.days].sort((a, b) => a - b).join(",")}`;
    case "monthly":
      return `${f.minute} ${f.hour} ${f.day} * *`;
    default:
      return f.cron;
  }
}

/** The quick and extended test plans named by kind, for new plans. */
export const defaultFreq = (kind: "short" | "long"): TestFreq =>
  kind === "short" ? { kind: "weekly", days: [0], hour: 4, minute: 0 } : { kind: "monthly", day: 22, hour: 5, minute: 0 };
