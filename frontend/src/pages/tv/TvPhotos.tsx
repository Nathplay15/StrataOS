import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Images, Pause, Play, Users } from "lucide-react";
import { api, q } from "../../lib/api";
import { cx, dateTime } from "../../lib/format";
import { tr, trn } from "../../lib/i18n";
import { caps } from "../../components/files/MediaPlayer";
import { gridMove, useTvKeys, type TvKey } from "./keys";
import { TvMessage } from "./TvMusic";

type Item = { path: string; date: number; mtime: number; size: number; video?: boolean; src?: string };
type Album = { id: string; name: string; count: number; cover?: string; created: string; shared: boolean; from?: string; with?: string[] };
type Page = { installed: boolean; total: number; items: Item[] };

const thumb = (p: string, size = "s") => `/api/photos/thumb${q({ path: p, size })}`;
const COLS = 6;
const SLIDE_SECONDS = 7;

/** Full-screen slideshow: ← → previous and next, OK pauses, Back leaves;
 * videos play to their end. */
export function Slideshow({ items, start, onClose, onState }: { items: Item[]; start: number; onClose: () => void; onState?: (playing: boolean) => void }) {
  const [i, setI] = useState(start);
  const [paused, setPaused] = useState(false);
  const it = items[i];
  const video = useRef<HTMLVideoElement>(null);
  const next = () => setI((x) => (x + 1 < items.length ? x + 1 : 0));
  useEffect(() => { onState?.(!paused); }, [paused, onState]);
  useEffect(() => {
    if (paused || !it || it.video) return;
    const t = setTimeout(next, SLIDE_SECONDS * 1000);
    return () => clearTimeout(t);
  }, [i, paused, it]); // eslint-disable-line react-hooks/exhaustive-deps
  useTvKeys((k: TvKey) => {
    switch (k) {
      case "back": case "stop": onClose(); return true;
      case "right": case "next": next(); return true;
      case "left": case "prev": setI((x) => (x > 0 ? x - 1 : items.length - 1)); return true;
      case "ok": case "playpause": case "play": case "pause": {
        const v = video.current;
        if (v) { if (v.paused) v.play().catch(() => {}); else v.pause(); }
        setPaused((p) => !p);
        return true;
      }
    }
  });
  if (!it) return null;
  return (
    <div className="fixed inset-0 z-[8000] flex items-center justify-center bg-black">
      {it.video ? (
        <video key={it.path} ref={video} src={`/api/files/play${q({ path: it.path, ...caps })}`} autoPlay className="max-h-full max-w-full" onEnded={next} onError={next} />
      ) : (
        <img key={it.path} src={it.src ?? thumb(it.path, "l")} alt="" className="tv-fade max-h-full max-w-full object-contain" />
      )}
      <div className="absolute bottom-6 left-8 text-[22px] text-white/70">{it.date ? `${dateTime(it.date * 1000)} · ` : ""}{i + 1} / {items.length}</div>
      {paused && <div className="absolute right-8 top-8 flex items-center gap-2 rounded-full bg-black/60 px-5 py-2 text-[22px] text-white"><Pause size={22} />{tr("Paused")}</div>}
    </div>
  );
}

type View = { kind: "timeline" } | { kind: "albums" } | { kind: "album"; album: Album };

/** Photos on the TV: the timeline and the albums (shared ones included)
 * the TV account may see; OK starts a slideshow. */
