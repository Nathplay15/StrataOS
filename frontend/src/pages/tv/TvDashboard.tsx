import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { CalendarDays, CheckCircle2, Clock3, Heart, ListChecks, Pause, ShoppingCart, TriangleAlert } from "lucide-react";
import { api, ApiError } from "../../lib/api";
import { cx } from "../../lib/format";
import { locale, tr } from "../../lib/i18n";
import { byDay, dashPhotoURL, dayLabel, eventTime, eventTitle, greeting, itemText, nextIndex, statusLook, type DashboardData, type DashPhoto } from "../../lib/dashboard";
import { useTvKeys } from "./keys";
import { weatherLook } from "./TvScreensaver";

// The family dashboard (one screen for the living-room TV or a wall
// tablet): the clock, the weather, today's agenda and the coming days, the
// shopping list and the tasks of the day, a slideshow of the family albums
// and the state of the NAS in one sentence. Read-only: the remote only
// moves the slideshow (left/right), pauses it (OK) and leaves (Back). The
// server decides the parts and their content (what the screen's account
// may see; fewer parts for a kids profile).

const SLIDE_MS = 12_000;

/** The dashboard data, refreshed every minute. */
export function useDashboard(key: string) {
  // Refused (link removed, app off): a wall tablet stops asking, the TV asks
  // again now and then (the app may be turned on); other errors: keep trying.
  const tv = key.startsWith("tv");
  return useQuery({
    queryKey: ["dashboard", key], queryFn: () => api.get<DashboardData>("/api/tv/dashboard"), retry: false,
    refetchInterval: (q) => (q.state.error instanceof ApiError && (q.state.error.status === 401 || q.state.error.status === 403) ? (tv ? 300_000 : false) : 60_000),
  });
}

/** A photo of the slideshow; with a wall token, fetched with it (an image
 *  element cannot send the token). */
function SlidePhoto({ photo, token }: { photo: DashPhoto; token?: string }) {
  const url = dashPhotoURL(photo);
  const [src, setSrc] = useState(token ? "" : url);
  useEffect(() => {
    if (!token) { setSrc(url); return; }
    let gone = false, made = "";
    fetch(url, { headers: { Authorization: `Bearer ${token}`, "X-Strata": "1" } })
      .then((r) => (r.ok ? r.blob() : Promise.reject(new Error(String(r.status)))))
      .then((b) => { if (!gone) { made = URL.createObjectURL(b); setSrc(made); } })
      .catch(() => { if (!gone) setSrc(""); });
    return () => { gone = true; if (made) URL.revokeObjectURL(made); };
  }, [url, token]);
  if (!src) return <div className="h-full w-full bg-white/5" />;
  return <img src={src} alt="" className="h-full w-full object-cover" />;
}

function Panel({ icon, title, children, className }: { icon: React.ReactNode; title: string; children: React.ReactNode; className?: string }) {
  return (
    <section className={cx("min-w-0 rounded-[1.2em] bg-white/[0.07] p-[1em]", className)} aria-label={title}>
      <h2 className="mb-[0.6em] flex items-center gap-[0.5em] text-[1.05em] font-semibold text-white/75">{icon}{title}</h2>
      {children}
    </section>
  );
}

function Muted({ children }: { children: React.ReactNode }) {
  return <p className="text-[0.9em] text-white/50">{children}</p>;
}

/** The screen itself. tv: sized for a TV seen from the sofa; otherwise it
 *  follows the window (tablet, phone, the page of the app). */
