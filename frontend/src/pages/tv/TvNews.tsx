import { useQuery } from "@tanstack/react-query";
import { Newspaper } from "lucide-react";
import { api } from "../../lib/api";
import { ago } from "../../lib/format";
import { tr } from "../../lib/i18n";
import type { NewsItem } from "../../lib/news";

// The "News" row of the TV home (read-only): the latest unread headlines of
// the feeds the TV's account follows or receives (a family shares a feed
// with the group the TV account is in to see it here). Nothing to select:
// it only shows, so the remote's arrows skip it; the articles are read in
// the News app (larger text from its menu). Hidden when there is nothing,
// or when the News app is off. To be placed in the TV home (pages/Hdmi.tsx)
// under the apps row:
//   <TvNews />

export function TvNews() {
  const q = useQuery({ queryKey: ["tv-news"], queryFn: () => api.get<{ items: NewsItem[]; unread: number }>("/api/news/tv?limit=8"), refetchInterval: 10 * 60_000, retry: false });
  const items = q.data?.items ?? [];
  if (!items.length) return null;
  return (
    <section aria-label={tr("News")}>
      <h2 className="mb-4 flex items-center gap-3 text-[26px] font-medium text-white/70"><Newspaper size={28} />{tr("News")}</h2>
      <div className="flex gap-8 overflow-hidden">
        {items.slice(0, 4).map((it) => (
          <div key={it.source + "/" + it.id} className="w-[460px] shrink-0 overflow-hidden rounded-2xl bg-white/10">
            {it.image && <img src={it.image} alt="" referrerPolicy="no-referrer" className="h-[240px] w-full object-cover" onError={(e) => { (e.target as HTMLImageElement).style.display = "none"; }} />}
            <div className="p-5">
              <div className="truncate text-[19px] text-white/60">{it.feedTitle} · {ago(it.published)}</div>
              <div className="mt-1 line-clamp-2 text-[24px] font-medium leading-snug">{it.title}</div>
              {!it.image && it.summary && <p className="mt-2 line-clamp-3 text-[19px] text-white/80">{it.summary}</p>}
            </div>
          </div>
        ))}
      </div>
    </section>
  );
}
