import { describe, expect, it, vi } from "vitest";

vi.mock("./i18n", () => ({ lang: "en", locale: "en-GB", tr: (s: string) => s }));

const { allocate, parseAmount, parseRate, preview, toBase, toCSV } = await import("./kitty");
type Group = import("./kitty").KittyGroup;

describe("parseAmount", () => {
  it("reads amounts written either way", () => {
    expect(parseAmount("12")).toBe(1200);
    expect(parseAmount("12,5")).toBe(1250);
    expect(parseAmount("12.50")).toBe(1250);
    expect(parseAmount("1 234,56")).toBe(123456);
    expect(parseAmount("1.234,56")).toBe(123456);
    expect(parseAmount("1,234.56")).toBe(123456);
    expect(parseAmount("1,234")).toBe(123400);
    expect(parseAmount("0,99 €")).toBe(99);
    expect(parseAmount("12,")).toBe(1200);
  });
  it("refuses what is not an amount above 0", () => {
    for (const s of ["", "abc", "0", "-5", "1,2,3,4", "0,125", "12.345.6"]) expect(parseAmount(s)).toBeNull();
  });
});

describe("parseRate", () => {
  it("reads a rate", () => {
    expect(parseRate("0,92")).toBe(0.92);
    expect(parseRate("1.08")).toBe(1.08);
    expect(parseRate("0")).toBeNull();
    expect(parseRate("x")).toBeNull();
  });
});

describe("allocate", () => {
  it("splits to the cent, like the server", () => {
    expect(allocate(1000, [1, 1, 1])).toEqual([334, 333, 333]);
    expect(allocate(100, [1, 2])).toEqual([33, 67]);
    expect(allocate(1, [1, 1])).toEqual([1, 0]);
    expect(allocate(500, [0, 1])).toEqual([0, 500]);
    expect(allocate(0, [1])).toEqual([0]);
    for (let t = 1; t < 400; t += 7) {
      const parts = allocate(t, [3, 5, 1, 2]);
      expect(parts.reduce((a, b) => a + b, 0)).toBe(t);
    }
  });
  it("previews each split mode", () => {
    const p = [{ member: "a", value: 2 }, { member: "b", value: 1 }];
    expect(preview(900, "equal", p)).toEqual([450, 450]);
    expect(preview(900, "shares", p)).toEqual([600, 300]);
    expect(preview(900, "amounts", [{ member: "a", value: 400 }, { member: "b", value: 500 }])).toEqual([400, 500]);
  });
  it("converts with the group's rate", () => {
    const g = { currency: "EUR", rates: { USD: 0.9 } };
    expect(toBase(1000, "USD", g)).toBe(900);
    expect(toBase(1000, "EUR", g)).toBe(1000);
  });
});

describe("toCSV", () => {
  const g: Group = {
    id: "x", name: "Trip", currency: "EUR", owner: "alice", mine: true, canEdit: true, closed: false, shared: false, names: [], count: 2, total: 3900,
    me: "m1", myBalance: 0, updated: "", rates: { USD: 0.9 }, share: { users: [], groups: [] },
    members: [{ id: "m1", name: "Alice" }, { id: "m2", name: "=Bob" }],
    expenses: [
      { id: "e4", kind: "transfer", title: "", date: "2026-07-03", paidBy: "m2", amount: 1000, currency: "EUR", split: "equal", for: [{ member: "m1" }],
        created: "3", by: "", updated: "", updatedBy: "", base: 1000, shares: [{ member: "m1", value: 1000 }] },
      { id: "e3", kind: "expense", title: "Boat; \"big\"", date: "2026-07-01", paidBy: "m1", amount: 1000, currency: "USD", split: "equal", for: [{ member: "m1" }, { member: "m2" }],
        created: "1", by: "", updated: "", updatedBy: "", base: 900, shares: [{ member: "m1", value: 450 }, { member: "m2", value: 450 }] },
      { id: "e5", kind: "expense", title: "Food", date: "2026-07-02", paidBy: "m2", amount: 3000, currency: "EUR", split: "equal", for: [{ member: "m2" }],
        created: "2", by: "", updated: "", updatedBy: "", base: 3000, shares: [{ member: "m2", value: 3000 }] },
    ],
    balances: [{ member: "m1", paid: 900, owed: 1450, balance: -550, spent: 450 }, { member: "m2", paid: 4000, owed: 3450, balance: 550, spent: 3450 }],
    settle: [],
  };
  const L = { date: "Date", description: "Description", kind: "Kind", expense: "Expense", repayment: "Repayment", paidBy: "Paid by", amount: "Amount",
    currency: "Currency", rate: "Rate", inMain: "In", note: "Note", balance: "Balance", paid: "Paid", share: "Share" };
  it("writes the expenses by date, the shares and the balances", () => {
    const lines = toCSV(g, L, "en-GB").replace(/^﻿/, "").trim().split("\r\n");
    expect(lines[0]).toBe("Date,Description,Kind,Paid by,Amount,Currency,Rate,In (EUR),Alice,'=Bob,Note");
    expect(lines[1]).toBe('2026-07-01,"Boat; ""big""",Expense,Alice,10.00,USD,0.9,9.00,4.50,4.50,');
    expect(lines[2]).toBe("2026-07-02,Food,Expense,'=Bob,30.00,EUR,1,30.00,,30.00,");
    expect(lines[3]).toBe("2026-07-03,'=Bob → Alice,Repayment,'=Bob,10.00,EUR,1,10.00,10.00,,");
    expect(lines[lines.length - 1]).toBe(",Balance,,,,,,,-5.50,5.50,");
  });
  it("uses ; and decimal commas in French", () => {
    const csv = toCSV(g, L, "fr-FR");
    expect(csv).toContain(";Balance;;;;;;;-5,50;5,50;");
    expect(csv).toContain("2026-07-01;\"Boat; \"\"big\"\"\";Expense;Alice;10,00;USD;0,9;9,00;4,50;4,50;");
  });
});