export function TvPhotos({ active, onExit, onSlideshow }: { active: boolean; onExit: () => void; onSlideshow: (on: boolean) => void }) {
  const [view, setView] = useState<View>({ kind: "timeline" });
  const [inTabs, setInTabs] = useState(false);
  const [sel, setSel] = useState(0);
  const [show, setShow] = useState<number | null>(null);
  const refs = useRef(new Map<number, HTMLElement>());
  const album = view.kind === "album" ? view.album.id : "";
  const photos = useQuery({
    queryKey: ["tv-photos", album], enabled: view.kind !== "albums",
    queryFn: () => api.get<Page>(`/api/photos${q({ album: album || undefined, limit: 600 })}`),
  });
  const albums = useQuery({ queryKey: ["tv-albums"], queryFn: () => api.get<Album[]>("/api/photos/albums"), enabled: view.kind === "albums" });
  const items = photos.data?.items ?? [];
  const n = view.kind === "albums" ? (albums.data ?? []).length : items.length;
  useEffect(() => { refs.current.get(sel)?.scrollIntoView({ block: "nearest" }); }, [sel, view]);
  useEffect(() => { onSlideshow(show !== null); }, [show, onSlideshow]);
  const tabs: ("timeline" | "albums")[] = ["timeline", "albums"];
  useTvKeys((k: TvKey) => {
    if (k === "back") {
      if (view.kind === "album") { setView({ kind: "albums" }); setSel(0); }
      else if (inTabs || !n) onExit();
      else setInTabs(true);
      return true;
    }
    if (inTabs && view.kind !== "album") {
      const i = tabs.indexOf(view.kind);
      if (k === "left" || k === "right") { setView({ kind: tabs[k === "left" ? Math.max(0, i - 1) : Math.min(1, i + 1)] }); setSel(0); return true; }
      if ((k === "down" || k === "ok") && n) setInTabs(false);
      return true;
    }
    if (k === "up" && sel < COLS && view.kind !== "album") { setInTabs(true); return true; }
    if (k === "ok") {
      if (view.kind === "albums") { const a = albums.data?.[sel]; if (a) { setView({ kind: "album", album: a }); setSel(0); } }
      else if (items[sel]) setShow(sel);
      return true;
    }
    if (k === "playpause" || k === "play") { if (view.kind !== "albums" && items.length) setShow(sel); return true; }
    if (["up", "down", "left", "right"].includes(k)) { setSel(gridMove(sel, k, COLS, n)); return true; }
  }, active && show === null);
  const tabLabel = { timeline: tr("Timeline"), albums: tr("Albums") };
  const loading = view.kind === "albums" ? albums.isLoading : photos.isLoading;
  return (
    <div>
      <div className="mb-8 flex items-center gap-4">
        {view.kind === "album" ? (
          <div className="text-[34px] font-semibold">{view.album.name}{view.album.from && <span className="ml-3 text-[22px] font-normal text-white/60">{tr("Shared by {0}", view.album.from)}</span>}</div>
        ) : tabs.map((t) => (
          <button key={t} onClick={() => { setView({ kind: t }); setSel(0); setInTabs(false); }}
            className={cx("rounded-full px-7 py-3 text-[26px]", view.kind === t ? "bg-white text-black" : "bg-white/10 text-white/80", inTabs && view.kind === t && "ring-4 ring-accent")}>
            {tabLabel[t]}
          </button>
        ))}
        {view.kind !== "albums" && items.length > 0 && <span className="ml-auto flex items-center gap-2 text-[20px] text-white/50"><Play size={20} />{tr("OK starts the slideshow")}</span>}
      </div>
      {loading && <div className="text-[26px] text-white/60">{tr("Loading…")}</div>}
      {photos.data && !photos.data.installed && view.kind !== "albums" && <TvMessage icon={<Images size={56} />} text={tr("The photo tools are not installed yet: an administrator installs them in the Photos page.")} />}
      {!loading && !n && (photos.data?.installed ?? true) && <TvMessage icon={<Images size={56} />} text={view.kind === "albums" ? tr("No album yet.") : tr("No photo this TV may show yet.")} />}
      {view.kind === "albums" ? (
        <div className="grid grid-cols-6 gap-6">
          {(albums.data ?? []).map((a, i) => (
            <button key={a.id} ref={(el) => { if (el) refs.current.set(i, el); else refs.current.delete(i); }} onClick={() => { setView({ kind: "album", album: a }); setSel(0); }}
              className={cx("rounded-2xl p-3 text-left transition", !inTabs && sel === i ? "scale-105 bg-white/15 ring-4 ring-accent" : "bg-white/5")}>
              {a.cover ? <img src={thumb(a.cover)} alt="" loading="lazy" className="aspect-square w-full rounded-xl object-cover" /> : <div className="flex aspect-square w-full items-center justify-center rounded-xl bg-white/10 text-white/40"><Images size={48} /></div>}
              <div className="mt-3 truncate text-[22px] font-medium">{a.name}</div>
              <div className="flex items-center gap-2 truncate text-[18px] text-white/60">{a.from && <Users size={16} />}{trn(a.count, "{0} photo", "{0} photos")}</div>
            </button>
          ))}
        </div>
      ) : (
        <div className="grid grid-cols-6 gap-4">
          {items.map((it, i) => (
            <button key={it.path} ref={(el) => { if (el) refs.current.set(i, el); else refs.current.delete(i); }} onClick={() => { setSel(i); setShow(i); }}
              className={cx("relative overflow-hidden rounded-xl transition", !inTabs && sel === i ? "z-10 scale-110 ring-4 ring-accent" : "")}>
              <img src={thumb(it.path)} alt="" loading="lazy" className="aspect-square w-full object-cover" />
              {it.video && <span className="absolute bottom-2 right-2 rounded-full bg-black/60 p-1.5 text-white"><Play size={16} /></span>}
            </button>
          ))}
        </div>
      )}
      {show !== null && <Slideshow items={items} start={show} onClose={() => setShow(null)} />}
    </div>
  );
}
