import { useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Eye, FileUp, Play, ShieldCheck } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { useJobs } from "../../lib/jobs";
import { Badge, Button, Card, ErrorBox, Field, Notice, Select, useUI } from "../../components/ui";
import { srv, tr } from "../../lib/i18n";

// DSM/TrueNAS import wizard: load a CSV export of the users or the shared
// folders, preview it, dry-run the validation, then import (a job runs the
// creations and logs each row).

type Kind = "users" | "shares";
type PlanRow = { row: Record<string, any>; action: "create" | "skip" | "error"; note?: string };
type Plan = { kind: Kind; rows: PlanRow[]; warnings?: string[]; created: number; skipped: number; errors: number };
type Preview = { kind: Kind; rows: Record<string, any>[]; warnings?: string[] };

const actionTone = (a: string) => (a === "create" ? "ok" : a === "skip" ? "neutral" : "danger");
const actionLabel = (a: string) => (a === "create" ? tr("Create") : a === "skip" ? tr("Skip") : tr("Error"));

function rowSummary(kind: Kind, row: Record<string, any>) {
  if (kind === "users") {
    return (
      <>
        <b>{row.username}</b>
        {row.fullName && <span className="text-muted"> · {row.fullName}</span>}
        {row.email && <span className="text-muted"> · {row.email}</span>}
        {row.groups?.length > 0 && <span className="text-muted"> · {tr("Groups")}: {row.groups.join(", ")}</span>}
        {row.disabled && <span className="text-muted"> · {tr("(disabled)")}</span>}
        {row.password && <span className="text-muted"> · {tr("Password")}: ********</span>}
      </>
    );
  }
  const acl = row.acl ? Object.entries(row.acl).map(([k, v]) => `${k}:${v}`).join(" ") : "";
  return (
    <>
      <b>{row.name}</b>
      {row.path && <span className="text-muted"> · {row.path}</span>}
      {row.description && <span className="text-muted"> · {row.description}</span>}
      {acl && <span className="mono text-muted text-[11.5px]"> · {acl}</span>}
    </>
  );
}

