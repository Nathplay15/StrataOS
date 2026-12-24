import { tr } from "../lib/i18n";

// Built-in wallpapers: CSS gradients and one small inline SVG, nothing to
// download. Their ids are checked by the server (api/h_desktop.go).

// Layered hills, like the strata of the logo.
const strataSVG = `<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1600 900' preserveAspectRatio='xMidYMid slice'>
<defs><linearGradient id='s' x1='0' y1='0' x2='0' y2='1'><stop offset='0' stop-color='#1e293b'/><stop offset='1' stop-color='#0f172a'/></linearGradient></defs>
<rect width='1600' height='900' fill='url(#s)'/>
<path d='M0 520 C300 440 520 600 820 520 S1350 420 1600 500 V900 H0Z' fill='#334155' opacity='.55'/>
<path d='M0 620 C260 560 560 700 900 620 S1380 560 1600 640 V900 H0Z' fill='#475569' opacity='.5'/>
<path d='M0 720 C340 660 620 790 960 720 S1400 680 1600 740 V900 H0Z' fill='#6366f1' opacity='.35'/>
<path d='M0 810 C380 770 700 860 1040 800 S1440 790 1600 830 V900 H0Z' fill='#0ea5e9' opacity='.3'/>
</svg>`;

// Morning haze over rolling hills (in-house drawing).
const mistSVG = `<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1600 900' preserveAspectRatio='xMidYMid slice'>
<defs><linearGradient id='k' x1='0' y1='0' x2='0' y2='1'><stop offset='0' stop-color='#6f8fbf'/><stop offset='.55' stop-color='#b7c8e3'/><stop offset='1' stop-color='#e4ebf5'/></linearGradient>
<radialGradient id='u' cx='.72' cy='.32' r='.35'><stop offset='0' stop-color='#fff7e6' stop-opacity='.9'/><stop offset='1' stop-color='#fff7e6' stop-opacity='0'/></radialGradient></defs>
<rect width='1600' height='900' fill='url(#k)'/><rect width='1600' height='900' fill='url(#u)'/>
<path d='M0 560 C220 500 420 540 640 500 S1080 430 1300 470 S1520 520 1600 500 V900 H0Z' fill='#8ea6cf' opacity='.75'/>
<path d='M0 640 C260 590 480 650 760 610 S1220 560 1600 620 V900 H0Z' fill='#6684b8'/>
<path d='M0 730 C300 690 560 760 880 720 S1360 680 1600 720 V900 H0Z' fill='#4b6aa1'/>
<path d='M0 820 C340 790 700 850 1040 810 S1440 800 1600 820 V900 H0Z' fill='#34528a'/>
</svg>`;

// Warm dunes at dusk (in-house drawing).
const dunesSVG = `<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1600 900' preserveAspectRatio='xMidYMid slice'>
<defs><linearGradient id='k' x1='0' y1='0' x2='0' y2='1'><stop offset='0' stop-color='#3b2f63'/><stop offset='.5' stop-color='#c9706a'/><stop offset='1' stop-color='#f2b880'/></linearGradient></defs>
<rect width='1600' height='900' fill='url(#k)'/>
<circle cx='1180' cy='470' r='90' fill='#ffd9a0' opacity='.85'/>
<path d='M0 600 C300 520 520 640 860 570 S1380 520 1600 590 V900 H0Z' fill='#b85f5a'/>
<path d='M0 700 C360 630 700 760 1040 680 S1460 660 1600 700 V900 H0Z' fill='#8f4651'/>
<path d='M0 800 C420 760 760 860 1160 790 S1500 800 1600 810 V900 H0Z' fill='#5e3047'/>
</svg>`;

