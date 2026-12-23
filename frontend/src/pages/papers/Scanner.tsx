// The scanner of "My papers": photos taken with the phone's camera (or
// picked from its gallery), each page straightened from its four corners,
// with an optional "document" look, then sent as the pages of one PDF.
// Everything happens in the browser; the NAS receives JPEG pages only.
import { useEffect, useRef, useState, type PointerEvent as RPointerEvent } from "react";
import { ArrowLeft, ArrowRight, Camera, Check, Crop, ImagePlus, Maximize, RotateCw, ScanLine, Sparkles, Trash2 } from "lucide-react";
import { Button, Field, IconButton, Input, Modal, Switch } from "../../components/ui";
import { tr, trn } from "../../lib/i18n";
import { cx } from "../../lib/format";
import { defaultQuad, enhance, fit, move, quadSize, warp, type Pt } from "../../lib/papers";

/** One page: its picture (scaled down), its corners, the look, and the result. */
interface Page {
  id: number;
  src: HTMLCanvasElement;
  quad: Pt[];
  clean: boolean;
  out: Blob | null;
  url: string;
}

const MAX_SRC = 2400; // pixels of the longest side kept from a photo
let nextId = 1;

/** Reads a photo into a canvas (scaled down, the phone's rotation applied). */
async function loadPicture(f: File): Promise<HTMLCanvasElement> {
  const bmp = await createImageBitmap(f, { imageOrientation: "from-image" });
  const { w, h } = fit(bmp.width, bmp.height, MAX_SRC);
  const c = document.createElement("canvas");
  c.width = w;
  c.height = h;
  c.getContext("2d")!.drawImage(bmp, 0, 0, w, h);
  bmp.close();
  return c;
}

function rotate(src: HTMLCanvasElement): HTMLCanvasElement {
  const c = document.createElement("canvas");
  c.width = src.height;
  c.height = src.width;
  const g = c.getContext("2d")!;
  g.translate(c.width, 0);
  g.rotate(Math.PI / 2);
  g.drawImage(src, 0, 0);
  return c;
}

const toBlob = (c: HTMLCanvasElement, q = 0.85) => new Promise<Blob>((ok, ko) => c.toBlob((b) => (b ? ok(b) : ko(new Error("JPEG"))), "image/jpeg", q));

/** Straightens a page and gives its JPEG. */
async function render(p: Page): Promise<Blob> {
  const g = p.src.getContext("2d")!;
  const img = g.getImageData(0, 0, p.src.width, p.src.height);
  const { w, h } = quadSize(p.quad);
  const px = warp(img.data, p.src.width, p.src.height, p.quad, w, h);
  if (p.clean) enhance(px);
  const c = document.createElement("canvas");
  c.width = w;
  c.height = h;
  c.getContext("2d")!.putImageData(new ImageData(px as Uint8ClampedArray<ArrayBuffer>, w, h), 0, 0);
  return toBlob(c);
}

/** A small JPEG preview of a picture (the first page). */
export async function thumbOf(b: Blob): Promise<Blob | null> {
  try {
    const bmp = await createImageBitmap(b);
    const { w, h } = fit(bmp.width, bmp.height, 360);
    const c = document.createElement("canvas");
    c.width = w;
    c.height = h;
    c.getContext("2d")!.drawImage(bmp, 0, 0, w, h);
    bmp.close();
    return await toBlob(c, 0.75);
  } catch {
    return null;
  }
}

