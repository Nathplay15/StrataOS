import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { FileAudio, FileImage, FileVideo, Folder, FolderLock, FolderOpen } from "lucide-react";
import { api, q } from "../../lib/api";
import { cx } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { ProbedVideo } from "../../components/media/SeekVideo";
import { gridMove, useTvKeys } from "./keys";
import { Slideshow } from "./TvPhotos";
import { TvMessage, useMusicPlayer, type TvTrack } from "./TvMusic";

type Entry = { name: string; path: string; kind: "folder" | "video" | "audio" | "image"; size?: number };
type Listing = { path: string; parent: string; entries: Entry[]; locked?: boolean };

const COLS = 5;

const icon = (k: Entry["kind"]) => k === "folder" ? <Folder size={56} /> : k === "video" ? <FileVideo size={56} /> : k === "audio" ? <FileAudio size={56} /> : <FileImage size={56} />;

/** What OK does on an entry of a folder: open it, or play from it (the
 * songs and pictures of the folder follow each other). */
export function folderAction(entries: Entry[], i: number): { kind: "open" | "video" | "music" | "pictures"; index: number; list: Entry[] } {
  const e = entries[i];
  if (!e || e.kind === "folder") return { kind: "open", index: i, list: [] };
  if (e.kind === "video") return { kind: "video", index: 0, list: [e] };
  const list = entries.filter((x) => x.kind === e.kind);
  return { kind: e.kind === "audio" ? "music" : "pictures", index: list.indexOf(e), list };
}

/** Folders on the TV: every film, song and picture of the NAS the TV
 * account may read, even outside the libraries. */
export function TvFolders({ active, onExit, onSlideshow }: { active: boolean; onExit: () => void; onSlideshow: (on: boolean) => void }) {
  const [path, setPath] = useState("");
  const [sel, setSel] = useState(0);
  const [video, setVideo] = useState<Entry | null>(null);
  const [pictures, setPictures] = useState<{ items: Entry[]; start: number } | null>(null);
  const player = useMusicPlayer();
  const back = useRef<Record<string, number>>({});
  const refs = useRef(new Map<number, HTMLElement>());
  const list = useQuery({ queryKey: ["tv-folders", path], queryFn: () => api.get<Listing>(`/api/tv/folders${q({ path: path || undefined })}`) });
  const entries = list.data?.entries ?? [];
  useEffect(() => { refs.current.get(sel)?.scrollIntoView({ block: "nearest" }); }, [sel, path]);
  useEffect(() => { onSlideshow(!!pictures); }, [pictures, onSlideshow]);
  const open = (p: string, at = 0) => { back.current[path] = sel; setPath(p); setSel(at); };
  const ok = (i: number) => {
    const a = folderAction(entries, i);
    const e = entries[i];
    if (!e) return;
    if (a.kind === "open") open(e.path);
    else if (a.kind === "video") setVideo(e);
    else if (a.kind === "pictures") setPictures({ items: a.list, start: a.index });
    else {
      const folder = path.split("/").pop() ?? "";
      const tracks: TvTrack[] = a.list.map((x) => ({ id: x.path, title: x.name.replace(/\.[^.]+$/, ""), artist: "", album: folder, albumId: "", track: 0, disc: 0, duration: 0, path: x.path }));
      player.start(tracks, a.index);
    }
  };
  useTvKeys((k) => {
    if (k === "back") {
      if (!path) { onExit(); return true; }
      const parent = list.data?.parent ?? "";
      const at = back.current[parent] ?? 0;
      setPath(parent);
      setSel(at);
      return true;
    }
    if (k === "ok") { ok(sel); return true; }
    if (["up", "down", "left", "right"].includes(k)) { setSel(gridMove(sel, k, COLS, entries.length)); return true; }
  }, active && !video && !pictures);
  const here = path ? path.split("/").filter(Boolean).slice(-2).join(" / ") : tr("Shared folders");
  return (
    <div className="space-y-6" data-testid="tv-folders">
      <div className="flex items-center gap-4 text-[28px] text-white/80"><FolderOpen size={34} />{here}</div>
      {list.data?.locked && <TvMessage icon={<FolderLock size={64} />} text={tr("This folder is encrypted: it cannot be shown on the TV.")} />}
      {list.isSuccess && !entries.length && !list.data?.locked && (
        <TvMessage icon={<Folder size={64} />} text={path ? tr("No film, song or picture in this folder.") : tr("The TV account cannot read any shared folder yet.")} />
      )}
      {list.isError && <TvMessage icon={<FolderLock size={64} />} text={tr("This folder cannot be opened.")} />}
      <div className="grid gap-6" style={{ gridTemplateColumns: `repeat(${COLS}, minmax(0, 1fr))` }}>
        {entries.map((e, i) => (
          <button key={e.path} ref={(el) => { if (el) refs.current.set(i, el); }} onClick={() => { setSel(i); ok(i); }}
            className={cx("flex h-[190px] flex-col items-center justify-center gap-3 rounded-2xl px-4 text-center transition", sel === i ? "z-10 scale-105 bg-white text-black ring-4 ring-accent" : "bg-white/10 text-white/85")}>
            {icon(e.kind)}
            <span className="line-clamp-2 break-all text-[22px]">{e.name}</span>
          </button>
        ))}
      </div>
      <p className="text-[22px] text-white/45">{tr("Arrows to choose, OK to open or play, Back to go up.")}</p>
      {video && (
        <div className="fixed inset-0 z-[8500] bg-black">
          <FolderVideo path={video.path} onClose={() => setVideo(null)} />
        </div>
      )}
      {pictures && (
        <Slideshow items={pictures.items.map((p) => ({ path: p.path, date: 0, mtime: 0, size: p.size ?? 0, src: `/api/tv/picture${q({ path: p.path })}` }))} start={pictures.start} onClose={() => setPictures(null)} />
      )}
    </div>
  );
}

function FolderVideo({ path, onClose }: { path: string; onClose: () => void }) {
  useTvKeys((k) => { if (k === "back") { onClose(); return true; } });
  return <ProbedVideo path={path} start={0} title={path.split("/").pop() ?? ""} tv className="h-full w-full" onEnded={onClose} />;
}
