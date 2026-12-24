import { describe, expect, it } from "vitest";
import { generatePassword, importTemplate, parseUserCSV, splitCSV } from "./userImport";

describe("splitCSV", () => {
  it("guesses the separator and reads quoted cells", () => {
    expect(splitCSV('a;b;"c;d"\n1;2;3').map((r) => r.cells)).toEqual([["a", "b", "c;d"], ["1", "2", "3"]]);
    expect(splitCSV('a,"say ""hi""",c').map((r) => r.cells)).toEqual([["a", 'say "hi"', "c"]]);
    expect(splitCSV("a\tb").map((r) => r.cells)).toEqual([["a", "b"]]);
  });
  it("keeps line numbers and drops empty lines, CRLF and BOM included", () => {
    expect(splitCSV("﻿a,b\r\n\r\nc,d\r\n").map((r) => [r.line, r.cells[0]])).toEqual([[1, "a"], [3, "c"]]);
  });
  it("a quoted cell may span lines", () => {
    const r = splitCSV('a,"x\ny"\nb,z');
    expect(r.map((x) => x.cells)).toEqual([["a", "x\ny"], ["b", "z"]]);
    expect(r[1].line).toBe(3);
  });
});

describe("parseUserCSV", () => {
  it("reads the template", () => {
    const [r] = parseUserCSV(importTemplate(), [], ["family", "photos"]);
    expect(r).toMatchObject({ line: 2, username: "marie", password: "Change-Me-2026", fullName: "Marie Dupont", email: "marie@example.org", role: "user", groups: ["family", "photos"], problems: [] });
  });
  it("follows a header in another order and language", () => {
    const [r] = parseUserCSV("Mot de passe;Identifiant;Rôle\nSecret-Pass-1;jules;Administrateur", [], []);
    expect(r).toMatchObject({ username: "jules", password: "Secret-Pass-1", role: "admin", groups: [] });
  });
  it("without a header, uses the template order", () => {
    const [r] = parseUserCSV("paul,Paul-Pass-2026,Paul,,admin", [], []);
    expect(r).toMatchObject({ username: "paul", fullName: "Paul", role: "admin" });
  });
  it("tells what is wrong in each row", () => {
    const rows = parseUserCSV("username,password,groups\nAlice,short,\nbob,Bob-Pass-2026,ghost\nbob,Bob-Pass-2026,\nadmin,Admin-Pass-1,", ["admin"], ["family"]);
    expect(rows.map((r) => r.problems)).toEqual([["login", "password"], ["duplicate", "group"], ["duplicate"], ["exists"]]);
    expect(rows[1].unknownGroups).toEqual(["ghost"]);
  });
});

describe("generatePassword", () => {
  it("makes four groups of four readable characters", () => {
    const p = generatePassword();
    expect(p).toMatch(/^[a-zA-Z2-9]{4}(-[a-zA-Z2-9]{4}){3}$/);
    expect(p).not.toMatch(/[01lIO]/);
  });
  it("uses the random source given", () => {
    expect(generatePassword(() => 0)).toBe("aaaa-aaaa-aaaa-aaaa");
  });
});
