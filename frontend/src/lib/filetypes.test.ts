import { describe, expect, it } from "vitest";
import { editorLang, fileExt, fileKind, imageNeedsConversion } from "./filetypes";

describe("fileKind", () => {
  it("classifies by extension, case-insensitively", () => {
    expect(fileKind("photo.JPG")).toBe("image");
    expect(fileKind("scan.heic")).toBe("image");
    expect(fileKind("movie.mkv")).toBe("video");
    expect(fileKind("song.flac")).toBe("audio");
    expect(fileKind("doc.pdf")).toBe("pdf");
    expect(fileKind("notes.md")).toBe("markdown");
    expect(fileKind("sheet.xlsx")).toBe("sheet");
    expect(fileKind("letter.docx")).toBe("docx");
    expect(fileKind("slides.pptx")).toBe("document");
    expect(fileKind("backup.tar.gz")).toBe("archive");
    expect(fileKind("main.go")).toBe("text");
    expect(fileKind("firmware.bin")).toBe("other");
    expect(fileKind("noext")).toBe("other");
  });
  it("dotfiles are text, not archives", () => {
    expect(fileKind(".gitignore")).toBe("text");
    expect(fileKind(".hidden.zip")).toBe("archive");
  });
});

describe("editorLang and helpers", () => {
  it("maps editor languages", () => {
    expect(editorLang("main.go")).toBe("go");
    expect(editorLang("Dockerfile")).toBe("dockerfile");
    expect(editorLang("nginx.conf")).toBe("nginx");
    expect(editorLang("photo.jpg")).toBe("");
  });
  it("imageNeedsConversion only for converted formats", () => {
    expect(imageNeedsConversion("a.heic")).toBe(true);
    expect(imageNeedsConversion("a.jpg")).toBe(false);
  });
  it("fileExt", () => {
    expect(fileExt("a.Tar.GZ")).toBe("gz");
    expect(fileExt("noext")).toBe("");
  });
});
