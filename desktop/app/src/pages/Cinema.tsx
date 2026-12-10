// Films and series of the NAS (its video library, only what this account
// may see): posters, "Continue watching" with the position shared with the
// other screens (web, TV, phone), played in the app or on the TV.
import { useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Clapperboard, Play, Search, Tv } from "lucide-react";
import { Button, Empty, ErrorBox, Input, Modal, Notice, Spinner, useUI } from "@nas/components/ui";
import { caps } from "@nas/components/files/MediaPlayer";
import { cx } from "@nas/lib/format";
import { nas, nasURL } from "../lib/agent";
import { useApp } from "../lib/state";
import { usePlayer } from "../lib/player";
import { t } from "../lib/i18n";
import { PageHeader, Section, WebButton } from "../components/kit";

export type CinemaItem = {
  path: string; title: string; year?: number; kind: "movie" | "episode"; season?: number; episode?: number;
  size: number; tmdbId?: number; overview?: string; runtime?: number; genres?: string[];
};
// As the NAS sends it (store.PlayPos): at and dur in seconds, upd the time of
// the last save. Older answers or other clients may miss a field: never trust
// them to be there (0.14.1: a missing "updated" crashed the page).
type Position = { at?: number; dur?: number; upd?: string };
const posTime = (p: Position | undefined) => (typeof p?.upd === "string" ? p.upd : "");
type CinemaData = { keySet: boolean; running: boolean; items: CinemaItem[] | null; positions?: Record<string, Position> | null; remote: boolean };
/** A film, or a series with its episodes. */
type Work = { key: string; title: string; year?: number; tmdbId?: number; overview?: string; kind: "movie" | "series"; items: CinemaItem[] };

const epLabel = (e: CinemaItem) => `S${String(e.season ?? 0).padStart(2, "0")}E${String(e.episode ?? 0).padStart(2, "0")}`;

function Poster({ id, title, className }: { id?: number; title: string; className?: string }) {
  const { accountId } = useApp();
  const [bad, setBad] = useState(false);
  if (!id || bad) {
    return <div className={cx("flex items-center justify-center bg-gradient-to-br from-[#38BDF8] to-[#2563EB] p-3 text-center text-[13px] font-semibold text-white", className)}>{title}</div>;
  }
  return <img src={nasURL(accountId, `/api/cinema/poster/${id}`)} alt="" loading="lazy" onError={() => setBad(true)} className={cx("object-cover", className)} />;
}

