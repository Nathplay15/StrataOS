import { useEffect, useState, type ReactNode } from "react";
import { AppWindow, LayoutGrid, LayoutPanelLeft, Search, Sparkles, UserCircle } from "lucide-react";
import { cx } from "../lib/format";
import { tr } from "../lib/i18n";
import { Button, Modal } from "./ui";

// A short tour of the desktop, shown once right after the first setup (the
// wizard queues it for this tab), and again on demand from the
// getting-started list. Never shown on its own to an existing account, so
// the browser tests and screenshots, which sign in through the API, never
// meet it.

const QUEUE_KEY = "strata-desktop-tour";
const EVENT = "strata:desktop-tour";
let mounted = 0;

/** Asks the desktop to show its tour when it opens (end of the first setup). */
export function queueDesktopTour() {
  try { sessionStorage.setItem(QUEUE_KEY, "1"); } catch { /* private mode */ }
}

/** Opens the tour now; false when no desktop is shown. */
export function openDesktopTour(): boolean {
  if (!mounted) return false;
  window.dispatchEvent(new Event(EVENT));
  return true;
}

/** True while a desktop that can show the tour is on screen. */
export const desktopTourAvailable = () => mounted > 0;

function takeQueued(): boolean {
  try {
    if (sessionStorage.getItem(QUEUE_KEY) !== "1") return false;
    sessionStorage.removeItem(QUEUE_KEY);
    return true;
  } catch {
    return false;
  }
}

type Slide = { icon: ReactNode; title: string; text: string };

export function DesktopTour() {
  const [open, setOpen] = useState(false);
  const [i, setI] = useState(0);
  useEffect(() => {
    mounted++;
    if (takeQueued()) { setI(0); setOpen(true); }
    const h = () => { setI(0); setOpen(true); };
    window.addEventListener(EVENT, h);
    return () => { mounted--; window.removeEventListener(EVENT, h); };
  }, []);
  const slides: Slide[] = [
    { icon: <Sparkles size={26} />, title: tr("Welcome to your NAS"), text: tr("Your NAS is ready. Here is a quick look at the desktop: it takes less than a minute.") },
    { icon: <LayoutGrid size={26} />, title: tr("The main menu"), text: tr("The button at the left end of the top bar opens every app, grouped by what they do. Start typing to find an app or a setting.") },
    { icon: <Search size={26} />, title: tr("Search from anywhere"), text: tr("Press Ctrl+K (⌘K on a Mac) to find a file, an app or a setting, wherever you are.") },
    { icon: <AppWindow size={26} />, title: tr("Apps open in windows"), text: tr("Move a window by its title bar and resize it from an edge. Open windows are listed in the top bar, so you can switch between them.") },
    { icon: <LayoutPanelLeft size={26} />, title: tr("Widgets and setup tasks"), text: tr("On the right, widgets show how the NAS is doing. \"Getting started\" lists what is left to set up: each task has a Go button that takes you there.") },
    { icon: <UserCircle size={26} />, title: tr("Your account"), text: tr("Your name, at the right end of the top bar: appearance, language, security, help and sign out. The Help app explains everything step by step.") },
  ];
  const s = slides[i];
  const last = i === slides.length - 1;
  const close = () => setOpen(false);
  return (
    <Modal open={open} onClose={close} title={tr("Tour of the desktop")}
      footer={<>
        {i === 0 ? <Button onClick={close}>{tr("Skip")}</Button> : <Button onClick={() => setI(i - 1)}>{tr("Back")}</Button>}
        <Button variant="primary" data-tour-next onClick={() => (last ? close() : setI(i + 1))}>{i === 0 ? tr("Start") : last ? tr("Done") : tr("Next")}</Button>
      </>}>
      <div data-desktop-tour className="flex flex-col items-center px-2 py-3 text-center">
        <span className="mb-4 flex h-16 w-16 items-center justify-center rounded-2xl bg-accent-soft text-accent" aria-hidden>{s.icon}</span>
        <h3 className="text-[17px] font-semibold" aria-live="polite">{s.title}</h3>
        <p className="mt-2 max-w-[420px] text-[13.5px] text-muted">{s.text}</p>
        <div className="mt-5 flex gap-1.5" aria-label={tr("Step {0} of {1}", i + 1, slides.length)} role="img">
          {slides.map((x, j) => <span key={x.title} className={cx("h-1.5 rounded-full transition-all", j === i ? "w-5 bg-accent" : "w-1.5 bg-line")} />)}
        </div>
      </div>
    </Modal>
  );
}
