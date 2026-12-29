// The empty folder: our own simple drawing (an open folder with a few
// sparkles), what can be done, and a "Create folder" button when allowed.
import type { ReactNode } from "react";

export function EmptyFolderArt({ size = 132 }: { size?: number }) {
  return (
    <svg width={size} height={size * 0.75} viewBox="0 0 160 120" fill="none" aria-hidden data-empty-art>
      <ellipse cx="80" cy="108" rx="56" ry="6" fill="currentColor" className="text-line" opacity="0.7" />
      <path d="M30 34a6 6 0 0 1 6-6h24l8 8h56a6 6 0 0 1 6 6v54a6 6 0 0 1-6 6H36a6 6 0 0 1-6-6z" className="fill-accent" opacity="0.18" />
      <path d="M30 34a6 6 0 0 1 6-6h24l8 8h56a6 6 0 0 1 6 6v54a6 6 0 0 1-6 6H36a6 6 0 0 1-6-6z" className="stroke-accent" strokeWidth="2.5" strokeLinejoin="round" opacity="0.55" />
      <path d="M24 54a5 5 0 0 1 5-6h102a5 5 0 0 1 5 6l-7 42a6 6 0 0 1-6 6H37a6 6 0 0 1-6-6z" className="fill-accent" opacity="0.32" />
      <path d="M24 54a5 5 0 0 1 5-6h102a5 5 0 0 1 5 6l-7 42a6 6 0 0 1-6 6H37a6 6 0 0 1-6-6z" className="stroke-accent" strokeWidth="2.5" strokeLinejoin="round" />
      <path d="M68 74h24" className="stroke-accent" strokeWidth="3" strokeLinecap="round" opacity="0.6" />
      <g className="stroke-warn" strokeWidth="2.5" strokeLinecap="round">
        <path d="M128 14v10M123 19h10" />
        <path d="M20 22v7M16.5 25.5h7" opacity="0.7" />
        <path d="M142 46v6M139 49h6" opacity="0.6" />
      </g>
    </svg>
  );
}

export function EmptyFolder({ title, text, actions }: { title: string; text?: string; actions?: ReactNode }) {
  return (
    <div data-empty-folder className="flex flex-col items-center justify-center gap-2 px-4 py-10 text-center">
      <EmptyFolderArt />
      <div className="mt-1 font-medium">{title}</div>
      {text && <div className="max-w-md text-[13px] text-muted">{text}</div>}
      {actions && <div className="mt-3 flex flex-wrap justify-center gap-2">{actions}</div>}
    </div>
  );
}
