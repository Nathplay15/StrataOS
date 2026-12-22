// pdf.js for "My papers": a preview of the first page of a PDF added from a
// computer, and the pages of a paper drawn on canvases (the document's
// scripts and links never run). Loaded only when needed.
import { fit } from "../../lib/papers";

async function lib() {
  const pdfjs = await import("pdfjs-dist");
  const worker = (await import("pdfjs-dist/build/pdf.worker.min.mjs?url")).default;
  pdfjs.GlobalWorkerOptions.workerSrc = worker;
  return pdfjs;
}

const opts = {
  cMapUrl: "/pdfjs/cmaps/",
  cMapPacked: true,
  standardFontDataUrl: "/pdfjs/standard_fonts/",
  wasmUrl: "/pdfjs/wasm/",
  iccUrl: "/pdfjs/iccs/",
  enableXfa: false,
  isEvalSupported: false,
};

/** A JPEG preview of the first page of a PDF file, or null. */
export async function pdfThumb(f: Blob): Promise<Blob | null> {
  try {
    const pdfjs = await lib();
    const doc = await pdfjs.getDocument({ ...opts, data: new Uint8Array(await f.arrayBuffer()) }).promise;
    try {
      const page = await doc.getPage(1);
      const v1 = page.getViewport({ scale: 1 });
      const { w } = fit(v1.width, v1.height, 360);
      const vp = page.getViewport({ scale: w / v1.width });
      const c = document.createElement("canvas");
      c.width = Math.round(vp.width);
      c.height = Math.round(vp.height);
      const g = c.getContext("2d")!;
      g.fillStyle = "#fff";
      g.fillRect(0, 0, c.width, c.height);
      await page.render({ canvas: c, canvasContext: g, viewport: vp }).promise;
      return await new Promise((ok) => c.toBlob(ok, "image/jpeg", 0.75));
    } finally {
      void doc.loadingTask.destroy();
    }
  } catch {
    return null;
  }
}

/** Draws every page of the PDF at url into box, as wide as the box (pages
 *  after the 30th are left out). Returns a function that stops. */
export function drawPdf(url: string, box: HTMLElement, onError: (e: unknown) => void): () => void {
  let stop = false;
  let destroy = () => {};
  void (async () => {
    try {
      const pdfjs = await lib();
      const task = pdfjs.getDocument({ ...opts, url, httpHeaders: { "X-Strata": "1" }, withCredentials: true });
      destroy = () => void task.destroy();
      const doc = await task.promise;
      const width = Math.max(240, box.clientWidth - 4);
      for (let n = 1; n <= Math.min(doc.numPages, 30) && !stop; n++) {
        const page = await doc.getPage(n);
        const v1 = page.getViewport({ scale: 1 });
        const scale = (width / v1.width) * Math.min(2, window.devicePixelRatio || 1);
        const vp = page.getViewport({ scale });
        const c = document.createElement("canvas");
        c.width = Math.round(vp.width);
        c.height = Math.round(vp.height);
        c.style.width = "100%";
        c.className = "mb-2 rounded bg-white shadow-sm";
        await page.render({ canvas: c, canvasContext: c.getContext("2d")!, viewport: vp }).promise;
        if (!stop) box.appendChild(c);
      }
    } catch (e) {
      if (!stop) onError(e);
    }
  })();
  return () => {
    stop = true;
    destroy();
    box.replaceChildren();
  };
}
