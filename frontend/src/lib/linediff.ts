// Line diff (longest common subsequence) for the compose history.

export type DiffLine = { op: "same" | "add" | "del"; text: string; a?: number; b?: number };

/** Lines of a (old) and b (new): kept, removed (del) and added (add). */
export function lineDiff(a: string, b: string): DiffLine[] {
  const x = a === "" ? [] : a.replace(/\n$/, "").split("\n");
  const y = b === "" ? [] : b.replace(/\n$/, "").split("\n");
  // Trim the common head and tail first: the table stays small.
  let head = 0;
  while (head < x.length && head < y.length && x[head] === y[head]) head++;
  let tail = 0;
  while (tail < x.length - head && tail < y.length - head && x[x.length - 1 - tail] === y[y.length - 1 - tail]) tail++;
  const xs = x.slice(head, x.length - tail), ys = y.slice(head, y.length - tail);
  const n = xs.length, m = ys.length;
  const L: number[][] = Array.from({ length: n + 1 }, () => new Array<number>(m + 1).fill(0));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) L[i][j] = xs[i] === ys[j] ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
  const out: DiffLine[] = [];
  for (let k = 0; k < head; k++) out.push({ op: "same", text: x[k], a: k + 1, b: k + 1 });
  let i = 0, j = 0;
  while (i < n || j < m) {
    if (i < n && j < m && xs[i] === ys[j]) { out.push({ op: "same", text: xs[i], a: head + i + 1, b: head + j + 1 }); i++; j++; }
    else if (i < n && (j >= m || L[i + 1][j] >= L[i][j + 1])) { out.push({ op: "del", text: xs[i], a: head + i + 1 }); i++; }
    else { out.push({ op: "add", text: ys[j], b: head + j + 1 }); j++; }
  }
  for (let k = 0; k < tail; k++) out.push({ op: "same", text: x[x.length - tail + k], a: x.length - tail + k + 1, b: y.length - tail + k + 1 });
  return out;
}
