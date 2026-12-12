// What the NAS of the account offers to this account: the pages Cinema,
// Music, Assistant and TV are shown only when there is something to see
// (or, for an administrator, something to set up).
import { useQuery } from "@tanstack/react-query";
import { nas } from "./agent";
import { useApp } from "./state";

export type Feature = "cinema" | "music" | "assistant" | "tv";

type CinemaInfo = { keySet: boolean; items: unknown[] | null };
type MusicInfo = { installed: boolean; reachable: boolean; albums: unknown[] };
type AssistantInfo = { enabled: boolean; providers?: { ready: boolean }[] };

const quiet = <T,>(p: Promise<T>) => p.catch(() => null);

export function useFeatures(): Record<Feature, boolean> {
  const { accountId, isAdmin } = useApp();
  const opts = { enabled: !!accountId, staleTime: 5 * 60_000, retry: false } as const;
  const cinema = useQuery({ ...opts, queryKey: ["feature", "cinema", accountId], queryFn: () => quiet(nas(accountId).get<CinemaInfo>("/api/cinema")) });
  const music = useQuery({ ...opts, queryKey: ["feature", "music", accountId], queryFn: () => quiet(nas(accountId).get<MusicInfo>("/api/tv/music")) });
  const assistant = useQuery({ ...opts, queryKey: ["feature", "assistant", accountId], queryFn: () => quiet(nas(accountId).get<AssistantInfo>("/api/assistant/config")) });
  // The TV (NAS 0.16+): administrators set it up; the other accounts see
  // it when an administrator allowed them its remote.
  const tv = useQuery({ ...opts, queryKey: ["feature", "tv", accountId, isAdmin], queryFn: () => quiet(nas(accountId).get<unknown>(isAdmin ? "/api/system/hdmi" : "/api/hdmi/now")) });
  const ready = !!assistant.data?.providers?.some((p) => p.ready);
  return {
    cinema: !!cinema.data && ((cinema.data.items ?? []).length > 0 || isAdmin),
    music: !!music.data?.installed && (music.data.albums.length > 0 || isAdmin),
    assistant: !!assistant.data && (ready || isAdmin),
    tv: !!tv.data,
  };
}