/** The four corners over the picture, dragged with a finger or the mouse. */
function CornerEditor({ page, onChange }: { page: Page; onChange: (q: Pt[]) => void }) {
  const box = useRef<HTMLDivElement>(null);
  const [drag, setDrag] = useState<number | null>(null);
  const url = useRef<string>("");
  const [src, setSrc] = useState("");
  useEffect(() => {
    url.current = page.src.toDataURL("image/jpeg", 0.8);
    setSrc(url.current);
  }, [page.src]);
  const { width: W, height: H } = page.src;
  const at = (e: RPointerEvent): Pt => {
    const r = box.current!.getBoundingClientRect();
    return { x: Math.min(W, Math.max(0, ((e.clientX - r.left) / r.width) * W)), y: Math.min(H, Math.max(0, ((e.clientY - r.top) / r.height) * H)) };
  };
  const q = page.quad;
  const r = Math.max(W, H) * 0.025;
  return (
    <div ref={box} className="relative mx-auto w-fit touch-none select-none"
      onPointerMove={(e) => { if (drag !== null) onChange(q.map((p, i) => (i === drag ? at(e) : p))); }}
      onPointerUp={() => setDrag(null)} onPointerCancel={() => setDrag(null)}>
      {src && <img src={src} alt="" draggable={false} className="block max-h-[55vh] max-w-full rounded" />}
      <svg viewBox={`0 0 ${W} ${H}`} className="absolute inset-0 h-full w-full">
        <polygon points={q.map((p) => `${p.x},${p.y}`).join(" ")} fill="rgba(79,107,255,0.15)" stroke="var(--accent)" strokeWidth={r / 4} />
        {q.map((p, i) => (
          <circle key={i} cx={p.x} cy={p.y} r={r} fill="white" stroke="var(--accent)" strokeWidth={r / 4} className="cursor-grab"
            aria-label={tr("Corner {0}", i + 1)} onPointerDown={(e) => { (e.target as Element).setPointerCapture?.(e.pointerId); setDrag(i); }} />
        ))}
      </svg>
    </div>
  );
}

