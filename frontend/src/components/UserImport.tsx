import { useMemo, useRef, useState } from "react";
import { CheckCircle2, Download, FileUp, XCircle } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { srv, tr, trn } from "../lib/i18n";
import { importTemplate, parseUserCSV, type ImportProblem, type ImportRow } from "../lib/userImport";
import { Badge, Button, Checkbox, Modal, Notice } from "./ui";
import { meets } from "../lib/passpolicy";
import { usePasswordPolicy } from "./PasswordRules";

const problemText = (p: ImportProblem, r: ImportRow, strict: boolean) =>
  p === "login" ? tr("Login name not allowed")
    : p === "password" ? (strict ? tr("Password refused by the password rules (Advanced tab)") : tr("Password too short (8 characters minimum)"))
    : p === "duplicate" ? tr("Twice in the file")
    : p === "exists" ? tr("Already exists")
    : tr("Unknown group: {0}", r.unknownGroups.join(", "));

/** Users › Add › Import: accounts from a CSV file (login, password, full
 *  name, e-mail, role, groups), checked before anything is created. */
export function UserImport({ taken, groups, onClose }: { taken: string[]; groups: string[]; onClose: () => void }) {
  const [text, setText] = useState("");
  const [results, setResults] = useState<Record<number, string | null>>({});
  const file = useRef<HTMLInputElement>(null);
  const policy = usePasswordPolicy();
  const strict = policy.minLength > 8 || policy.mixed || policy.noName;
  const [mustChange, setMustChange] = useState(false);
  const rows = useMemo(() => parseUserCSV(text, taken, groups, (n, p) => meets(policy, n, p)), [text, taken, groups, policy]);
  const ok = rows.filter((r) => !r.problems.length);
  const done = Object.keys(results).length > 0;
  const run = useAction(async () => {
    const out: Record<number, string | null> = {};
    for (const r of ok) {
      try {
        await api.post("/api/users", { username: r.username, password: r.password, fullName: r.fullName, email: r.email, role: r.role, groups: r.groups, ssh: false, docker: false, mustChange });
        out[r.line] = null;
      } catch (e) {
        out[r.line] = srv((e as Error).message);
      }
      setResults({ ...out });
    }
    return Object.values(out).filter((v) => v === null).length;
  }, { success: (n) => trn(n, "{0} account created", "{0} accounts created") });

  const read = async (f?: File) => { if (f) { setText(await f.text()); setResults({}); } };
  const template = () => {
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([importTemplate()], { type: "text/csv" }));
    a.download = "strataos-users.csv";
    a.click();
    URL.revokeObjectURL(a.href);
  };

  return (
    <Modal open onClose={onClose} title={tr("Import users")} wide footer={done ? <Button variant="primary" onClick={onClose}>{tr("Close")}</Button> : <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!ok.length} loading={run.isPending} onClick={() => run.mutate()}>{trn(ok.length, "Import {0} account", "Import {0} accounts")}</Button>
    </>}>
      <div className="space-y-4" data-user-import>
        <p className="text-[13px] text-muted">{tr("A CSV file with one account per line: login name, password, full name, e-mail, role (user or admin) and groups. Only the login name and the password are required. A first line with the column names is recognised.")}</p>
        <div className="flex flex-wrap gap-2">
          <Button icon={<FileUp size={15} />} onClick={() => file.current?.click()}>{tr("Choose a CSV file…")}</Button>
          <Button variant="ghost" icon={<Download size={15} />} onClick={template}>{tr("Download the template")}</Button>
          <input ref={file} type="file" accept=".csv,text/csv,text/plain" className="hidden" onChange={(e) => read(e.target.files?.[0])} />
        </div>
        <textarea className="input mono h-32 w-full text-[12px]" aria-label={tr("Content of the CSV file")} placeholder={importTemplate()} value={text} onChange={(e) => { setText(e.target.value); setResults({}); }} />
        {rows.length > 0 && (
          <div className="max-h-72 overflow-auto rounded-[var(--radius-card)] border border-line">
            <table className="table">
              <thead><tr><th>{tr("Line")}</th><th>{tr("Login name")}</th><th className="hidden sm:table-cell">{tr("Full name")}</th><th className="hidden sm:table-cell">{tr("Groups")}</th><th>{tr("Status")}</th></tr></thead>
              <tbody>
                {rows.map((r) => {
                  const res = results[r.line];
                  return (
                    <tr key={r.line}>
                      <td className="text-muted">{r.line}</td>
                      <td className="font-medium">{r.username || "—"}{r.role === "admin" && <span className="ml-1"><Badge tone="accent">{tr("Admin")}</Badge></span>}</td>
                      <td className="hidden sm:table-cell">{r.fullName}</td>
                      <td className="hidden text-[12.5px] sm:table-cell">{r.groups.join(", ")}</td>
                      <td className="text-[12.5px]">
                        {res === null ? <span className="flex items-center gap-1 text-ok"><CheckCircle2 size={14} />{tr("Account created")}</span>
                          : res ? <span className="flex items-center gap-1 text-danger"><XCircle size={14} />{res}</span>
                          : r.problems.length ? <span className="text-danger">{r.problems.map((p) => problemText(p, r, strict)).join(" · ")}</span>
                          : <span className="text-muted">{tr("Ready")}</span>}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {rows.length > ok.length && !done && <Notice tone="warn">{trn(rows.length - ok.length, "{0} line will be skipped: fix it in the file to import it.", "{0} lines will be skipped: fix them in the file to import them.")}</Notice>}
        <Checkbox checked={mustChange} onChange={setMustChange} label={tr("Ask everyone to choose a new password at the first sign-in")} />
        <Notice>{tr("Imported accounts can open the folders their groups can open. Give them more in each account, or check with the permission viewer.")}</Notice>
      </div>
    </Modal>
  );
}
