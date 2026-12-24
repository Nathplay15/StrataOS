import { describe, expect, it } from "vitest";
import { fold, markTerms, recordBlocker, searchTerms, snippet, voiceLength, voiceMime } from "./chatExtras";

describe("search", () => {
  it("folds case and accents like the server", () => {
    expect(fold("Été À Noël")).toBe("ete a noel");
    expect(searchTerms("  Gâteau   prêt ")).toEqual(["gateau", "pret"]);
    expect(searchTerms(" e ")).toEqual([]);
  });
  it("marks the words found in the original text", () => {
    const p = markTerms("Le Gâteau est prêt, gateau!", ["gateau", "pret"]);
    expect(p.filter((x) => x.hit).map((x) => x.v)).toEqual(["Gâteau", "prêt", "gateau"]);
    expect(p.map((x) => x.v).join("")).toBe("Le Gâteau est prêt, gateau!");
    expect(markTerms("rien", [])).toEqual([{ v: "rien", hit: false }]);
    expect(markTerms("", ["a"])).toEqual([]);
  });
  it("keeps decomposed accents with their letter", () => {
    const p = markTerms("café ici", ["cafe"]);
    expect(p[0]).toEqual({ v: "café", hit: true });
  });
  it("cuts a long text around the first word", () => {
    const long = "a ".repeat(200) + "trouvé ici " + "b ".repeat(200);
    const s = snippet(long, ["trouve"], 30);
    expect(s.startsWith("…")).toBe(true);
    expect(s).toContain("trouvé");
    expect(snippet("court", ["x"])).toBe("court");
  });
});

describe("voice", () => {
  it("writes lengths as m:ss", () => {
    expect(voiceLength(0)).toBe("0:00");
    expect(voiceLength(65.4)).toBe("1:05");
    expect(voiceLength(Number.NaN)).toBe("0:00");
  });
  it("picks a format the server keeps", () => {
    expect(voiceMime((t) => t.startsWith("audio/webm"))).toBe("audio/webm;codecs=opus");
    expect(voiceMime((t) => t === "audio/mp4")).toBe("audio/mp4");
    expect(voiceMime(() => false)).toBe("");
  });
  it("tells why recording is not possible", () => {
    expect(recordBlocker({ secure: false, mediaDevices: false, recorder: true })).toBe("insecure");
    expect(recordBlocker({ secure: true, mediaDevices: true, recorder: false })).toBe("unsupported");
    expect(recordBlocker({ secure: true, mediaDevices: true, recorder: true })).toBe("");
  });
});
