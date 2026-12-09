// Music of the NAS (the OwnTone library, only the songs this account may
// read): albums, artists, playlists, played in the app (lib/player.tsx).
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, Disc3, ListMusic, Mic2, Music2, Pause, Play, SkipBack, SkipForward } from "lucide-react";
import { Button, Empty, ErrorBox, IconButton, Notice, Spinner, Tabs } from "@nas/components/ui";
import { cx } from "@nas/lib/format";
import { nas, nasURL } from "../lib/agent";
import { useApp } from "../lib/state";
import { usePlayer, type Song } from "../lib/player";
import { t } from "../lib/i18n";
import { PageHeader, WebButton } from "../components/kit";

type Album = { id: string; name: string; artist: string; year?: number; tracks: number; cover: string };
type Artist = { id: string; name: string; albums: number; cover: string };
type Playlist = { id: string; name: string; tracks: number; cover: string };
type Library = { installed: boolean; reachable: boolean; albums: Album[]; artists: Artist[]; playlists: Playlist[] };
type Pick = { kind: "album" | "artist" | "playlist"; id: string; name: string; sub?: string; cover: string };

export const clock = (s: number) => {
  if (!isFinite(s) || s < 0) s = 0;
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), x = Math.floor(s % 60);
  return (h ? `${h}:${String(m).padStart(2, "0")}` : String(m)) + ":" + String(x).padStart(2, "0");
};

function Cover({ id, className }: { id: string; className?: string }) {
  const { accountId } = useApp();
  const [bad, setBad] = useState(false);
  if (!id || bad) return <div className={cx("flex items-center justify-center bg-panel-2 text-muted", className)}><Music2 size={28} /></div>;
  return <img src={nasURL(accountId, `/api/tv/music/cover/${encodeURIComponent(id)}`)} alt="" loading="lazy" onError={() => setBad(true)} className={cx("object-cover", className)} />;
}

export function MusicPage() {
  const { accountId, isAdmin } = useApp();
  const [tab, setTab] = useState<"albums" | "artists" | "playlists">("albums");
  const [pick, setPick] = useState<Pick | null>(null);
  const lib = useQuery({ queryKey: ["music", accountId], queryFn: () => nas(accountId).get<Library>("/api/tv/music"), staleTime: 60_000 });
  if (lib.isLoading) return <Spinner />;
  const d = lib.data;
  return (
    <>
      <PageHeader title={t("Music")} subtitle={t("The music of the NAS, played on this computer.")} />
      <ErrorBox error={lib.error} />
      <NowPlaying />
      {d && !d.installed && (isAdmin
        ? <Notice>{t("Install the OwnTone app on the NAS to listen to your music here.")} <WebButton path="/apps" size="sm" variant="ghost" label={t("Applications")} /></Notice>
        : <Notice>{t("There is no music library on this NAS yet.")}</Notice>)}
      {d?.installed && !d.reachable && <Notice tone="warn">{t("The music server of the NAS does not answer. Try again in a moment.")}</Notice>}
      {pick ? <Tracks pick={pick} onBack={() => setPick(null)} /> : d?.reachable && (
        <>
          <Tabs value={tab} onChange={setTab} tabs={[
            { id: "albums" as const, label: <span className="inline-flex items-center gap-1.5"><Disc3 size={14} />{t("Albums")}</span> },
            { id: "artists" as const, label: <span className="inline-flex items-center gap-1.5"><Mic2 size={14} />{t("Artists")}</span> },
            { id: "playlists" as const, label: <span className="inline-flex items-center gap-1.5"><ListMusic size={14} />{t("Playlists")}</span> },
          ]} />
          <div className="grid grid-cols-[repeat(auto-fill,minmax(148px,1fr))] gap-4">
            {tab === "albums" && d.albums.map((a) => <Tile key={a.id} cover={a.cover} title={a.name} sub={[a.artist, a.year].filter(Boolean).join(" · ")} onClick={() => setPick({ kind: "album", id: a.id, name: a.name, sub: a.artist, cover: a.cover })} />)}
            {tab === "artists" && d.artists.map((a) => <Tile key={a.id} round cover={a.cover} title={a.name} sub={t("{0} albums", a.albums)} onClick={() => setPick({ kind: "artist", id: a.id, name: a.name, cover: a.cover })} />)}
            {tab === "playlists" && d.playlists.map((p) => <Tile key={p.id} cover={p.cover} title={p.name} sub={t("{0} songs", p.tracks)} onClick={() => setPick({ kind: "playlist", id: p.id, name: p.name, cover: p.cover })} />)}
          </div>
          {d[tab].length === 0 && <Empty icon={<Music2 />} title={t("Nothing here yet")} text={t("Songs you can read on the NAS appear here.")} />}
        </>
      )}
    </>
  );
}

