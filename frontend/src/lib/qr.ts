// The QR code of a public link, and the name of its picture once saved.

/** File name of the saved code: the name of the shared item, kept readable. */
export const qrFileName = (name: string) => `qr-${name.normalize("NFC").replace(/[^\p{L}\p{N}-]+/gu, "_").replace(/^_+|_+$/g, "").slice(0, 60) || "link"}.png`;
