import type { AppDef } from "./appTypes";

/** The coloured rounded-square icon of an app (desktop, launcher, taskbar). */
export function AppIcon({ app, size = 56 }: { app: AppDef; size?: number }) {
  const I = app.icon;
  return (
    <div
      className="flex shrink-0 items-center justify-center text-white shadow-lg"
      style={{ width: size, height: size, borderRadius: size * 0.26, background: `linear-gradient(145deg, ${app.colors[0]}, ${app.colors[1]})`, boxShadow: `0 6px 18px -6px ${app.colors[1]}` }}
    >
      <I size={size * 0.5} strokeWidth={1.8} />
    </div>
  );
}