// Lagoon seen from above: deep water and soft light bands (in-house drawing).
const lagoonSVG = `<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1600 900' preserveAspectRatio='xMidYMid slice'>
<defs><linearGradient id='k' x1='0' y1='0' x2='1' y2='1'><stop offset='0' stop-color='#0b3a4a'/><stop offset='.6' stop-color='#0f6b78'/><stop offset='1' stop-color='#17a2a0'/></linearGradient>
<radialGradient id='l' cx='.2' cy='.15' r='.6'><stop offset='0' stop-color='#5eead4' stop-opacity='.45'/><stop offset='1' stop-color='#5eead4' stop-opacity='0'/></radialGradient></defs>
<rect width='1600' height='900' fill='url(#k)'/><rect width='1600' height='900' fill='url(#l)'/>
<path d='M-50 300 C300 220 600 380 950 300 S1500 220 1700 280' stroke='#99f6e4' stroke-opacity='.18' stroke-width='60' fill='none'/>
<path d='M-50 520 C320 440 640 600 1000 520 S1520 450 1700 500' stroke='#ccfbf1' stroke-opacity='.12' stroke-width='90' fill='none'/>
<path d='M-50 740 C360 680 700 800 1060 730 S1540 690 1700 720' stroke='#99f6e4' stroke-opacity='.1' stroke-width='120' fill='none'/>
</svg>`;

const svgCSS = (svg: string, base: string) => `url("data:image/svg+xml,${encodeURIComponent(svg)}") center / cover no-repeat, ${base}`;

export const WALLPAPERS: Record<string, { label: string; css: string }> = {
  aurora: { label: tr("Dawn"), css: "radial-gradient(1200px 700px at 15% 10%, #3b4cca 0%, transparent 60%), radial-gradient(900px 600px at 85% 30%, #0e7490 0%, transparent 55%), radial-gradient(1000px 800px at 60% 100%, #7c3aed 0%, transparent 60%), #0b1022" },
  dusk: { label: tr("Dusk"), css: "radial-gradient(1100px 700px at 80% 0%, #f97316 0%, transparent 55%), radial-gradient(1000px 700px at 10% 90%, #be185d 0%, transparent 55%), linear-gradient(160deg, #1e1b4b, #0f172a)" },
  ocean: { label: tr("Ocean"), css: "radial-gradient(1200px 800px at 50% -10%, #38bdf8 0%, transparent 55%), radial-gradient(900px 700px at 0% 100%, #0f766e 0%, transparent 60%), linear-gradient(180deg, #0c4a6e, #082f49)" },
  forest: { label: tr("Forest"), css: "radial-gradient(1000px 700px at 20% 20%, #16a34a 0%, transparent 55%), radial-gradient(900px 700px at 90% 80%, #0f766e 0%, transparent 55%), linear-gradient(160deg, #052e16, #022c22)" },
  graphite: { label: tr("Graphite"), css: "radial-gradient(1000px 700px at 70% 20%, #334155 0%, transparent 60%), linear-gradient(160deg, #111827, #030712)" },
  strata: { label: tr("Strata"), css: svgCSS(strataSVG, "#0f172a") },
  mist: { label: tr("Haze"), css: svgCSS(mistSVG, "#6f8fbf") },
  dunes: { label: tr("Dunes"), css: svgCSS(dunesSVG, "#8f4651") },
  lagoon: { label: tr("Lagoon"), css: svgCSS(lagoonSVG, "#0f6b78") },
};

/** How an uploaded image fills the screen ("" = fill). */
export const WALLPAPER_FITS: { id: string; label: string }[] = [
  { id: "", label: tr("Fill") },
  { id: "fit", label: tr("Fit") },
  { id: "center", label: tr("Center") },
];

export const DEFAULT_WALLPAPER = "aurora";

/** CSS background of a wallpaper choice ("custom" = the image uploaded by the user). */
export function wallpaperCSS(id: string, customVersion?: number, fit?: string): string {
  const size = fit === "fit" ? "contain" : fit === "center" ? "auto" : "cover";
  if (id === "custom" && customVersion) return `url("/api/me/wallpaper?v=${customVersion}") center / ${size} no-repeat, #0b1022`;
  return (WALLPAPERS[id] ?? WALLPAPERS[DEFAULT_WALLPAPER]).css;
}

/** Wallpaper chosen before it was kept on the NAS (this browser only). */
export function legacyWallpaper(): string {
  try {
    return localStorage.getItem("strata-wallpaper") ?? "";
  } catch {
    return "";
  }
}
