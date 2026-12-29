import { useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { BookOpen, Lightbulb } from "lucide-react";
import { api } from "../lib/api";
import { tr } from "../lib/i18n";
import { cx } from "../lib/format";
import { guessOs, type Os } from "../lib/osGuess";
import type { ConnectInfo, ServiceAddress } from "../lib/serviceAddresses";
import { Address } from "./ConnectShare";
import { Card, Spinner } from "./ui";

// The two help blocks under a settings page of the Control Panel (file
// sharing protocols, remote access, network name…): "What it does" in plain
// words, and "How to use it" with the real addresses of this NAS (each with
// a copy button) and short steps per system. The system of the visitor is
// shown first.

export type OsSteps = Partial<Record<Os, string[]>>;

/** The addresses of the NAS on the local network (GET /api/connect). */
export function useConnectInfo() {
  return useQuery({ queryKey: ["connect"], queryFn: () => api.get<ConnectInfo>("/api/connect"), staleTime: 60_000 });
}

const osLabel = (o: Os) => ({ windows: tr("Windows"), mac: tr("macOS"), linux: tr("Linux"), phone: tr("Phone or tablet") }[o]);
const OSES: Os[] = ["windows", "mac", "linux", "phone"];

/** Steps for each system, the visitor's own first. */
export function OsStepTabs({ steps }: { steps: OsSteps }) {
  const list = OSES.filter((o) => steps[o]?.length);
  const guess = guessOs(typeof navigator === "undefined" ? "" : navigator.userAgent);
  const [os, setOs] = useState<Os>(list.includes(guess) ? guess : list[0]);
  if (!list.length) return null;
  const cur = list.includes(os) ? os : list[0];
  return (
    <div>
      <div role="tablist" aria-label={tr("Your system")} className="mb-2 flex flex-wrap gap-1">
        {list.map((o) => (
          <button key={o} type="button" role="tab" aria-selected={cur === o} onClick={() => setOs(o)}
            className={cx("rounded-lg px-2.5 py-1 text-[12.5px] font-medium", cur === o ? "bg-accent-soft text-accent" : "text-muted hover:bg-panel-2 hover:text-fg")}>
            {osLabel(o)}
          </button>
        ))}
      </div>
      <ol role="tabpanel" className="list-decimal space-y-1 pl-5 text-[12.5px] text-muted">
        {steps[cur]!.map((s) => <li key={s}>{s}</li>)}
      </ol>
    </div>
  );
}

/** "What it does" and "How to use it". addresses: undefined while they load. */
export function ServiceHelp({ id, what, addresses, steps, note, off }: {
  id: string;
  /** What the service does, in one or two plain sentences. */
  what: ReactNode;
  addresses?: ServiceAddress[];
  steps?: OsSteps;
  /** A last line under the steps (limits, a tip). */
  note?: ReactNode;
  /** The service is turned off: the addresses work once it is on. */
  off?: boolean;
}) {
  return (
    <div className="@container mt-5" data-service-help={id}>
      <div className="grid gap-5 @3xl:grid-cols-[2fr_3fr]">
        <Card title={<span className="flex items-center gap-2"><Lightbulb size={16} className="text-accent" />{tr("What it does")}</span>}>
          <div className="space-y-2 text-[13px] text-muted">{what}</div>
        </Card>
        <Card title={<span className="flex items-center gap-2"><BookOpen size={16} className="text-accent" />{tr("How to use it")}</span>}>
          <div className="space-y-4 text-[13px]">
            {off && <p className="text-[12.5px] text-warn">{tr("Turn it on above and apply: these addresses work once it is on.")}</p>}
            {addresses === undefined ? <Spinner /> : addresses.length > 0 && (
              <div className="space-y-2">
                {addresses.map((a) => (
                  <div key={a.value}>
                    <div className="mb-1 text-[12px] text-muted">{a.label}</div>
                    <Address text={a.value} />
                  </div>
                ))}
              </div>
            )}
            {steps && <OsStepTabs steps={steps} />}
            {note && <p className="text-[12px] text-muted">{note}</p>}
          </div>
        </Card>
      </div>
    </div>
  );
}
