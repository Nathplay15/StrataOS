import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { extract, helpSlug, parseGuide, plain, searchHelp } from "./helpSearch";

const md = `# Guide

Intro text.

## 6. Access your files

Open **Files** from the menu. See [the FAQ](FAQ.md).

![A picture](screenshots/files.png)

### Locking files and shared labels

- A *lock* keeps others from writing.
- Labels have colours.

## 9. Back up

Backups to a USB disk or the cloud. Les sauvegardes réussies.
`;

describe("help search", () => {
  it("cuts the guide at its headings, with anchors, chapters and plain text", () => {
    const s = parseGuide(md);
    expect(s.map((x) => x.title)).toEqual(["6. Access your files", "Locking files and shared labels", "9. Back up"]);
    expect(s[0].anchor).toBe("help-6-access-your-files");
    expect(s[1].chapter).toBe("6. Access your files");
    expect(s[0].text).toBe("Open Files from the menu. See the FAQ.");
    expect(s[1].text).toBe("A lock keeps others from writing. Labels have colours.");
  });

  it("finds sections holding every word, titles first, whatever the accents", () => {
    const s = parseGuide(md);
    expect(searchHelp(s, "files").map((h) => h.section.title)).toEqual(["6. Access your files", "Locking files and shared labels"]);
    expect(searchHelp(s, "lock colours").map((h) => h.section.title)).toEqual(["Locking files and shared labels"]);
    expect(searchHelp(s, "reussies")[0].section.title).toBe("9. Back up");
    expect(searchHelp(s, "files nowhere")).toEqual([]);
    expect(searchHelp(s, "a")).toEqual([]);
  });

  it("gives an extract around the first word found", () => {
    const long = "word ".repeat(60) + "target here " + "more ".repeat(60);
    const e = extract(long, ["target"], 80);
    expect(e).toContain("target");
    expect(e.startsWith("…")).toBe(true);
    expect(e.endsWith("…")).toBe(true);
    expect(extract("short text", ["x"])).toBe("short text");
  });

  it("keeps plain text of markdown and the anchors of Help", () => {
    expect(plain("- **Bold** and `code` and [link](x)")).toBe("Bold and code and link");
    expect(helpSlug("Coming from another NAS (Synology, QNAP…)")).toBe("help-coming-from-another-nas-synology-qnap");
    expect(helpSlug("Réglages")).toBe("help-reglages");
  });

  it("uses the same heading ids as Help", () => {
    const rule = `"help-" + s.toLowerCase().normalize("NFD").replace(/[\\u0300-\\u036f]/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "")`;
    expect(readFileSync(new URL("../pages/Help.tsx", import.meta.url), "utf8")).toContain(rule);
    expect(readFileSync(new URL("./helpSearch.ts", import.meta.url), "utf8")).toContain(rule);
  });

  it("reads the real guides in both languages", () => {
    for (const f of ["../../../docs/GUIDE.md", "../../../docs/GUIDE.fr.md"]) {
      const s = parseGuide(readFileSync(new URL(f, import.meta.url), "utf8"));
      expect(s.length).toBeGreaterThan(50);
      expect(s.every((x) => x.anchor.startsWith("help-") && x.title)).toBe(true);
    }
  });
});
