import { describe, expect, it } from "vitest";
import QRCode from "qrcode";
import { qrFileName } from "./qr";

describe("QR code of a link", () => {
  it("names the saved picture after the shared item", () => {
    expect(qrFileName("Été 2026 / photos.zip")).toBe("qr-Été_2026_photos_zip.png");
    expect(qrFileName("../..")).toBe("qr-link.png");
    expect(qrFileName("x".repeat(200)).length).toBeLessThan(70);
  });
  it("holds the whole link", () => {
    const url = "https://nas.local:7443/s/" + "a".repeat(32);
    const code = QRCode.create(url);
    expect(code.segments.map((s) => new TextDecoder().decode(s.data as Uint8Array)).join("")).toBe(url);
  });
});
