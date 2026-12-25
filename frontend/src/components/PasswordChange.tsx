import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { KeyRound, LogOut } from "lucide-react";
import { api } from "../lib/api";
import type { Me } from "../lib/types";
import { dateTime } from "../lib/format";
import { tr } from "../lib/i18n";
import { meets } from "../lib/passpolicy";
import { Button, ErrorBox, Field, Input, Modal } from "./ui";
import { PasswordRules, usePasswordPolicy } from "./PasswordRules";
import logo from "../logo.svg";

/** Current, new and repeated password, with the rules of the NAS. */
function NewPassword({ me, onDone }: { me: Me; onDone: () => void }) {
  const policy = usePasswordPolicy();
  const [cur, setCur] = useState("");
  const [pw, setPw] = useState("");
  const [again, setAgain] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<unknown>(null);
  const same = !!pw && pw === cur;
  const ok = !!cur && meets(policy, me.username, pw) && pw === again && !same;
  const submit = async () => {
    setBusy(true);
    setErr(null);
    try {
      await api.post("/api/me/password", { current: cur, new: pw });
      onDone();
    } catch (e) { setErr(e); } finally { setBusy(false); }
  };
  return (
    <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); if (ok) submit(); }}>
      <Field label={tr("Current password")}><Input type="password" autoComplete="current-password" autoFocus value={cur} onChange={(e) => setCur(e.target.value)} /></Field>
      <div>
        <Field label={tr("New password")}><Input type="password" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} /></Field>
        <PasswordRules policy={policy} name={me.username} password={pw} />
        {same && <div className="mt-1 text-[12px] text-danger">{tr("Choose a password different from the current one.")}</div>}
      </div>
      <Field label={tr("New password again")} hint={again && again !== pw ? <span className="text-danger">{tr("The two passwords are different.")}</span> : undefined}>
        <Input type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} />
      </Field>
      <ErrorBox error={err} />
      <Button type="submit" variant="primary" className="w-full" loading={busy} disabled={!ok}>{tr("Change my password")}</Button>
    </form>
  );
}

/** Shown instead of the interface while the password must be changed
 *  (asked by an administrator, or expired): the server answers nothing
 *  else meanwhile. Shared folders keep the old password until then. */
export function PasswordChangeGate({ me, onDone }: { me: Me; onDone: (m: Me) => void }) {
  const qc = useQueryClient();
  const logout = async () => { await api.post("/api/logout").catch(() => {}); qc.clear(); window.location.href = "/"; };
  const done = async () => {
    const m = await api.get<Me>("/api/me");
    qc.setQueryData(["me"], m);
    onDone(m);
  };
  return (
    <div className="flex min-h-screen items-center justify-center bg-bg p-4" data-password-change={me.passwordChange}>
      <div className="card w-full max-w-md">
        <header className="flex items-center gap-3 border-b border-line px-5 py-3.5">
          <img src={logo} alt="" className="h-7 w-7" />
          <div className="flex items-center gap-2 font-semibold"><KeyRound size={17} className="text-accent" />{tr("Choose a new password")}</div>
        </header>
        <div className="space-y-4 p-5">
          <p className="text-[13.5px]">
            {me.passwordChange === "expired"
              ? tr("Your password has expired: the rules of this NAS ask for a new one from time to time. Choose it now to go on.")
              : tr("An administrator asks you to choose your own password before you go on.")}
          </p>
          <p className="text-muted text-[12.5px]">{tr("The new password also opens the shared folders from your computers and the apps.")}</p>
          <NewPassword me={me} onDone={done} />
        </div>
        <footer className="flex justify-between gap-2 border-t border-line px-5 py-3">
          <span className="self-center text-muted text-[12.5px]">{me.username}</span>
          <Button variant="ghost" icon={<LogOut size={15} />} onClick={logout}>{tr("Sign out")}</Button>
        </footer>
      </div>
    </div>
  );
}

/** Once a session, when the password expires soon: a reminder with a way
 *  to change it at once. */
export function PasswordExpiryNotice({ me }: { me: Me }) {
  const key = "strata-pw-expiry-" + me.username;
  const [open, setOpen] = useState(false);
  const [change, setChange] = useState(false);
  const [left, setLeft] = useState(me.passwordExpires);
  useEffect(() => {
    if (me.passwordExpires && !sessionStorage.getItem(key)) setOpen(true);
  }, [me.passwordExpires, key]);
  if (!left || !open) return null;
  const close = () => { sessionStorage.setItem(key, "1"); setOpen(false); };
  return (
    <Modal open onClose={close} title={<span className="flex items-center gap-2"><KeyRound size={17} className="text-accent" />{change ? tr("Change my password") : tr("Your password expires soon")}</span>}
      footer={change ? undefined : <><Button onClick={close}>{tr("Later")}</Button><Button variant="primary" onClick={() => setChange(true)}>{tr("Change it now")}</Button></>}>
      {change ? <NewPassword me={me} onDone={() => { setLeft(undefined); close(); }} /> : (
        <p className="text-[13.5px]" data-password-expiry>{tr("Your password expires on {0}. After that date you will have to choose a new one when you sign in.", dateTime(left))}</p>
      )}
    </Modal>
  );
}
