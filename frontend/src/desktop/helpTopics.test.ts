import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import { HELP_TOPICS, helpAnchor, helpSlug } from "./helpTopics";

vi.mock("../lib/i18n", () => ({ tr: (s: string) => s }));
const { APPS } = await import("./apps");

const read = (p: string) => readFileSync(new URL(p, import.meta.url), "utf8");
const guides = { en: read("../../../docs/GUIDE.md"), fr: read("../../../docs/GUIDE.fr.md") };

/** The "### " headings of each "## N." chapter of a guide. */
function chapters(src: string) {
  const out = new Map<number, string[]>();
  let cur = 0;
  for (const line of src.split("\n")) {
    const ch = /^## (\d+)\./.exec(line);
    if (ch) { cur = Number(ch[1]); out.set(cur, []); continue; }
    if (line.startsWith("### ") && cur) out.get(cur)!.push(line.slice(4).trim());
  }
  return out;
}

describe("help topics of the windows", () => {
  it("points at chapters and headings that exist in both guides", () => {
    const en = chapters(guides.en), fr = chapters(guides.fr);
    for (const [key, t] of Object.entries(HELP_TOPICS)) {
      expect(en.has(t.chapter), `${key}: chapter ${t.chapter} (en)`).toBe(true);
      expect(fr.has(t.chapter), `${key}: chapter ${t.chapter} (fr)`).toBe(true);
      if (t.heading) {
        expect(en.get(t.chapter), `${key} (en)`).toContain(t.heading[0]);
        expect(fr.get(t.chapter), `${key} (fr)`).toContain(t.heading[1]);
      }
    }
  });

  it("names only apps and sections of the registry", () => {
    for (const key of Object.keys(HELP_TOPICS)) {
      const [app, section] = key.split("/");
      const def = APPS.find((a) => a.id === app);
      expect(def, key).toBeTruthy();
      if (section) expect(def!.sections?.map((s) => s.id), key).toContain(section);
    }
  });

  it("builds the anchors Help scrolls to", () => {
    expect(helpAnchor("files", undefined, "en")).toBe("section-6");
    expect(helpAnchor("storage", "disks", "en")).toBe("help-replacing-a-disk");
    expect(helpAnchor("storage", "disks", "fr")).toBe("help-remplacer-un-disque");
    expect(helpAnchor("storage", "volumes", "de")).toBe("section-3");
    expect(helpAnchor("pets", undefined, "fr")).toBe("help-animaux");
    expect(helpAnchor("help", undefined, "en")).toBe("");
  });

  it("uses the same heading ids as Help", () => {
    // pages/Help.tsx has its own copy (importing it would pull the guides in).
    const rule = `"help-" + s.toLowerCase().normalize("NFD").replace(/[\\u0300-\\u036f]/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "")`;
    expect(read("../pages/Help.tsx")).toContain(rule);
    expect(read("./helpTopics.ts")).toContain(rule);
    expect(helpSlug("Mes papiers à jour")).toBe("help-mes-papiers-a-jour");
  });
});