export function CinemaPage() {
  const { accountId, isAdmin } = useApp();
  const qc = useQueryClient();
  const [find, setFind] = useState("");
  const [sel, setSel] = useState<Work | null>(null);
  const [play, setPlay] = useState<{ item: CinemaItem; start: number } | null>(null);
  const q = useQuery({ queryKey: ["cinema", accountId], queryFn: () => nas(accountId).get<CinemaData>("/api/cinema") });
  const d = q.data;
  const items = useMemo(() => d?.items ?? [], [d]);
  const works = useMemo(() => {
    const m = new Map<string, Work>();
    for (const i of items) {
      const key = i.kind === "episode" ? `s:${i.title}` : `m:${i.path}`;
      const w = m.get(key) ?? { key, title: i.title, year: i.year, tmdbId: i.tmdbId, overview: i.overview, kind: i.kind === "episode" ? "series" as const : "movie" as const, items: [] };
      w.items.push(i);
      m.set(key, w);
    }
    for (const w of m.values()) w.items.sort((a, b) => (a.season ?? 0) - (b.season ?? 0) || (a.episode ?? 0) - (b.episode ?? 0));
    return [...m.values()].sort((a, b) => a.title.localeCompare(b.title));
  }, [items]);
  const resume = useMemo(() => {
    const byPath = new Map(items.map((i) => [i.path, i]));
    return Object.entries(d?.positions ?? {})
      .flatMap(([p, pos]) => (byPath.has(p) && pos && typeof pos === "object" ? [{ item: byPath.get(p)!, pos }] : []))
      .sort((a, b) => posTime(b.pos).localeCompare(posTime(a.pos)))
      .slice(0, 12);
  }, [items, d]);
  if (q.isLoading) return <Spinner />;
  const shown = works.filter((w) => !find || w.title.toLowerCase().includes(find.toLowerCase()));
  const films = shown.filter((w) => w.kind === "movie");
  const series = shown.filter((w) => w.kind === "series");
  return (
    <>
      <PageHeader title={t("Cinema")} subtitle={t("Your films and series, where you left them on any screen.")}
        actions={<div className="relative w-56"><Search size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" /><Input className="!pl-8" value={find} onChange={(e) => setFind(e.target.value)} placeholder={t("Search")} /></div>} />
      <ErrorBox error={q.error} />
      {d && !items.length && (
        <Empty icon={<Clapperboard />} title={t("No films yet")} text={isAdmin ? t("Choose the folders of your films and series in the NAS video library.") : t("Films and series you can read on the NAS appear here.")}
          action={isAdmin ? <WebButton path="/media" label={t("Set up the library")} /> : undefined} />
      )}
      {resume.length > 0 && !find && (
        <Section title={t("Continue watching")}>
          <div className="flex gap-3 overflow-x-auto pb-2">
            {resume.map(({ item, pos }) => (
              <button key={item.path} onClick={() => setPlay({ item, start: pos.at ?? 0 })} className="media-tile group w-60 shrink-0 text-left">
                <div className="relative overflow-hidden rounded-2xl">
                  <Poster id={item.tmdbId} title={item.title} className="aspect-video w-full" />
                  <div className="absolute inset-0 flex items-center justify-center bg-black/25 opacity-0 transition group-hover:opacity-100"><Play className="text-white" size={32} fill="white" /></div>
                  <div className="absolute inset-x-0 bottom-0 h-1 bg-black/40"><div className="h-full bg-accent" style={{ width: `${Math.min(100, ((pos.at ?? 0) / Math.max(1, pos.dur ?? 0)) * 100)}%` }} /></div>
                </div>
                <div className="mt-1.5 truncate text-[13px] font-medium">{item.title}{item.kind === "episode" ? ` · ${epLabel(item)}` : ""}</div>
                <div className="text-[12px] text-muted">{t("{0} min left", Math.max(1, Math.round(((pos.dur ?? 0) - (pos.at ?? 0)) / 60)))}</div>
              </button>
            ))}
          </div>
        </Section>
      )}
      {films.length > 0 && <Shelf title={t("Films")} works={films} onPick={setSel} />}
      {series.length > 0 && <Shelf title={t("Series")} works={series} onPick={setSel} />}

      <Modal open={!!sel} onClose={() => setSel(null)} title={sel ? `${sel.title}${sel.year ? ` (${sel.year})` : ""}` : ""} wide>
        {sel && (
          <div className="flex gap-5">
            <Poster id={sel.tmdbId} title={sel.title} className="hidden aspect-[2/3] w-40 shrink-0 rounded-xl sm:block" />
            <div className="min-w-0 flex-1 space-y-3">
              {sel.overview && <p className="text-[13px] leading-relaxed text-muted">{sel.overview}</p>}
              {sel.kind === "series" ? (
                <div className="max-h-72 space-y-1 overflow-y-auto">
                  {sel.items.map((e) => (
                    <div key={e.path} className="flex items-center justify-between gap-2 rounded-xl bg-panel-2 px-3 py-2 text-[12.5px]">
                      <span className="mono">{epLabel(e)}</span>
                      <PlayButtons d={d} item={e} start={d?.positions?.[e.path]?.at ?? 0} onPlay={(s) => { setSel(null); setPlay({ item: e, start: s }); }} small />
                    </div>
                  ))}
                </div>
              ) : <PlayButtons d={d} item={sel.items[0]} start={d?.positions?.[sel.items[0].path]?.at ?? 0} onPlay={(s) => { setSel(null); setPlay({ item: sel.items[0], start: s }); }} />}
            </div>
          </div>
        )}
      </Modal>

      <Modal open={!!play} wide="xl" onClose={() => { setPlay(null); void qc.invalidateQueries({ queryKey: ["cinema", accountId] }); }}
        title={play ? `${play.item.title}${play.item.kind === "episode" ? ` · ${epLabel(play.item)}` : ""}` : ""}>
        {play && <Video key={play.item.path + play.start} item={play.item} start={play.start} known={d?.positions?.[play.item.path]?.dur || (play.item.runtime ?? 0) * 60} />}
      </Modal>
    </>
  );
}

function Shelf({ title, works, onPick }: { title: string; works: Work[]; onPick: (w: Work) => void }) {
  return (
    <Section title={title}>
      <div className="grid grid-cols-[repeat(auto-fill,minmax(132px,1fr))] gap-4">
        {works.map((w) => (
          <button key={w.key} onClick={() => onPick(w)} className="media-tile group min-w-0 text-left">
            <Poster id={w.tmdbId} title={w.title} className="aspect-[2/3] w-full rounded-2xl shadow-sm transition group-hover:scale-[1.02]" />
            <div className="mt-1.5 truncate text-[13px] font-medium">{w.title}</div>
            <div className="text-[12px] text-muted">{w.kind === "series" ? t("{0} episodes", w.items.length) : w.year ?? ""}</div>
          </button>
        ))}
      </div>
    </Section>
  );
}

function PlayButtons({ d, item, start, onPlay, small }: { d?: CinemaData; item: CinemaItem; start: number; onPlay: (start: number) => void; small?: boolean }) {
  const { accountId } = useApp();
  const { toast } = useUI();
  const music = usePlayer();
  const [busy, setBusy] = useState(false);
  const size = small ? "sm" : "md";
  return (
    <span className="flex flex-wrap gap-2">
      {start > 30 && <Button size={size} variant="primary" icon={<Play size={13} />} onClick={() => { music.stop(); onPlay(start); }}>{t("Resume")}</Button>}
      <Button size={size} variant={start > 30 ? "secondary" : "primary"} icon={<Play size={13} />} onClick={() => { music.stop(); onPlay(0); }}>{start > 30 ? t("From the start") : t("Play")}</Button>
      {d?.remote && (
        <Button size={size} icon={<Tv size={13} />} loading={busy} onClick={async () => {
          setBusy(true);
          try {
            await nas(accountId).post("/api/hdmi/remote/play", { path: item.path, start });
            toast(t("Playing on the TV"));
          } catch (e) {
            toast(String((e as Error).message ?? e), "error");
          } finally {
            setBusy(false);
          }
        }}>{t("Play on the TV")}</Button>
      )}
    </span>
  );
}

/** Plays one video; its position goes to the NAS every 10 s and at the
 *  end, so the web interface, the TV and the phone resume there too. A
 *  converted stream starts at "start" (its clock at 0), a file played as
 *  it is seeks there. */
function Video({ item, start, known }: { item: CinemaItem; start: number; known: number }) {
  const { accountId } = useApp();
  const offset = useRef(start);
  const last = useRef(0);
  const [err, setErr] = useState<string>("");
  const save = (at: number, duration: number) => {
    if (!duration || !isFinite(duration)) return;
    void nas(accountId).put("/api/cinema/position", { path: item.path, at: Math.floor(at), duration: Math.floor(duration) }).catch(() => {});
  };
  return (
    <div>
      <video controls autoPlay className="max-h-[70vh] w-full rounded-xl bg-black"
        src={nasURL(accountId, "/api/files/play", { path: item.path, start: start || undefined, ...caps })}
        onLoadedMetadata={(e) => {
          const v = e.currentTarget;
          if (start && isFinite(v.duration) && v.duration > start + 5) {
            // The file as it is: its own clock.
            offset.current = 0;
            v.currentTime = start;
          }
        }}
        onTimeUpdate={(e) => {
          const v = e.currentTarget;
          const total = isFinite(v.duration) && offset.current === 0 ? v.duration : known;
          const now = Date.now();
          if (now - last.current > 10_000) {
            last.current = now;
            save(offset.current + v.currentTime, total);
          }
        }}
        onPause={(e) => save(offset.current + e.currentTarget.currentTime, isFinite(e.currentTarget.duration) && offset.current === 0 ? e.currentTarget.duration : known)}
        onEnded={() => save(known || 1, known || 1)}
        onError={() => setErr(t("This video cannot be played here. Try it in the web interface."))} />
      {err && <div className="mt-2"><Notice tone="warn">{err}</Notice></div>}
    </div>
  );
}
