import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, ExternalLink } from "lucide-react";
import { api } from "../lib/api";
import { bytes } from "../lib/format";
import { tr } from "../lib/i18n";
import { copyText } from "../lib/clipboard";
import { Badge, Button, ErrorBox, Field, Input, Modal, Spinner, Switch, useUI } from "./ui";
import { quotaLabel, vacationProblem, vacationStateText, type MailVacation, type MyMail } from "../pages/mail/mail";

// The account's own mail: its addresses, the settings for mail apps and its
// out-of-office reply (each account sets only its own: /api/me/mail).

/** The account's mail, cached: the menus show "My mail" only with a mailbox. */
export function useMyMail(enabled = true) {
  return useQuery({ queryKey: ["my-mail"], queryFn: () => api.get<MyMail>("/api/me/mail"), staleTime: 5 * 60_000, enabled });
}

function Copyable({ value }: { value: string }) {
  const { toast } = useUI();
  return (
    <span className="inline-flex items-center gap-1">
      <span className="mono">{value}</span>
      <Button size="sm" variant="ghost" title={tr("Copy")} aria-label={tr("Copy")} icon={<Copy size={13} />} onClick={async () => { if (await copyText(value)) toast(tr("Copied")); }} />
    </span>
  );
}

function VacationForm({ cur }: { cur?: MailVacation }) {
  const qc = useQueryClient();
  const { toast } = useUI();
  const [v, setV] = useState<MailVacation>(cur ?? { enabled: false, message: "" });
  const [err, setErr] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const problem = vacationProblem(v);
  const save = async () => {
    setBusy(true);
    setErr(null);
    try {
      await api.put("/api/me/mail/vacation", { ...v, state: undefined });
      toast(v.enabled ? tr("Out-of-office reply saved") : tr("Out-of-office reply turned off"));
      qc.invalidateQueries({ queryKey: ["my-mail"] });
    } catch (e) { setErr(e); } finally { setBusy(false); }
  };
  return (
    <div className="space-y-3" data-my-mail-vacation>
      <div className="flex flex-wrap items-center gap-2">
        <Switch checked={v.enabled} onChange={(on) => setV({ ...v, enabled: on })} label={<span className="font-medium">{tr("Out-of-office reply")}</span>} />
        <Badge tone={cur?.state === "on" ? "ok" : cur?.state === "scheduled" ? "accent" : "neutral"}>{vacationStateText(cur)}</Badge>
      </div>
      <p className="text-muted text-[12.5px]">{tr("While you are away, people who write to you get this answer once a day. Mailing lists and spam get none.")}</p>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("From (optional)")} hint={tr("Empty: from now on.")}><Input type="date" value={v.start ?? ""} onChange={(e) => setV({ ...v, start: e.target.value })} /></Field>
        <Field label={tr("Until (optional, included)")} hint={tr("Empty: until you turn it off.")}><Input type="date" value={v.end ?? ""} onChange={(e) => setV({ ...v, end: e.target.value })} /></Field>
      </div>
      <Field label={tr("Subject (optional)")}><Input maxLength={200} placeholder={tr("Out of office")} value={v.subject ?? ""} onChange={(e) => setV({ ...v, subject: e.target.value })} /></Field>
      <Field label={tr("Message")}>
        <textarea className="input h-28" maxLength={8000} placeholder={tr("Hello, I am away until … and will answer when I am back.")} value={v.message} onChange={(e) => setV({ ...v, message: e.target.value })} />
      </Field>
      {problem && <p className="text-danger text-[12.5px]">{problem}</p>}
      <ErrorBox error={err} />
      <Button variant="primary" loading={busy} disabled={!!problem} onClick={save}>{tr("Save")}</Button>
    </div>
  );
}

/** "My mail": addresses, app settings and the out-of-office reply. */
export function MyMailModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const { data, error } = useMyMail(open);
  useEffect(() => { if (open) qc.invalidateQueries({ queryKey: ["my-mail"] }); }, [open, qc]);
  return (
    <Modal open={open} onClose={onClose} title={tr("My mail")} wide>
      {!data ? <><ErrorBox error={error} /><Spinner /></> : !data.enabled ? (
        <p className="text-[13.5px]" data-my-mail="none">{tr("You have no mailbox on this NAS. An administrator can give you one in App Center → Mail server.")}</p>
      ) : (
        <div className="space-y-5" data-my-mail="on">
          <div className="space-y-1 text-[13px]">
            <div className="text-muted text-[12px]">{tr("My addresses")}</div>
            {(data.addresses ?? []).map((a) => <div key={a}><Copyable value={a} /></div>)}
            {!!data.aliases?.length && <div className="text-muted text-[12.5px]">{tr("Shared addresses I receive: {0}", data.aliases.join(", "))}</div>}
            <div className="text-muted text-[12.5px]">{tr("Used: {0} of {1}", bytes(data.used ?? 0), quotaLabel(data.quotaMB ?? 0))}</div>
          </div>
          <table className="text-[13px]"><tbody>
            <tr><td className="text-muted py-0.5 pr-4">{tr("Incoming mail (IMAP)")}</td><td>{data.server} · {tr("port {0}, SSL/TLS", "993")}</td></tr>
            {data.pop3 && <tr><td className="text-muted py-0.5 pr-4">{tr("Incoming mail (POP3)")}</td><td>{data.server} · {tr("port {0}, SSL/TLS", "995")}</td></tr>}
            <tr><td className="text-muted py-0.5 pr-4">{tr("Outgoing mail (SMTP)")}</td><td>{data.server} · {tr("port {0}, SSL/TLS", "465")}</td></tr>
            <tr><td className="text-muted py-0.5 pr-4">{tr("User name")}</td><td className="mono">{data.user}</td></tr>
            <tr><td className="text-muted py-0.5 pr-4">{tr("Password")}</td><td>{tr("the NAS password")}</td></tr>
          </tbody></table>
          {data.webmailPort && (
            <a href={`http://${location.hostname}:${data.webmailPort}/`} target="_blank" rel="noreferrer"><Button icon={<ExternalLink size={14} />}>{tr("Open the webmail")}</Button></a>
          )}
          <div className="border-t border-line pt-4">
            <VacationForm key={JSON.stringify(data.vacation ?? null)} cur={data.vacation} />
          </div>
        </div>
      )}
    </Modal>
  );
}
