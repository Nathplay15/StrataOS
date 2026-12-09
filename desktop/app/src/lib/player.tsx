// The music player of the app: one <audio> for the whole window, so the
// music goes on from page to page and the tray's mini player (play/pause,
// next) drives it. The songs come from the NAS of the account that started
// them, through the agent (/api/files/play, the account's own rights).
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { nasURL } from "./agent";

export interface Song {
  id: string;
  title: string;
  artist: string;
  album: string;
  albumId?: string;
  duration: number;
  path: string;
}

interface Player {
  queue: Song[];
  index: number;
  current: Song | undefined;
  account: string;
  playing: boolean;
  time: number;
  duration: number;
  play: (account: string, songs: Song[], index?: number) => void;
  toggle: () => void;
  next: () => void;
  prev: () => void;
  seek: (t: number) => void;
  stop: () => void;
}

const Ctx = createContext<Player | null>(null);

/** The player (outside the provider: a player that plays nothing). */
export function usePlayer(): Player {
  const p = useContext(Ctx);
  if (!p) throw new Error("PlayerProvider missing");
  return p;
}

export function PlayerProvider({ children }: { children: ReactNode }) {
  const audio = useRef<HTMLAudioElement | null>(null);
  if (!audio.current && typeof Audio !== "undefined") audio.current = new Audio();
  const [queue, setQueue] = useState<Song[]>([]);
  const [index, setIndex] = useState(0);
  const [account, setAccount] = useState("");
  const [playing, setPlaying] = useState(false);
  const [time, setTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const current = queue[index];

  const load = useCallback((acc: string, s: Song | undefined) => {
    const a = audio.current;
    if (!a) return;
    if (!s) {
      a.pause();
      a.removeAttribute("src");
      a.load();
      return;
    }
    a.src = nasURL(acc, "/api/files/play", { path: s.path });
    void a.play().catch(() => setPlaying(false));
  }, []);

  const go = useCallback((i: number) => {
    if (i < 0 || i >= queue.length) {
      setPlaying(false);
      audio.current?.pause();
      return;
    }
    setIndex(i);
    load(account, queue[i]);
  }, [queue, account, load]);

  useEffect(() => {
    const a = audio.current;
    if (!a) return;
    const on = () => setPlaying(true);
    const off = () => setPlaying(false);
    const tick = () => {
      setTime(a.currentTime);
      setDuration(isFinite(a.duration) ? a.duration : 0);
    };
    a.addEventListener("play", on);
    a.addEventListener("pause", off);
    a.addEventListener("timeupdate", tick);
    a.addEventListener("loadedmetadata", tick);
    return () => {
      a.removeEventListener("play", on);
      a.removeEventListener("pause", off);
      a.removeEventListener("timeupdate", tick);
      a.removeEventListener("loadedmetadata", tick);
    };
  }, []);

  // The next song when one ends (the handler sees the current queue).
  const nextRef = useRef(() => {});
  nextRef.current = () => go(index + 1);
  useEffect(() => {
    const a = audio.current;
    if (!a) return;
    const ended = () => nextRef.current();
    a.addEventListener("ended", ended);
    return () => a.removeEventListener("ended", ended);
  }, []);

  const value = useMemo<Player>(() => ({
    queue, index, current, account, playing, time, duration,
    play: (acc, songs, i = 0) => {
      setQueue(songs);
      setAccount(acc);
      setIndex(i);
      load(acc, songs[i]);
    },
    toggle: () => {
      const a = audio.current;
      if (!a || !current) return;
      if (a.paused) void a.play().catch(() => {});
      else a.pause();
    },
    next: () => go(index + 1),
    prev: () => {
      const a = audio.current;
      if (a && a.currentTime > 4) a.currentTime = 0;
      else go(Math.max(0, index - 1));
    },
    seek: (t) => {
      if (audio.current) audio.current.currentTime = t;
    },
    stop: () => {
      setQueue([]);
      setIndex(0);
      load("", undefined);
      setPlaying(false);
    },
  }), [queue, index, current, account, playing, time, duration, go, load]);
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}
