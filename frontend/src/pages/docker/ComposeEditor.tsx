// Compose editor of the stacks: compose.yaml with YAML highlighting and the
// line of an error marked, a separate .env editor (secret values masked) and
// an optional Dockerfile. "Check" asks the server (`docker compose config`)
// without saving.
import { lazy, Suspense, useState } from "react";
import { CheckCircle2, Eye, EyeOff, FileText, Plus, X } from "lucide-react";
import { api } from "../../lib/api";
import { tr } from "../../lib/i18n";
import { cx } from "../../lib/format";
import { parseEnv, secretName, serializeEnv, type EnvRow } from "../../lib/envfile";
import { Button, IconButton, Input, Notice, Spinner, Switch, Tabs } from "../../components/ui";
import type { ComposeIssue, ValidateResult } from "./stackTypes";

const CodeEditor = lazy(() => import("../../components/files/CodeEditor"));

/** Checks a compose file and its .env on the server; null when valid. */
export async function validateCompose(name: string, compose: string, env: string): Promise<ComposeIssue | null> {
  const r = await api.post<ValidateResult>("/api/docker/stacks/validate", { name, compose, env });
  return r.ok ? null : r.issue;
}

export function IssueBox({ issue }: { issue: ComposeIssue | null }) {
  if (!issue) return null;
  return (
    <Notice tone="warn">
      <b>{issue.file === "env" ? ".env" : "compose.yaml"}{issue.line ? ` · ${tr("line {0}", issue.line)}` : ""}</b>
      <div className="mono mt-1 whitespace-pre-wrap text-[12px]">{issue.message}</div>
    </Notice>
  );
}

function EnvEditor({ value, onChange, errorLine }: { value: string; onChange: (v: string) => void; errorLine?: number }) {
  const [text, setText] = useState(false);
  const [shown, setShown] = useState<Record<number, boolean>>({});
  const rows = parseEnv(value);
  const set = (r: EnvRow[]) => onChange(serializeEnv(r));
  if (text)
    return (
      <div className="space-y-2">
        <Switch checked={text} onChange={setText} label={tr("Edit as text (shows the secret values)")} />
        <textarea spellCheck={false} className="input mono h-[45vh] resize-y" value={value} onChange={(e) => onChange(e.target.value)} />
      </div>
    );
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-muted text-[12.5px]">{tr("Variables used by the compose file as ${NAME}. Values of passwords, tokens and keys are hidden.")}</span>
        <Switch checked={text} onChange={setText} label={tr("Edit as text (shows the secret values)")} />
      </div>
      <div className="max-h-[45vh] space-y-1.5 overflow-auto">
        {rows.map((r, i) =>
          r.raw !== undefined ? (
            r.raw.trim() ? <div key={i} className={cx("mono text-muted px-1 text-[12px]", errorLine === i + 1 && "text-danger")}>{r.raw}</div> : null
          ) : (
            <div key={i} className={cx("flex items-center gap-2 rounded-lg", errorLine === i + 1 && "ring-danger ring-2")}>
              <Input className="mono !w-2/5" aria-label={tr("Name")} value={r.key} onChange={(e) => set(rows.map((x, k) => (k === i ? { key: e.target.value.replace(/[\s=]/g, ""), value: r.value } : x)))} />
              <Input className="mono" aria-label={tr("Value")} type={secretName(r.key) && !shown[i] ? "password" : "text"} autoComplete="off" value={r.value} onChange={(e) => set(rows.map((x, k) => (k === i ? { key: r.key, value: e.target.value } : x)))} />
              {secretName(r.key) && (
                <IconButton title={shown[i] ? tr("Hide") : tr("Show")} onClick={() => setShown({ ...shown, [i]: !shown[i] })}>{shown[i] ? <EyeOff size={15} /> : <Eye size={15} />}</IconButton>
              )}
              <IconButton title={tr("Remove")} onClick={() => set(rows.filter((_, k) => k !== i))}><X size={15} /></IconButton>
            </div>
          ),
        )}
        {rows.length === 0 && <div className="text-muted text-[12.5px]">{tr("No variables.")}</div>}
      </div>
      <Button size="sm" variant="ghost" icon={<Plus size={13} />} onClick={() => set([...rows, { key: "NEW_VARIABLE", value: "" }])}>{tr("Add a variable")}</Button>
    </div>
  );
}