export function DashboardScreen({ data, tv, active = true, onExit, token }: { data: DashboardData; tv?: boolean; active?: boolean; onExit?: () => void; token?: string }) {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => { const t = setInterval(() => setNow(new Date()), 15_000); return () => clearInterval(t); }, []);
  const photos = data.photos ?? [];
  const [slide, setSlide] = useState(0);
  const [paused, setPaused] = useState(false);
  useEffect(() => {
    if (paused || photos.length < 2) return;
    const t = setInterval(() => setSlide((i) => nextIndex(i, photos.length)), SLIDE_MS);
    return () => clearInterval(t);
  }, [paused, photos.length]);
  useTvKeys((k) => {
    if (k === "back" || k === "home") { if (onExit) { onExit(); return true; } return; }
    if (k === "right" || k === "next") { setSlide((i) => nextIndex(i, photos.length)); return true; }
    if (k === "left" || k === "prev") { setSlide((i) => nextIndex(i, photos.length, -1)); return true; }
    if (k === "ok" || k === "playpause" || k === "play" || k === "pause") { setPaused((p) => !p); return true; }
  }, active);

  const has = (s: string) => data.sections.includes(s as never);
  const time = now.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit", hour12: !!data.clock12 });
  const date = now.toLocaleDateString(locale, { weekday: "long", day: "numeric", month: "long" });
  const w = has("weather") && data.weather ? data.weather : null;
  const look = w ? weatherLook(w.code) : null;
  const days = byDay(data.events ?? []);
  const cur = photos.length ? photos[Math.min(slide, photos.length - 1)] : null;
  const status = has("status") ? statusLook(data.status) : null;
  const shopping = data.shopping ?? [];
  const tasks = data.tasks ?? [];

  return (
    <div className={cx("flex min-h-full flex-col gap-[1em] bg-neutral-950 text-white", tv ? "p-[1.6em]" : "p-[0.8em] sm:p-[1.2em]")}
      style={{ fontSize: tv ? 26 : "clamp(14px, 1.45vw, 24px)" }} data-testid="family-dashboard">
      <header className="flex flex-wrap items-end justify-between gap-[1em]">
        <div>
          <div className="text-[3.2em] font-semibold leading-none tabular-nums">{time}</div>
          <div className="mt-[0.3em] text-[1.1em] capitalize text-white/70">{date}</div>
        </div>
        <div className="text-[1.3em] text-white/80">{greeting(now)}</div>
        {w && look && (
          <div className="flex items-center gap-[0.6em]">
            <span className="[&>svg]:h-[2.4em] [&>svg]:w-[2.4em]">{look.icon}</span>
            <div>
              <div className="text-[2em] font-semibold leading-none tabular-nums">{Math.round(w.temperature)}{w.unit}</div>
              <div className="text-[0.9em] text-white/65">{[look.label, data.place].filter(Boolean).join(" · ")}</div>
            </div>
          </div>
        )}
      </header>

      <div className="grid flex-1 grid-cols-1 gap-[1em] md:grid-cols-2 xl:grid-cols-[1fr_1.4fr_1fr]">
        {has("agenda") && (
          <Panel icon={<CalendarDays className="h-[1.2em] w-[1.2em]" />} title={tr("Agenda")}>
            {data.agendaOff ? <Muted>{tr("The Agenda app is turned off.")}</Muted> : !days.length ? <Muted>{tr("Nothing planned in the coming days.")}</Muted> : (
              <div className="space-y-[0.8em]">
                {days.slice(0, 4).map((d) => (
                  <div key={d.day}>
                    <div className={cx("mb-[0.3em] text-[0.85em] font-semibold uppercase tracking-wide", d.events[0]?.today ? "text-accent" : "text-white/55")}>{dayLabel(d.day, now, locale)}</div>
                    <ul className="space-y-[0.35em]">
                      {d.events.map((e, i) => (
                        <li key={i} className="flex gap-[0.6em]">
                          <span className="w-[5.5em] shrink-0 text-[0.9em] tabular-nums text-white/60">{eventTime(e, locale, data.clock12)}</span>
                          <span className="min-w-0">
                            <span className="block truncate">{eventTitle(e)}</span>
                            {e.location && <span className="block truncate text-[0.8em] text-white/50">{e.location}</span>}
                          </span>
                        </li>
                      ))}
                    </ul>
                  </div>
                ))}
              </div>
            )}
          </Panel>
        )}

        {has("photos") && (
          <section className="relative min-h-[14em] overflow-hidden rounded-[1.2em] bg-white/[0.07] md:col-span-2 xl:col-span-1" aria-label={tr("Family albums")}>
            {cur ? (
              <>
                <SlidePhoto key={cur.album + cur.path} photo={cur} token={token} />
                <div className="absolute inset-x-0 bottom-0 flex items-center gap-[0.5em] bg-gradient-to-t from-black/80 to-transparent p-[1em] pt-[2em]">
                  <Heart className="h-[1em] w-[1em] shrink-0 text-accent" />
                  <span className="truncate">{cur.albumName}</span>
                  {paused && <Pause className="ml-auto h-[1em] w-[1em] shrink-0" aria-label={tr("Paused")} />}
                </div>
              </>
            ) : (
              <div className="flex h-full flex-col items-center justify-center gap-[0.5em] p-[1.5em] text-center text-white/55">
                <Heart className="h-[2em] w-[2em]" />
                <p>{data.albumsOff ? tr("Family albums are turned off.") : tr("No family album yet: share an album with the family in Photos to see its photos here.")}</p>
              </div>
            )}
          </section>
        )}

        {has("lists") && (
          <div className="flex min-w-0 flex-col gap-[1em]">
            <Panel icon={<ShoppingCart className="h-[1.2em] w-[1.2em]" />} title={tr("To buy")}>
              {data.listsOff ? <Muted>{tr("The Lists app is turned off.")}</Muted> : !shopping.length ? <Muted>{tr("Shopping lists appear here when \"Show on the TV\" is on in Lists.")}</Muted> : (
                <div className="space-y-[0.7em]">
                  {shopping.map((l) => (
                    <div key={l.id}>
                      {shopping.length > 1 && <div className="mb-[0.2em] text-[0.85em] font-semibold text-white/55">{l.name}</div>}
                      {l.items.length ? (
                        <ul className="columns-1 gap-[1em] sm:columns-2">
                          {l.items.map((it, i) => <li key={i} className="truncate py-[0.1em]">• {itemText(it)}</li>)}
                        </ul>
                      ) : <Muted>{tr("Nothing left to buy.")}</Muted>}
                      {!!l.more && <Muted>{tr("and {0} more", l.more)}</Muted>}
                    </div>
                  ))}
                </div>
              )}
            </Panel>
            {!data.listsOff && (
              <Panel icon={<ListChecks className="h-[1.2em] w-[1.2em]" />} title={tr("To do today")}>
                {!tasks.length ? <Muted>{tr("No task for today.")}</Muted> : (
                  <ul className="space-y-[0.35em]">
                    {tasks.map((t, i) => (
                      <li key={i} className="flex items-baseline gap-[0.5em]">
                        {t.late ? <Clock3 className="h-[0.9em] w-[0.9em] shrink-0 text-warn" aria-label={tr("Late")} /> : <span className="w-[0.9em] shrink-0" />}
                        <span className="min-w-0 flex-1 truncate">{t.text}</span>
                        {t.time && <span className="text-[0.85em] tabular-nums text-white/55">{t.time}</span>}
                        {t.assignee && <span className="text-[0.85em] text-white/55">{t.assignee}</span>}
                      </li>
                    ))}
                  </ul>
                )}
              </Panel>
            )}
          </div>
        )}
      </div>

      {status && (
        <footer className={cx("flex items-center gap-[0.6em] self-start rounded-full px-[1em] py-[0.4em] text-[0.95em]",
          status.tone === "ok" ? "bg-ok/15 text-ok" : status.tone === "warn" ? "bg-warn/15 text-warn" : "bg-danger/20 text-danger")}>
          {status.tone === "ok" ? <CheckCircle2 className="h-[1.1em] w-[1.1em]" /> : <TriangleAlert className="h-[1.1em] w-[1.1em]" />}
          {status.text}
        </footer>
      )}
      {tv && <p className="text-[0.8em] text-white/40">{tr("Left and right: photos. OK: pause. Back: menu.")}</p>}
      {w && <p className="text-[0.65em] text-white/30">{tr("Weather data by Open-Meteo.com")}</p>}
    </div>
  );
}

/** The dashboard in the TV menu (a section of the home screen). It keeps
 *  the screen saver away while it is shown, like a slideshow. */
export function TvDashboard({ profile, active, onExit, onSlideshow }: { profile: string; active: boolean; onExit: () => void; onSlideshow?: (on: boolean) => void }) {
  const q = useDashboard("tv:" + profile);
  useEffect(() => { onSlideshow?.(true); return () => onSlideshow?.(false); }, []);
  useTvKeys((k) => { if (k === "back" || k === "home") { onExit(); return true; } }, active && !q.data);
  if (!q.data) {
    return (
      <div className="fixed inset-0 z-[8000] flex items-center justify-center bg-neutral-950 text-[28px] text-white/60">
        {q.isError ? tr("The family dashboard is turned off.") : tr("Loading…")}
      </div>
    );
  }
  return (
    <div className="fixed inset-0 z-[8000] overflow-auto bg-neutral-950">
      <DashboardScreen data={q.data} tv active={active} onExit={onExit} />
    </div>
  );
}
