import { useQuery } from "@tanstack/react-query";
import { ListTodo, ShoppingCart } from "lucide-react";
import { api } from "../../lib/api";
import { tr } from "../../lib/i18n";
import { dueLabel } from "../../lib/lists";

// The Lists row of the TV home (read-only): the lists their owners chose to
// show on the TV (GET /api/tv/lists), with what is left to buy or to do.
// Nothing to select: it only shows, so the remote's arrows skip it. To be
// placed in the TV home (pages/Hdmi.tsx) under the apps row:
//   <TvLists />

interface TvList { id: string; name: string; kind: "shopping" | "tasks"; items: { text: string; qty?: string; due?: string; time?: string; assignee?: string }[] }

export function TvLists() {
  const q = useQuery({ queryKey: ["tv-lists"], queryFn: () => api.get<TvList[]>("/api/tv/lists"), refetchInterval: 30_000 });
  const lists = q.data ?? [];
  if (!lists.length) return null;
  return (
    <section aria-label={tr("Lists")}>
      <h2 className="mb-4 text-[26px] font-medium text-white/70">{tr("Lists")}</h2>
      <div className="flex gap-8 overflow-hidden">
        {lists.map((l) => (
          <div key={l.id} className="w-[420px] shrink-0 rounded-2xl bg-white/10 p-6">
            <div className="mb-3 flex items-center gap-3 text-[24px] font-medium">
              {l.kind === "tasks" ? <ListTodo size={28} /> : <ShoppingCart size={28} />}
              <span className="truncate">{l.name}</span>
            </div>
            {l.items.length === 0 ? <p className="text-[20px] text-white/50">{l.kind === "tasks" ? tr("Nothing to do") : tr("Nothing to buy")}</p> : (
              <ul className="space-y-1.5 text-[21px] text-white/85">
                {l.items.slice(0, 8).map((it, i) => (
                  <li key={i} className="flex items-baseline gap-3">
                    <span className="min-w-0 flex-1 truncate">{it.text}</span>
                    <span className="shrink-0 text-[18px] text-white/50">{it.qty || (it.due ? dueLabel(it.due) + (it.time ? ` ${it.time}` : "") : "")}{it.assignee ? ` · ${it.assignee}` : ""}</span>
                  </li>
                ))}
                {l.items.length > 8 && <li className="text-[18px] text-white/50">{tr("and {0} more", l.items.length - 8)}</li>}
              </ul>
            )}
          </div>
        ))}
      </div>
    </section>
  );
}
