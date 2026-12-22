import { describe, expect, it } from "vitest";
import { lineDiff } from "./linediff";
import { parseEnv, secretName, serializeEnv } from "./envfile";

describe("lineDiff", () => {
  it("marks added and removed lines", () => {
    const d = lineDiff("a\nb\nc\n", "a\nB\nc\nd\n");
    expect(d.map((l) => l.op + ":" + l.text)).toEqual(["same:a", "del:b", "add:B", "same:c", "add:d"]);
    expect(d.find((l) => l.text === "d")?.b).toBe(4);
  });
  it("handles empty sides", () => {
    expect(lineDiff("", "x").map((l) => l.op)).toEqual(["add"]);
    expect(lineDiff("x", "").map((l) => l.op)).toEqual(["del"]);
    expect(lineDiff("same", "same").every((l) => l.op === "same")).toBe(true);
  });
});

describe("env file rows", () => {
  it("keeps comments and values with = signs", () => {
    const t = "# db\nDB_PASSWORD=a=b\n\nPORT=8080\n";
    const rows = parseEnv(t);
    expect(rows[1]).toEqual({ key: "DB_PASSWORD", value: "a=b" });
    expect(serializeEnv(rows)).toBe(t);
  });
  it("drops rows without a name and spots secrets", () => {
    expect(serializeEnv([{ key: "", value: "x" }, { key: "A", value: "1" }])).toBe("A=1\n");
    expect(secretName("API_TOKEN") && secretName("db_pass") && !secretName("PORT")).toBe(true);
  });
});