export function Scanner({ onClose, onSave, saving }: { onClose: () => void; onSave: (title: string, pages: Blob[], thumb: Blob | null) => void; saving: boolean }) {
  const [pages, setPages] = useState<Page[]>([]);
  const [edit, setEdit] = useState<Page | null>(null);
  const [title, setTitle] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const camera = useRef<HTMLInputElement>(null);
  const gallery = useRef<HTMLInputElement>(null);

  // The previews are freed with the scanner.
  const urls = useRef<string[]>([]);
  useEffect(() => () => urls.current.forEach((u) => URL.revokeObjectURL(u)), []);

  const finish = async (p: Page): Promise<Page> => {
    const out = await render(p);
    const url = URL.createObjectURL(out);
    urls.current.push(url);
    return { ...p, out, url };
  };

  const add = async (files: FileList | null) => {
    if (!files?.length) return;
    setBusy(true);
    setError("");
    try {
      const added: Page[] = [];
      for (const f of Array.from(files)) {
        const src = await loadPicture(f);
        added.push(await finish({ id: nextId++, src, quad: defaultQuad(src.width, src.height), clean: true, out: null, url: "" }));
      }
      setPages((l) => [...l, ...added]);
      // One photo: straighten it now.
      if (added.length === 1) setEdit(added[0]);
    } catch {
      setError(tr("This picture could not be read. Take the photo again, or choose a JPEG or PNG picture."));
    } finally {
      setBusy(false);
    }
  };

  const applyEdit = async () => {
    if (!edit) return;
    setBusy(true);
    const done = await finish(edit);
    setPages((l) => l.map((p) => (p.id === done.id ? done : p)));
    setEdit(null);
    setBusy(false);
  };

  const save = async () => {
    const blobs = pages.map((p) => p.out).filter((b): b is Blob => !!b);
    if (!blobs.length) return;
    onSave(title, blobs, await thumbOf(blobs[0]));
  };

  const inputs = (
    <>
      <input ref={camera} type="file" accept="image/*" capture="environment" className="hidden" onChange={(e) => { void add(e.target.files); e.target.value = ""; }} />
      <input ref={gallery} type="file" accept="image/*" multiple className="hidden" onChange={(e) => { void add(e.target.files); e.target.value = ""; }} />
    </>
  );

  if (edit) {
    return (
      <Modal open wide onClose={() => setEdit(null)} title={<span className="flex items-center gap-2"><Crop size={16} />{tr("Straighten the page")}</span>} footer={<>
        <Button onClick={() => setEdit(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" icon={<Check size={15} />} loading={busy} onClick={() => void applyEdit()}>{tr("Done")}</Button>
      </>}>
        <p className="text-muted mb-3 text-[13px]">{tr("Drag the four dots onto the corners of the sheet: the page is straightened like a scan.")}</p>
        <CornerEditor page={edit} onChange={(quad) => setEdit({ ...edit, quad })} />
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <Button size="sm" icon={<RotateCw size={14} />} onClick={() => { const src = rotate(edit.src); setEdit({ ...edit, src, quad: defaultQuad(src.width, src.height) }); }}>{tr("Turn")}</Button>
          <Button size="sm" icon={<Maximize size={14} />} onClick={() => setEdit({ ...edit, quad: [{ x: 0, y: 0 }, { x: edit.src.width, y: 0 }, { x: edit.src.width, y: edit.src.height }, { x: 0, y: edit.src.height }] })}>{tr("Whole picture")}</Button>
          <div className="ml-auto"><Switch checked={edit.clean} onChange={(clean) => setEdit({ ...edit, clean })} label={<span className="flex items-center gap-1"><Sparkles size={13} />{tr("Document look (black and white)")}</span>} /></div>
        </div>
      </Modal>
    );
  }

  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><ScanLine size={16} />{tr("Scan a paper")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" icon={<Check size={15} />} disabled={!pages.length || busy} loading={saving} onClick={() => void save()}>
        {pages.length ? trn(pages.length, "Save ({0} page)", "Save ({0} pages)") : tr("Save")}
      </Button>
    </>}>
      {inputs}
      <div className="space-y-4">
        {!pages.length && (
          <p className="text-muted text-[13.5px]">{tr("Put the paper on a dark, flat surface in good light, then take a photo of each page. You can straighten each page afterwards.")}</p>
        )}
        <div className="flex flex-wrap gap-2">
          <Button variant={pages.length ? "secondary" : "primary"} icon={<Camera size={15} />} loading={busy} onClick={() => camera.current?.click()}>
            {pages.length ? tr("Add a page") : tr("Take a photo")}
          </Button>
          <Button icon={<ImagePlus size={15} />} disabled={busy} onClick={() => gallery.current?.click()}>{tr("From the gallery")}</Button>
        </div>
        {error && <p className="text-danger text-[13px]">{error}</p>}
        {pages.length > 0 && (
          <>
            <ol className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              {pages.map((p, i) => (
                <li key={p.id} className="rounded-lg border border-line p-2">
                  <button type="button" className="block w-full" title={tr("Straighten the page")} onClick={() => setEdit(p)}>
                    <img src={p.url} alt={tr("Page {0}", i + 1)} className="mx-auto max-h-40 rounded bg-white object-contain" />
                  </button>
                  <div className="mt-1 flex items-center justify-between text-[12px]">
                    <span className="text-muted">{tr("Page {0}", i + 1)}</span>
                    <span className="flex">
                      <IconButton title={tr("Move before")} disabled={i === 0} onClick={() => setPages((l) => move(l, i, -1))}><ArrowLeft size={14} /></IconButton>
                      <IconButton title={tr("Move after")} disabled={i === pages.length - 1} onClick={() => setPages((l) => move(l, i, 1))}><ArrowRight size={14} /></IconButton>
                      <IconButton title={tr("Straighten the page")} onClick={() => setEdit(p)}><Crop size={14} /></IconButton>
                      <IconButton title={tr("Remove the page")} onClick={() => setPages((l) => l.filter((x) => x.id !== p.id))}><Trash2 size={14} /></IconButton>
                    </span>
                  </div>
                </li>
              ))}
            </ol>
            <Field label={tr("Name (optional)")} hint={tr("Left empty, the paper is filed by what its text says.")}>
              <Input value={title} maxLength={200} placeholder={tr("For example: Passport of Léa")} onChange={(e) => setTitle(e.target.value)} />
            </Field>
          </>
        )}
      </div>
      <p className={cx("text-muted mt-4 text-[12px]", pages.length ? "" : "hidden")}>{tr("The pages become one PDF on the NAS. Its text is read on the NAS, never sent elsewhere.")}</p>
    </Modal>
  );
}
