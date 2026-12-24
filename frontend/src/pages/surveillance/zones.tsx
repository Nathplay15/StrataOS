import { useRef, useState, type MouseEvent } from "react";
import { Badge, Button } from "../../components/ui";
import { tr } from "../../lib/i18n";

// The zones drawn on a camera picture: for the movement detection of a
// camera and for the alert rules of the local detection (0.21).

/* ---------- Detection zones ---------- */

export type ZoneRect = { x: number; y: number; w: number; h: number };

export const parseZones = (s: string): ZoneRect[] => {
  try {
    const z = JSON.parse(s || "[]");
    return Array.isArray(z) ? z.filter((r) => r && typeof r.x === "number" && typeof r.y === "number" && typeof r.w === "number" && typeof r.h === "number") : [];
  } catch { return []; }
};

const round4 = (v: number) => Math.round(v * 10000) / 10000;

export function ZoneEditor({ camId, img, value, onChange, title, hint }: { camId?: string; img: string | null; value: string; onChange: (v: string) => void; title?: string; hint?: string }) {
  const [zones, setZones] = useState<ZoneRect[]>(() => parseZones(value));
  const [notice, setNotice] = useState("");
  const box = useRef<HTMLDivElement | null>(null);
  const drag = useRef<{ x0: number; y0: number; x1: number; y1: number } | null>(null);
  const [cur, setCur] = useState<ZoneRect | null>(null);
  const src = camId ? `/api/nvr/cameras/${camId}/live.jpg` : img;
  const commit = (z: ZoneRect[]) => { setZones(z); setNotice(""); onChange(z.length ? JSON.stringify(z) : ""); };
  const frac = (e: MouseEvent<HTMLDivElement>) => {
    const r = box.current?.getBoundingClientRect();
    if (!r || !r.width || !r.height) return { x: 0, y: 0 };
    return { x: Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)), y: Math.min(1, Math.max(0, (e.clientY - r.top) / r.height)) };
  };
  const norm = (d: { x0: number; y0: number; x1: number; y1: number }): ZoneRect => ({
    x: Math.min(d.x0, d.x1), y: Math.min(d.y0, d.y1), w: Math.abs(d.x1 - d.x0), h: Math.abs(d.y1 - d.y0),
  });
  const endDrag = () => {
    const d = drag.current;
    drag.current = null;
    if (!d) return;
    const r = norm(d);
    if (r.w >= 0.02 && r.h >= 0.02) {
      if (zones.length >= 4) setNotice(tr("At most {0} zones", 4));
      else commit([...zones, { x: round4(r.x), y: round4(r.y), w: round4(r.w), h: round4(r.h) }]);
    }
    setCur(null);
  };
  const rectStyle = (z: ZoneRect) => ({ left: `${z.x * 100}%`, top: `${z.y * 100}%`, width: `${z.w * 100}%`, height: `${z.h * 100}%` });
  return (
    <div className="space-y-2">
      <div className="text-[12.5px] font-medium">{title ?? tr("Detection zones")}</div>
      <div className="text-muted text-[12px]">{hint ?? tr("Draw the rectangles that matter on the picture; the rest of the frame is ignored.")}</div>
      {src ? (
        <div ref={box} className="relative inline-block max-w-full select-none">
          <img src={src} alt="" draggable={false} className="block max-h-72 max-w-full rounded-lg border border-line" />
          <div className="absolute inset-0 cursor-crosshair rounded-lg" style={{ touchAction: "none" }}
            onMouseDown={(e) => { if (e.button !== 0) return; const p = frac(e); drag.current = { x0: p.x, y0: p.y, x1: p.x, y1: p.y }; setCur({ x: p.x, y: p.y, w: 0, h: 0 }); }}
            onMouseMove={(e) => { if (!drag.current) return; const p = frac(e); drag.current.x1 = p.x; drag.current.y1 = p.y; setCur(norm(drag.current)); }}
            onMouseUp={endDrag}
            onMouseLeave={() => { if (drag.current) endDrag(); }}
          >
            {zones.map((z, i) => (
              <div key={i} className="absolute rounded border-2 border-accent bg-accent-soft" style={rectStyle(z)} onMouseDown={(e) => e.stopPropagation()}>
                <button type="button" title={tr("Remove")} onClick={(e) => { e.stopPropagation(); commit(zones.filter((_, j) => j !== i)); }}
                  className="absolute -right-2 -top-2 flex h-4 w-4 items-center justify-center rounded-full bg-accent text-[10px] leading-none text-white">×</button>
              </div>
            ))}
            {cur && cur.w > 0 && cur.h > 0 && <div className="absolute rounded border-2 border-dashed border-accent" style={rectStyle(cur)} />}
          </div>
        </div>
      ) : (
        <div className="text-muted text-[12px]">{tr("Test the connection to see the picture and draw the zones.")}</div>
      )}
      {src && !zones.length && <div className="text-muted text-[12px]">{tr("No zones: the whole picture is watched")}</div>}
      {!!zones.length && (
        <div className="flex flex-wrap items-center gap-1.5">
          {zones.map((_, i) => <Badge key={i} tone="accent">{tr("Zone {0}", i + 1)}</Badge>)}
          <Button size="sm" variant="ghost" onClick={() => commit([])}>{tr("Clear the zones")}</Button>
        </div>
      )}
      {notice && <div className="text-[12px] text-danger">{notice}</div>}
    </div>
  );
}