/** The risky settings found in a compose file, shown as warnings (the server checks nothing more for written stacks). */
export function composeRisks(yml: string): string[] {
  const out: string[] = [];
  if (/^\s*privileged:\s*["']?true/m.test(yml)) out.push(tr("Privileged mode ({0}): the app has full control of the NAS, like root.", "privileged: true"));
  if (/docker\.sock/.test(yml)) out.push(tr("Giving the Docker socket to a container gives it full control of the NAS."));
  if (/^\s*network_mode:\s*["']?host/m.test(yml)) out.push(tr("Host network: the container uses the NAS's own network and can listen on any of its ports."));
  return out;
}

export function ComposeEditor({ stack, compose, env, dockerfile, onCompose, onEnv, onDockerfile, issue, onIssue, height = "50vh" }: {
  /** Stack being edited ("" for a new one): relative paths are read from its folder. */
  stack: string;
  compose: string;
  env: string;
  dockerfile?: string;
  onCompose: (v: string) => void;
  onEnv: (v: string) => void;
  /** Offers the Dockerfile tab (advanced mode). */
  onDockerfile?: (v: string) => void;
  issue: ComposeIssue | null;
  onIssue: (i: ComposeIssue | null) => void;
  height?: string;
}) {
  const [tab, setTab] = useState<"compose" | "env" | "dockerfile">("compose");
  const [checking, setChecking] = useState(false);
  const [ok, setOk] = useState(false);
  const check = async () => {
    setChecking(true);
    setOk(false);
    try {
      const is = await validateCompose(stack, compose, env);
      onIssue(is);
      setOk(!is);
      if (is) setTab(is.file === "env" ? "env" : "compose");
    } catch (e) {
      onIssue({ file: "compose", message: e instanceof Error ? e.message : String(e) });
    } finally {
      setChecking(false);
    }
  };
  const tabs: { id: "compose" | "env" | "dockerfile"; label: string }[] = [{ id: "compose", label: "compose.yaml" }, { id: "env", label: ".env" }];
  if (onDockerfile) tabs.push({ id: "dockerfile", label: "Dockerfile" });
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <Tabs value={tab} onChange={setTab} tabs={tabs} />
        <Button size="sm" icon={ok ? <CheckCircle2 size={14} className="text-ok" /> : <FileText size={14} />} loading={checking} onClick={check}>{ok ? tr("Valid") : tr("Check")}</Button>
      </div>
      <Suspense fallback={<Spinner />}>
        {tab === "compose" && (
          <div className="overflow-hidden rounded-xl border border-line" style={{ height }}>
            <CodeEditor value={compose} lang="yaml" readOnly={false} onChange={(v) => { onCompose(v); setOk(false); }} onSave={check} errorLine={issue?.file === "compose" ? issue.line : undefined} />
          </div>
        )}
        {tab === "env" && <EnvEditor value={env} onChange={(v) => { onEnv(v); setOk(false); }} errorLine={issue?.file === "env" ? issue.line : undefined} />}
        {tab === "dockerfile" && onDockerfile && (
          <div className="space-y-2">
            <div className="text-muted text-[12.5px]">{tr("Built by a service with \"build: .\" (Deploy → Build the images).")}</div>
            <div className="overflow-hidden rounded-xl border border-line" style={{ height }}>
              <CodeEditor value={dockerfile ?? ""} lang="dockerfile" readOnly={false} onChange={onDockerfile} onSave={() => {}} />
            </div>
          </div>
        )}
      </Suspense>
      <IssueBox issue={issue} />
      {composeRisks(compose).map((r) => <Notice key={r} tone="warn">{r}</Notice>)}
    </div>
  );
}
