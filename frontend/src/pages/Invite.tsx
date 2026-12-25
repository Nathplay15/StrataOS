// The page an invited person opens (/invite/<token>), without an account:
// they pick a login name and a password (the rules of the NAS apply) and
// the account is created at once or waits for an administrator. It calls
// only GET and POST /api/invite/<token>.
import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { CheckCircle2, Clock, Eye, EyeOff, UserPlus, X } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { dateTime } from "../lib/format";
import { tr } from "../lib/i18n";
import { loginFrom } from "../lib/invites";
import { loginOK } from "../lib/userImport";
import { meets, type PolicyView } from "../lib/passpolicy";
import { Button, Card, Empty, ErrorBox, Field, IconButton, Input, Spinner } from "../components/ui";
import { PasswordRules } from "../components/PasswordRules";
import { LangSwitch } from "../components/LangSwitch";
import logo from "../logo.svg";

type InviteInfo = { hostname: string; approval: boolean; expires: string; policy: PolicyView };

export default function Invite({ token }: { token: string }) {
  const { data, isLoading, error } = useQuery({ queryKey: ["invite", token], queryFn: () => api.get<InviteInfo>(`/api/invite/${token}`), retry: false });
  const [fullName, setFullName] = useState("");
  const [username, setUsername] = useState("");
  const [typed, setTyped] = useState(false);
  const [email, setEmail] = useState("");
  const [pw, setPw] = useState("");
  const [again, setAgain] = useState("");
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<unknown>(null);
  const [done, setDone] = useState<"created" | "pending" | null>(null);
  useEffect(() => {
    document.title = tr("Invitation");
    // The address is the key: keep it out of the referrer of any link.
    const m = document.createElement("meta");
    m.name = "referrer";
    m.content = "no-referrer";
    document.head.appendChild(m);
    return () => m.remove();
  }, []);

  const nameBad = !!username && !loginOK(username);
  const ok = !!data && loginOK(username) && meets(data.policy, username, pw) && pw === again;
  const submit = async () => {
    setBusy(true);
    setErr(null);
    try {
      const r = await api.post<{ status: "created" | "pending" }>(`/api/invite/${token}`, { username, password: pw, fullName, email });
      setDone(r.status);
      setPw("");
      setAgain("");
    } catch (e) { setErr(e); } finally { setBusy(false); }
  };

  let body;
  if (isLoading) body = <Spinner />;
  else if (error || !data) {
    const tooMany = error instanceof ApiError && error.status === 429;
    body = <Card><Empty icon={<X />} title={tooMany ? tr("Too many tries") : tr("This invitation link is no longer valid")} text={tooMany ? tr("Wait a moment, then open the link again.") : tr("It has expired, was used already or was revoked. Ask the person who sent it for a new one.")} /></Card>;
  } else if (done) {
    body = (
      <Card>
        <Empty icon={done === "created" ? <CheckCircle2 className="text-ok" /> : <Clock />} title={done === "created" ? tr("Your account is ready") : tr("Your request was sent")}
          text={done === "created" ? tr("Sign in with the login name {0} and the password you chose.", username) : tr("An administrator of {0} will approve it. You can sign in with the login name {1} once it is done.", data.hostname, username)}
          action={done === "created" ? <a href="/"><Button variant="primary">{tr("Sign in")}</Button></a> : undefined} />
      </Card>
    );
  } else {
    body = (
      <Card>
        <form className="space-y-4" data-invite-form onSubmit={(e) => { e.preventDefault(); if (ok) submit(); }}>
          <p className="text-[14px]">{tr("You are invited to get an account on {0}. Choose your login name and your password.", data.hostname)}</p>
          {data.approval && <p className="text-muted text-[13px]">{tr("An administrator will check your request before the account can be used.")}</p>}
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={tr("Your name")}><Input autoFocus autoComplete="name" value={fullName} onChange={(e) => { const v = e.target.value; setFullName(v); if (!typed) setUsername(loginFrom(v)); }} /></Field>
            <Field label={tr("Login name")} hint={<span className={nameBad ? "text-danger" : undefined}>{tr("Lowercase letters without accents, digits, - or _, no spaces. Used to sign in.")}</span>}>
              <Input autoComplete="username" value={username} onChange={(e) => { setTyped(true); setUsername(e.target.value.toLowerCase()); }} />
            </Field>
          </div>
          <Field label={tr("E-mail (optional)")}><Input type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} /></Field>
          <div>
            <Field label={tr("Password")}>
              <div className="relative">
                <Input type={show ? "text" : "password"} className="pr-9" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} />
                <IconButton type="button" title={show ? tr("Hide the password") : tr("Show the password")} className="absolute right-0.5 top-1/2 -translate-y-1/2" onClick={() => setShow(!show)}>{show ? <EyeOff size={15} /> : <Eye size={15} />}</IconButton>
              </div>
            </Field>
            <PasswordRules policy={data.policy} name={username} password={pw} />
          </div>
          <Field label={tr("Password again")} hint={again && again !== pw ? <span className="text-danger">{tr("The two passwords are different.")}</span> : undefined}>
            <Input type={show ? "text" : "password"} autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} />
          </Field>
          <ErrorBox error={err} />
          <Button type="submit" variant="primary" className="w-full" icon={<UserPlus size={15} />} loading={busy} disabled={!ok}>{data.approval ? tr("Send my request") : tr("Create my account")}</Button>
          <p className="text-muted text-[12px]">{tr("This link works until {0}.", dateTime(data.expires))}</p>
        </form>
      </Card>
    );
  }

  return (
    <div className="min-h-screen bg-bg">
      <header className="flex items-center gap-3 border-b border-line px-5 py-3">
        <img src={logo} alt="" className="h-7 w-7" />
        <div className="min-w-0 flex-1 truncate font-semibold">{data?.hostname || tr("Invitation")}</div>
        <LangSwitch className="flex items-center gap-1.5 text-muted text-[12.5px]" />
      </header>
      <main className="mx-auto max-w-lg p-4 sm:p-6">{body}</main>
    </div>
  );
}