export function NASImport() {
  const qc = useQueryClient();
  const { toast } = useUI();
  const { track } = useJobs();
  const [kind, setKind] = useState<Kind>("users");
  const [csv, setCsv] = useState("");
  const [plan, setPlan] = useState<Plan | null>(null);
  const [preview, setPreview] = useState<Preview | null>(null);
  const [warnings, setWarnings] = useState<string[]>([]);
  const fileRef = useRef<HTMLInputElement>(null);
  // Shared folders whose DSM/TrueNAS path means nothing here are created in
  // this volume ("" = the first one).
  const [volume, setVolume] = useState("");
  const locations = useQuery({ queryKey: ["locations"], queryFn: () => api.get<{ path: string; label: string; free: number }[]>("/api/storage/locations"), enabled: kind === "shares" });

  const parse = useAction(() => api.post<Preview>("/api/migrate/nas/parse", { kind, csv }), {
    onDone: (r) => {
      setWarnings(r.warnings ?? []);
      setPreview(r);
      setPlan(null);
    },
  });
  const dry = useAction(() => api.post<Plan>("/api/migrate/nas/apply", { kind, csv, dryRun: true, volume: kind === "shares" && volume ? volume : undefined }), {
    onDone: (p) => { setPlan(p); setPreview(null); setWarnings(p.warnings ?? []); },
  });
  const apply = useAction(() => api.post<{ plan: Plan; job?: unknown }>("/api/migrate/nas/apply", { kind, csv, volume: kind === "shares" && volume ? volume : undefined }), {
    onDone: (r) => {
      setPlan(r.plan);
      setPreview(null);
      setWarnings(r.plan.warnings ?? []);
      if (r.job) track(r.job);
      toast(tr("Import started as a job — watch it in Jobs"), "ok");
      qc.invalidateQueries({ queryKey: ["users"] });
      qc.invalidateQueries({ queryKey: ["shares"] });
      qc.invalidateQueries({ queryKey: ["jobs"] });
    },
  });
  const busy = parse.isPending || dry.isPending || apply.isPending;
  const err = parse.error || dry.error || apply.error;

  const loadFile = (f: File) => {
    const r = new FileReader();
    r.onload = () => setCsv(String(r.result ?? ""));
    r.readAsText(f);
  };

  return (
    <Card className="mt-6" title={<span className="flex items-center gap-2"><FileUp size={16} />{tr("Import users and shared folders (Synology DSM, TrueNAS)")}</span>}>
      <p className="mb-3 text-muted text-[12.5px]">{tr("Export the user list and the shared-folder list as CSV on the old NAS, then load them here. Nothing is created until you click Import.")}</p>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("Kind of CSV")}>
          <Select value={kind} onChange={(e) => { setKind(e.target.value as Kind); setPlan(null); setPreview(null); setWarnings([]); }}>
            <option value="users">{tr("Users CSV")}</option>
            <option value="shares">{tr("Shared folders CSV")}</option>
          </Select>
        </Field>
        <Field label={tr("File")}>
          <div className="flex items-center gap-2">
            <Button size="sm" variant="secondary" icon={<FileUp size={14} />} onClick={() => fileRef.current?.click()}>{tr("Load a file…")}</Button>
            <input ref={fileRef} type="file" accept=".csv,text/csv,text/plain" className="hidden" onChange={(e) => { const f = e.target.files?.[0]; if (f) loadFile(f); e.target.value = ""; }} />
            <span className="text-muted text-[12px]">{csv ? tr("{0} characters", csv.length) : ""}</span>
          </div>
        </Field>
      </div>
      {kind === "shares" && (
        <Field label={tr("Volume for the shared folders")} className="mt-3" hint={tr("A folder path of the old NAS (/volume1/…, /mnt/pool/…) does not exist here: the shared folder is created in this volume, under its name.")}>
          <Select value={volume} onChange={(e) => { setVolume(e.target.value); setPlan(null); }}>
            <option value="">{tr("First volume")}</option>
            {(locations.data ?? []).map((l) => <option key={l.path} value={l.path}>{l.label} — {l.path}</option>)}
          </Select>
        </Field>
      )}
      <Field label={tr("CSV content")} className="mt-3">
        <textarea className="mono w-full rounded-lg border border-line bg-panel-2 p-2 text-[12px]" rows={6}
          placeholder={tr("Paste the CSV here or load a file…")}
          value={csv} onChange={(e) => { setCsv(e.target.value); setPlan(null); setPreview(null); }} />
      </Field>
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <Button size="sm" variant="secondary" icon={<Eye size={14} />} loading={parse.isPending} disabled={!csv.trim() || busy} onClick={() => parse.mutate()}>{tr("Preview")}</Button>
        <Button size="sm" variant="secondary" icon={<ShieldCheck size={14} />} loading={dry.isPending} disabled={!csv.trim() || busy} onClick={() => dry.mutate()}>{tr("Dry run")}</Button>
        <Button size="sm" variant="primary" icon={<Play size={14} />} loading={apply.isPending} disabled={!csv.trim() || busy} onClick={() => apply.mutate()}>{tr("Import")}</Button>
        {plan && <span className="text-[12.5px] text-muted">{tr("{0} to create, {1} skipped, {2} with errors", plan.created, plan.skipped, plan.errors)}</span>}
      </div>
      <ErrorBox error={err} />
      {warnings.length > 0 && <div className="mt-3 space-y-1">{warnings.map((w, i) => <Notice key={i} tone="warn">{srv(w)}</Notice>)}</div>}
      {preview && preview.rows.length > 0 && (
        <div className="mt-4">
          <div className="mb-2 text-[13px] font-semibold">{tr("Rows found in the CSV")}</div>
          <div className="overflow-x-auto rounded-lg border border-line">
            <table className="table"><thead><tr><th>{tr("Row")}</th></tr></thead><tbody>
              {preview.rows.map((row, i) => <tr key={i}><td className="text-[12.5px]">{rowSummary(preview.kind, row)}</td></tr>)}
            </tbody></table>
          </div>
          <p className="mt-2 text-muted text-[12px]">{tr("Use Dry run to see what would really be created, skipped or refused.")}</p>
        </div>
      )}
      {plan && plan.rows.length > 0 && (
        <div className="mt-4">
          <div className="mb-2 text-[13px] font-semibold">{tr("What will happen")}</div>
          <div className="overflow-x-auto rounded-lg border border-line">
            <table className="table"><thead><tr><th>{tr("Result")}</th><th>{tr("Row")}</th><th>{tr("Note")}</th></tr></thead><tbody>
              {plan.rows.map((r, i) => (
                <tr key={i}>
                  <td className="whitespace-nowrap"><Badge tone={actionTone(r.action)} dot={r.action !== "skip"}>{actionLabel(r.action)}</Badge></td>
                  <td className="text-[12.5px]">{rowSummary(plan.kind, r.row)}</td>
                  <td className="max-w-[320px] break-words text-muted text-[12px]">{r.note ? srv(r.note) : ""}</td>
                </tr>
              ))}
            </tbody></table>
          </div>
        </div>
      )}
    </Card>
  );
}
