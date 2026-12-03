import { useState, type ReactNode } from "react";
import { tr } from "../lib/i18n";
import { Button } from "./ui";

// A feature that needs an account elsewhere (Telegram, TMDB, OpenSubtitles,
// an identity provider, a cloud storage…): until it is set up, one plain
// sentence says what it brings and "Set up" shows the steps, numbered, above
// the fields. Once set up, the fields show as usual.

export function SetupSteps({ steps }: { steps: ReactNode[] }) {
  return (
    <ol className="space-y-2">
      {steps.map((s, i) => (
        <li key={i} className="flex gap-2.5 text-[13px]">
          <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-accent-soft text-[11.5px] font-semibold text-accent" aria-hidden>{i + 1}</span>
          <span className="min-w-0 flex-1">{s}</span>
        </li>
      ))}
    </ol>
  );
}

export function SetupGuide({ configured, benefit, steps, label, initiallyOpen, children }: { configured: boolean; benefit: ReactNode; steps: ReactNode[]; label?: string; initiallyOpen?: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(!!initiallyOpen);
  if (configured) return <>{children}</>;
  if (!open) {
    return (
      <div className="flex flex-wrap items-center gap-3">
        <p className="min-w-0 flex-1 text-[13px]">{benefit}</p>
        <Button variant="primary" onClick={() => setOpen(true)}>{label ?? tr("Set up")}</Button>
      </div>
    );
  }
  return (
    <div className="space-y-4">
      <p className="text-[13px]">{benefit}</p>
      <SetupSteps steps={steps} />
      <div className="border-t border-line pt-4">{children}</div>
    </div>
  );
}
