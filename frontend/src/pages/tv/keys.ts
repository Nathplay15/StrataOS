import { useEffect, useRef } from "react";

// The TV menu is driven by keys from everywhere: the TV's own remote
// (HDMI-CEC, read by the NAS and sent like the phone remote's), the phone
// remote, Bluetooth remotes and keyboards (keyboard events), gamepads
// (Gamepad API, turned into keyboard events below). Every view reads them as
// the same short names.
export type TvKey = "up" | "down" | "left" | "right" | "ok" | "back" | "home" | "play" | "pause" | "playpause" | "stop" | "next" | "prev" | "rewind" | "forward" | string;

/** The keyboard key a remote key (phone remote, HDMI-CEC) is replayed as. */
export const remoteKeyEvent: Record<string, string> = {
  up: "ArrowUp", down: "ArrowDown", left: "ArrowLeft", right: "ArrowRight", ok: "Enter", back: "Escape", home: "BrowserHome",
  play: "MediaPlay", pause: "MediaPause", playpause: "MediaPlayPause", stop: "MediaStop", next: "MediaTrackNext", prev: "MediaTrackPrevious",
  rewind: "MediaRewind", forward: "MediaFastForward",
  volumeup: "AudioVolumeUp", volumedown: "AudioVolumeDown", mute: "AudioVolumeMute",
  0: "0", 1: "1", 2: "2", 3: "3", 4: "4", 5: "5", 6: "6", 7: "7", 8: "8", 9: "9",
};

/** The short name of a keyboard event ("" when it is not a menu key). */
export function tvKey(key: string): TvKey {
  switch (key) {
    case "ArrowUp": return "up";
    case "ArrowDown": return "down";
    case "ArrowLeft": return "left";
    case "ArrowRight": return "right";
    case "Enter": case " ": case "Select": return "ok";
    case "Escape": case "BrowserBack": case "GoBack": case "Backspace": return "back";
    case "BrowserHome": case "Home": case "ContextMenu": return "home";
    case "MediaPlayPause": return "playpause";
    case "MediaPlay": return "play";
    case "MediaPause": return "pause";
    case "MediaStop": return "stop";
    case "MediaTrackNext": return "next";
    case "MediaTrackPrevious": return "prev";
    case "MediaRewind": return "rewind";
    case "MediaFastForward": return "forward";
  }
  return /^[0-9]$/.test(key) ? key : "";
}

/** A dialog of the interface (Modal) is open: it takes the keys. */
export const dialogOpen = () => !!document.querySelector('[class*="z-[9500]"]');

const typing = () => {
  const ae = document.activeElement;
  return !!ae && (ae.tagName === "INPUT" || ae.tagName === "TEXTAREA" || ae.tagName === "SELECT" || (ae as HTMLElement).isContentEditable);
};

/** Calls handler with the menu keys while active (not while a dialog is
 * open or a field is being typed in). handler returns true when it used the
 * key (its default action is then prevented). */
export function useTvKeys(handler: (k: TvKey) => boolean | void, active = true) {
  const ref = useRef(handler);
  ref.current = handler;
  useEffect(() => {
    if (!active) return;
    const h = (e: KeyboardEvent) => {
      const k = tvKey(e.key);
      if (!k || dialogOpen() || (typing() && k !== "back")) return;
      if (ref.current(k)) e.preventDefault();
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, [active]);
}

const press = (key: string) => window.dispatchEvent(new KeyboardEvent("keydown", { key }));

/** Gamepads: D-pad and left stick = arrows, A = OK, B = back, Start =
 * play/pause, L/R = previous/next shelf of the cinema. */
export function useGamepadKeys() {
  useEffect(() => {
    let raf = 0;
    const prev: boolean[] = [];
    let stick = "";
    const buttons: [number, string][] = [[12, "ArrowUp"], [13, "ArrowDown"], [14, "ArrowLeft"], [15, "ArrowRight"], [0, "Enter"], [1, "Escape"], [9, "MediaPlayPause"], [8, "BrowserHome"], [4, "r"], [5, "l"]];
    const loop = () => {
      const gp = Array.from(navigator.getGamepads?.() ?? []).find((g) => !!g);
      if (gp) {
        const b = gp.buttons.map((x) => x.pressed);
        for (const [i, key] of buttons) if (b[i] && !prev[i]) press(key);
        prev.length = 0;
        prev.push(...b);
        const [x = 0, y = 0] = gp.axes;
        const dir = Math.abs(x) > 0.6 ? (x > 0 ? "ArrowRight" : "ArrowLeft") : Math.abs(y) > 0.6 ? (y > 0 ? "ArrowDown" : "ArrowUp") : "";
        if (dir && dir !== stick) press(dir);
        stick = dir;
      }
      raf = requestAnimationFrame(loop);
    };
    raf = requestAnimationFrame(loop);
    return () => cancelAnimationFrame(raf);
  }, []);
}

/** Moves a selection in a grid of cols columns and n items. */
export function gridMove(i: number, k: TvKey, cols: number, n: number): number {
  if (!n) return 0;
  switch (k) {
    case "left": return Math.max(0, i - 1);
    case "right": return Math.min(n - 1, i + 1);
    case "up": return i - cols >= 0 ? i - cols : i;
    case "down": return Math.min(n - 1, i + cols);
  }
  return i;
}
