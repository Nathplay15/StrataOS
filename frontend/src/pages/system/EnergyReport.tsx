import { useQuery } from "@tanstack/react-query";
import { BarChart3 } from "lucide-react";
import { api } from "../../lib/api";
import { num } from "../../lib/format";
import { locale, tr } from "../../lib/i18n";
import { Card, Field, Input, Select, Spinner, Switch } from "../../components/ui";

// Monthly energy report (0.19.1): energy used each month, measured or
// estimated, and its cost with the price per kWh (api/energy_report.go).

export type Month = { month: string; days: number; kwh: number; watts: number; cost: number; source: "measured" | "typical" | "estimated"; coverage?: number };
type Report = { report: Month; months: Month[]; estimate: number; price: number; currency: string; typicalWatts: number; now: number; reportOff: boolean };
export type ReportSettings = { price?: number; currency?: string; typicalWatts?: number; reportOff?: boolean };

const currencies = ["€", "$", "£", "CHF", "¥", "R$", "kr", "zł"];

/** An amount with its symbol, written like the notification does (api: energy.Money). */
export function money(v: number, cur: string): string {
  const n = num(v, 2);
  return ["$", "£", "R$", "US$"].includes(cur) ? `${cur}${n}` : `${n} ${cur}`;
}

const monthName = (m: string, long = false) => {
  const [y, mo] = m.split("-").map(Number);
  return new Intl.DateTimeFormat(locale, { month: long ? "long" : "short", ...(long ? { year: "numeric" } : {}) }).format(new Date(y, mo - 1, 15));
};

const cap = (s: string) => s.charAt(0).toLocaleUpperCase(locale) + s.slice(1);

export const sourceText = (m: Month) => ({
  measured: tr("Measured by the NAS"),
  typical: tr("From the typical power you entered"),
  estimated: tr("Estimated from the disks of the NAS"),
}[m.source]);

export default function EnergyReport({ settings, onChange }: { settings: ReportSettings; onChange: (s: ReportSettings) => void }) {
  const q = useQuery({ queryKey: ["energy-report"], queryFn: () => api.get<Report>("/api/energy/report"), refetchInterval: 300000 });
  const d = q.data;
  const cur = settings.currency || d?.currency || "€";
  const months = (d?.months ?? []).filter((m) => m.days > 0);
  const top = Math.max(0.001, ...months.map((m) => m.kwh));
  const r = d?.report;
  return (
    <Card id="energy-report" title={<span className="flex items-center gap-2"><BarChart3 size={16} />{tr("Energy report")}</span>}>
      {!d || !r ? <Spinner /> : (
        <div className="space-y-4">
          <div className="flex flex-wrap items-end gap-x-6 gap-y-2">
            <div>
              <div className="text-muted text-[12px]">{tr("{0} so far", cap(monthName(r.month, true)))}</div>
              <div className="text-[20px] font-semibold">{tr("{0} kWh", num(r.kwh, 1))}</div>
            </div>
            {(settings.price ?? 0) > 0 && <div>
              <div className="text-muted text-[12px]">{tr("Cost")}</div>
              <div className="text-[20px] font-semibold">{money(r.kwh * (settings.price ?? 0), cur)}</div>
            </div>}
            <div>
              <div className="text-muted text-[12px]">{tr("Average power")}</div>
              <div className="text-[20px] font-semibold">{tr("{0} W", Math.round(r.watts))}</div>
            </div>
          </div>
          <p className="text-muted text-[12px]">{sourceText(r)}{r.source === "estimated" && ` — ${tr("enter the power measured with a plug meter for a better figure.")}`}</p>
          {months.length > 1 && (
            <div className="flex h-28 items-end gap-1.5" role="img" aria-label={tr("Energy used each month")}>
              {months.map((m) => (
                <div key={m.month} className="flex flex-1 flex-col items-center gap-1" title={`${monthName(m.month, true)}: ${tr("{0} kWh", num(m.kwh, 1))}${(settings.price ?? 0) > 0 ? ` · ${money(m.kwh * (settings.price ?? 0), cur)}` : ""}`}>
                  <div className={`w-full rounded-t ${m.source === "measured" ? "bg-accent" : "bg-accent/40"}`} style={{ height: `${Math.max(3, (m.kwh / top) * 90)}px` }} />
                  <span className="text-muted text-[10.5px] capitalize">{monthName(m.month)}</span>
                </div>
              ))}
            </div>
          )}
          <div className="grid gap-4 border-t border-line pt-4 sm:grid-cols-3">
            <Field label={tr("Price of a kWh")}>
              <div className="flex gap-2">
                <Input type="number" min={0} step={0.01} inputMode="decimal" placeholder="0.25" value={settings.price || ""} onChange={(e) => onChange({ ...settings, price: Math.max(0, +e.target.value || 0) })} />
                <Select className="!w-20" value={cur} onChange={(e) => onChange({ ...settings, currency: e.target.value })} aria-label={tr("Currency")}>
                  {currencies.map((c) => <option key={c} value={c}>{c}</option>)}
                </Select>
              </div>
            </Field>
            <Field label={tr("Typical power (optional)")} hint={tr("Used when the NAS cannot measure it. Estimate: {0} W.", Math.round(d.estimate))}>
              <Input type="number" min={0} step={1} inputMode="numeric" placeholder={String(Math.round(d.estimate))} value={settings.typicalWatts || ""} onChange={(e) => onChange({ ...settings, typicalWatts: Math.max(0, +e.target.value || 0) })} />
            </Field>
            <div className="self-center">
              <Switch checked={!settings.reportOff} onChange={(v) => onChange({ ...settings, reportOff: !v })} label={tr("Monthly notification")} hint={tr("On the 1st, the energy used the month before.")} />
            </div>
          </div>
        </div>
      )}
    </Card>
  );
}