function Tile({ cover, title, sub, round, onClick }: { cover: string; title: string; sub?: string; round?: boolean; onClick: () => void }) {
  return (
    <button onClick={onClick} className="media-tile group min-w-0 text-left">
      <Cover id={cover} className={cx("aspect-square w-full shadow-sm transition group-hover:scale-[1.02]", round ? "rounded-full" : "rounded-2xl")} />
      <div className="mt-2 truncate text-[13px] font-medium">{title || "—"}</div>
      {sub && <div className="truncate text-[12px] text-muted">{sub}</div>}
    </button>
  );
}

function Tracks({ pick, onBack }: { pick: Pick; onBack: () => void }) {
  const { accountId } = useApp();
  const player = usePlayer();
  const q = useQuery({
    queryKey: ["music-tracks", accountId, pick.kind, pick.id],
    queryFn: () => nas(accountId).get<{ tracks: Song[] }>(`/api/tv/music/tracks?${pick.kind}=${encodeURIComponent(pick.id)}`),
  });
  const songs = q.data?.tracks ?? [];
  return (
    <div>
      <Button variant="ghost" size="sm" icon={<ArrowLeft size={14} />} onClick={onBack}>{t("Back")}</Button>
      <div className="mt-3 flex items-end gap-5">
        <Cover id={pick.cover} className={cx("h-36 w-36 shrink-0 shadow", pick.kind === "artist" ? "rounded-full" : "rounded-2xl")} />
        <div className="min-w-0">
          <div className="text-[22px] font-semibold leading-tight">{pick.name}</div>
          {pick.sub && <div className="text-muted">{pick.sub}</div>}
          <div className="mt-3 flex gap-2">
            <Button variant="primary" icon={<Play size={14} />} disabled={!songs.length} onClick={() => player.play(accountId, songs, 0)}>{t("Play")}</Button>
            <Button disabled={!songs.length} onClick={() => player.play(accountId, [...songs].sort(() => Math.random() - 0.5), 0)}>{t("Shuffle")}</Button>
          </div>
        </div>
      </div>
      <ErrorBox error={q.error} />
      {q.isLoading ? <Spinner /> : (
        <div className="card mt-5 divide-y divide-line overflow-hidden">
          {songs.map((s, i) => {
            const on = player.current?.path === s.path;
            return (
              <button key={s.id + i} onClick={() => player.play(accountId, songs, i)} className={cx("flex w-full items-center gap-3 px-4 py-2.5 text-left text-[13px] hover:bg-panel-2", on && "text-accent")}>
                <span className="w-6 text-right text-[12px] text-muted">{on && player.playing ? <Music2 size={13} className="inline" /> : i + 1}</span>
                <span className="min-w-0 flex-1 truncate font-medium">{s.title}</span>
                <span className="hidden min-w-0 max-w-[30%] truncate text-muted sm:block">{pick.kind === "album" ? s.artist : s.album}</span>
                <span className="w-12 text-right tabular-nums text-muted">{clock(s.duration)}</span>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

/** The song playing, with its controls (also in the tray menu). */
export function NowPlaying({ compact }: { compact?: boolean }) {
  const p = usePlayer();
  const s = p.current;
  if (!s) return null;
  return (
    <div className={cx("now-playing card flex items-center", compact ? "gap-1.5 p-2" : "mb-4 gap-3 p-3")}>
      <Cover id={s.id} className={cx("shrink-0 rounded-xl", compact ? "h-9 w-9" : "h-12 w-12")} />
      <div className="min-w-0 flex-1">
        <div className="truncate text-[13.5px] font-medium">{s.title}</div>
        <div className="truncate text-[12px] text-muted">{[s.artist, s.album].filter(Boolean).join(" · ")}</div>
        {!compact && (
          <div className="mt-1 flex items-center gap-2 text-[11px] tabular-nums text-muted">
            <span>{clock(p.time)}</span>
            <input type="range" min={0} max={p.duration || s.duration || 1} step={1} value={p.time} onChange={(e) => p.seek(+e.target.value)} className="h-1 flex-1 accent-[var(--accent)]" aria-label={t("Position")} />
            <span>{clock(p.duration || s.duration)}</span>
          </div>
        )}
      </div>
      {!compact && <IconButton title={t("Previous")} onClick={p.prev}><SkipBack size={16} /></IconButton>}
      <IconButton title={p.playing ? t("Pause") : t("Play")} onClick={p.toggle}>{p.playing ? <Pause size={18} /> : <Play size={18} />}</IconButton>
      <IconButton title={t("Next")} onClick={p.next}><SkipForward size={16} /></IconButton>
    </div>
  );
}
