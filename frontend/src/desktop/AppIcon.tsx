import type { AppDef } from "./appTypes";

/**
 * The icon of an app (desktop, launcher, top bar): a rounded square with the
 * app's two colours, a soft light from the top and the app's glyph.
 */
export function AppIcon({ app, size = 56 }: { app: Pick<AppDef, "icon" | "colors">; size?: number }) {
  const I = app.icon;
  const [a, b] = app.colors;
  const small = size < 32;
  return (
    <div
      aria-hidden
      className="relative flex shrink-0 items-center justify-center overflow-hidden text-white"
      style={{
        width: size,
        height: size,
        borderRadius: size * 0.28,
        background: `linear-gradient(160deg, ${a} 0%, ${b} 100%)`,
        boxShadow: small ? undefined : `0 ${size * 0.08}px ${size * 0.22}px -${size * 0.08}px ${b}, inset 0 1px 0 rgba(255,255,255,0.35), inset 0 -${size * 0.04}px ${size * 0.1}px rgba(0,0,0,0.12)`,
      }}
    >
      {/* Light from the top: the upper half a little brighter. */}
      <span className="pointer-events-none absolute inset-x-0 top-0 h-1/2" style={{ background: "linear-gradient(180deg, rgba(255,255,255,0.28), rgba(255,255,255,0))" }} />
      <I size={size * 0.5} strokeWidth={small ? 2 : 1.8} className="relative drop-shadow-[0_1px_1px_rgba(0,0,0,0.18)]" />
    </div>
  );
}
