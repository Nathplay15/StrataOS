import { useQuery } from "@tanstack/react-query";
import { CalendarHeart, MapPin } from "lucide-react";
import { api } from "../../lib/api";
import { locale, tr } from "../../lib/i18n";
import { formatDay, photoURL, type OnThisDay } from "../../lib/journal";

// The "On this day" row of the TV home (read-only): the Journal memories
// written about today's date in earlier years that the TV's account may read
// (its own, and those shared with it or its groups: a family shares a
// memory with the group the TV account is in to see it here). Nothing to
// select: it only shows, so the remote's arrows skip it. Hidden when there
// is nothing, or when the Journal is off. To be placed in the TV home
// (pages/Hdmi.tsx) under the apps row:
//   <TvJournal />

export function TvJournal() {
  const q = useQuery({ queryKey: ["tv-journal"], queryFn: () => api.get<OnThisDay>("/api/journal/onthisday"), refetchInterval: 15 * 60_000, retry: false });
  const entries = q.data?.entries ?? [];
  if (!entries.length) return null;
  return (
    <section aria-label={tr("On this day")}>
      <h2 className="mb-4 flex items-center gap-3 text-[26px] font-medium text-white/70"><CalendarHeart size={28} />{tr("On this day")}</h2>
      <div className="flex gap-8 overflow-hidden">
        {entries.slice(0, 4).map((e) => (
          <div key={e.id} className="w-[460px] shrink-0 overflow-hidden rounded-2xl bg-white/10">
            {e.photos[0] && <img src={photoURL(e.id, e.photos[0].path)} alt="" className="h-[240px] w-full object-cover" />}
            <div className="p-5">
              <div className="text-[19px] text-white/60">{e.yearsAgo === 1 ? tr("1 year ago") : tr("{0} years ago", e.yearsAgo ?? 0)} · {formatDay(e.day, locale, false)}</div>
              {e.title && <div className="mt-1 truncate text-[24px] font-medium">{e.title}</div>}
              {e.place.name && <div className="mt-1 flex items-center gap-2 text-[19px] text-white/60"><MapPin size={20} />{e.place.name}</div>}
              {e.text && <p className="mt-2 line-clamp-2 text-[19px] text-white/80">{e.text}</p>}
            </div>
          </div>
        ))}
      </div>
    </section>
  );
}
