// A .env file as rows (stack editor): variables to edit one by one, with
// the values of secret-looking names masked; comments and blank lines kept.

export type EnvRow = { key: string; value: string; raw?: undefined } | { raw: string; key?: undefined; value?: undefined };

/** Names whose value is a secret (passwords, tokens, keys). */
export const secretName = (k: string) => /pass|secret|token|key|pwd/i.test(k);

export function parseEnv(text: string): EnvRow[] {
  if (!text) return [];
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  if (lines[lines.length - 1] === "") lines.pop();
  return lines.map((l) => {
    const t = l.trim();
    const i = l.indexOf("=");
    if (t === "" || t.startsWith("#") || i <= 0) return { raw: l };
    return { key: l.slice(0, i).trim(), value: l.slice(i + 1) };
  });
}

export function serializeEnv(rows: EnvRow[]): string {
  const out = rows.filter((r) => r.raw !== undefined || r.key).map((r) => (r.raw !== undefined ? r.raw : `${r.key}=${r.value}`));
  return out.length ? out.join("\n") + "\n" : "";
}
