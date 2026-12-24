import { useEffect, useState, type FormEvent, type InputHTMLAttributes, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Eye, EyeOff, FingerprintPattern, KeyRound, LogIn, ShieldCheck } from "lucide-react";
import logo from "../logo.svg";
import { api, ApiError } from "../lib/api";
import type { Me } from "../lib/types";
import { Button, Checkbox, ErrorBox, Field, Input, Notice } from "../components/ui";
import { useTheme } from "../components/Layout";
import { srv, tr } from "../lib/i18n";
import { LangSwitch } from "../components/LangSwitch";
import { cancelled, getPasskey, passkeysSupported } from "../lib/webauthn";
import { RecoveryForm } from "./AuthRecovery";
import { cx } from "../lib/format";
import { WALLPAPERS } from "../desktop/wallpapers";

/** The background of the sign-in and setup pages: the image chosen by an
 *  administrator (Settings → Sign-in page), else the Strata wallpaper. */
export function useAuthBackground() {
  const q = useQuery({ queryKey: ["setup"], queryFn: () => api.get<{ needed: boolean; hostname: string; version: string; lang?: string; loginBackground?: number }>("/api/setup"), staleTime: 60_000 });
  const v = q.data?.loginBackground;
  return v ? `url("/api/login/background?v=${v}") center / cover no-repeat, #0f172a` : WALLPAPERS.strata.css;
}

/** Full-screen page over the wallpaper with a centred, frosted card
 *  (sign-in, recovery, first setup). */
export function AuthScreen({ children, title, subtitle, wide, top }: { children: ReactNode; title?: ReactNode; subtitle?: ReactNode; wide?: boolean; top?: ReactNode }) {
  useTheme();
  const background = useAuthBackground();
  return (
    <div data-auth-screen className="relative flex min-h-[100dvh] items-center justify-center overflow-x-hidden px-3 py-8 sm:px-4 sm:py-10" style={{ background }}>
      <div className={cx("relative w-full", wide ? "max-w-[680px]" : "max-w-[400px]")}>
        <div className="rounded-[var(--radius-card)] border border-white/15 bg-panel/[0.97] p-6 text-fg backdrop-blur-xl sm:p-8" style={{ boxShadow: "var(--shadow-raised)" }}>
          {top}
          {title && (
            <div className="mb-6 flex flex-col items-center text-center">
              <img src={logo} alt="" className="mb-3 h-11 w-11" />
              <h1 className="text-[20px] font-semibold tracking-tight">{title}</h1>
              {subtitle && <p className="mt-1 text-[13px] text-muted">{subtitle}</p>}
            </div>
          )}
          {children}
        </div>
        <div className="mt-4 flex justify-center">
          <LangSwitch className="flex items-center gap-1.5 rounded-[var(--radius-ctl)] bg-black/30 px-3 py-1.5 text-[12.5px] text-white/90 backdrop-blur hover:bg-black/40" />
        </div>
      </div>
    </div>
  );
}

/** Password field with a show/hide button. */
export function PasswordInput(props: InputHTMLAttributes<HTMLInputElement>) {
  const [shown, setShown] = useState(false);
  return (
    <div className="relative">
      <Input {...props} type={shown ? "text" : "password"} className={cx("pr-10", props.className)} />
      <button type="button" onClick={() => setShown(!shown)} aria-label={shown ? tr("Hide the password") : tr("Show the password")} aria-pressed={shown} title={shown ? tr("Hide the password") : tr("Show the password")}
        className="absolute inset-y-0 right-0 flex w-10 items-center justify-center rounded-r-[var(--radius-input)] text-muted hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent">
        {shown ? <EyeOff size={16} /> : <Eye size={16} />}
      </button>
    </div>
  );
}

type Methods = { totp: boolean; key: boolean; recovery: boolean; keyHere: boolean; keyReason?: string };
type Provider = { id: string; name: string };

export function Login({ hostname, onLogin }: { hostname: string; onLogin: (m: Me) => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [remember, setRemember] = useState(false);
  const [code, setCode] = useState("");
  // Second step: the methods of the account (after the password or a provider).
  const [methods, setMethods] = useState<Methods | null>(null);
  const [via, setVia] = useState("");
  const needCode = methods !== null;
  const [err, setErr] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [keyBusy, setKeyBusy] = useState(false);
  const [recover, setRecover] = useState(false);
  const [providers, setProviders] = useState<Provider[]>([]);
  // Passkeys: only offered when the browser has WebAuthn and the page is open on a name.
  const [pk, setPk] = useState<{ available: boolean; reason?: string } | null>(null);
  const [pkBusy, setPkBusy] = useState(false);
  useEffect(() => {
    if (passkeysSupported()) api.get<{ available: boolean; reason?: string }>("/api/login/passkey").then(setPk, () => setPk(null));
    api.get<Provider[]>("/api/login/providers").then(setProviders, () => {});
    // Back from a provider: its error, or the account's own second factor.
    const q = new URLSearchParams(location.search);
    const e = q.get("oidc_error");
    if (e) api.get<{ error: string }>(`/api/login/oidc/error?id=${encodeURIComponent(e)}`).then((r) => r.error && setErr(new Error(srv(r.error))), () => {});
    if (q.get("signin") === "2fa") {
      api.get<{ pending: boolean; methods?: Methods; via?: string }>("/api/login/2fa").then((r) => {
        if (r.pending && r.methods) { setMethods(r.methods); setVia(r.via ?? ""); }
      }, () => {});
    }
    if (e || q.get("signin")) history.replaceState(null, "", "/");
  }, []);
  const passkey = async () => {
    setPkBusy(true);
    setErr(null);
    try {
      const b = await api.post<{ flow: string; publicKey: unknown }>("/api/login/passkey/begin", { username });
      const credential = await getPasskey(b.publicKey);
      onLogin(await api.post<Me>("/api/login/passkey/finish", { flow: b.flow, remember, credential }));
    } catch (e) {
      if (!cancelled(e)) setErr(e);
    } finally {
      setPkBusy(false);
    }
  };
  const securityKey = async () => {
    setKeyBusy(true);
    setErr(null);
    try {
      const b = await api.post<{ flow: string; publicKey: unknown }>("/api/login/key/begin");
      const credential = await getPasskey(b.publicKey);
      onLogin(await api.post<Me>("/api/login/key/finish", { flow: b.flow, credential }));
    } catch (e) {
      if (!cancelled(e)) setErr(e);
    } finally {
      setKeyBusy(false);
    }
  };
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr(null);
    try {
      if (needCode) onLogin(await api.post<Me>("/api/login/2fa", { code }));
      else onLogin(await api.post<Me>("/api/login", { username, password, remember }));
    } catch (e) {
      // Right password, second factor required: ask for it without showing an error.
      if (e instanceof ApiError && e.data.twoFactor) {
        if (needCode) setErr(e);
        else if (e.data.methods) setMethods(e.data.methods as Methods);
        setCode("");
      } else setErr(e);
    } finally {
      setBusy(false);
    }
  };
  const back = () => { setMethods(null); setVia(""); setErr(null); };
  const title = tr("Sign in to {0}", hostname);
  if (recover) return <AuthScreen title={title}><RecoveryForm onBack={() => { setRecover(false); setErr(null); }} /></AuthScreen>;
  const others = !needCode && (providers.length > 0 || pk?.available);
  return (
    <AuthScreen title={title} subtitle={needCode ? undefined : tr("Your StrataOS account")}>
      <form onSubmit={submit} className="space-y-4">
        {!methods ? (
          <>
            <Field label={tr("Username")}>
              <Input autoFocus autoComplete="username" autoCapitalize="none" spellCheck={false} value={username} onChange={(e) => setUsername(e.target.value)} />
            </Field>
            <Field label={tr("Password")}>
              <PasswordInput autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
          </>
        ) : (
          <>
            <div className="flex items-center gap-2 font-medium"><ShieldCheck size={17} className="text-accent" /> {" "}{tr("Two-factor authentication")}</div>
            {via && <p className="text-muted text-[12.5px]">{tr("Signed in with {0}. Your account also asks for its second factor.", via)}</p>}
            {methods.key && (methods.keyHere && passkeysSupported() ? (
              <Button type="button" variant={methods.totp ? "secondary" : "primary"} className="w-full" loading={keyBusy} icon={<KeyRound size={15} />} onClick={securityKey}>{tr("Use my security key")}</Button>
            ) : (
              <Notice tone="warn">{!window.isSecureContext ? tr("Security keys need a secure connection: open the NAS over HTTPS (port 7443) by its name.") : methods.keyReason ? srv(methods.keyReason) : tr("This browser does not support security keys.")}</Notice>
            ))}
            {(methods.totp || methods.recovery) && (
              <Field label={methods.totp ? tr("Code from your authenticator app") : tr("Recovery code")} hint={methods.totp ? tr("6 digits, or a recovery code (xxxxx-xxxxx)") : tr("One of the codes given when you added your first security key (xxxxx-xxxxx)")}>
                <Input autoFocus={!methods.key} inputMode={methods.totp ? "numeric" : "text"} autoComplete="one-time-code" className="mono text-center text-[18px] tracking-[0.3em]" value={code} onChange={(e) => setCode(e.target.value)} />
              </Field>
            )}
          </>
        )}
        <ErrorBox error={err} />
        {(!methods || methods.totp || methods.recovery) && (
          <Button variant={methods?.key && !methods.totp ? "secondary" : "primary"} className="w-full !py-2.5" loading={busy} type="submit" disabled={needCode && code.trim().length < 6}>
            {needCode ? tr("Check") : tr("Sign in")}
          </Button>
        )}
        {!methods && <Checkbox checked={remember} onChange={setRemember} label={<span className="text-[13px] text-muted">{tr("Stay signed in for 30 days")}</span>} />}
        {methods && <button type="button" className="text-muted text-[12.5px] hover:text-fg" onClick={back}>{tr("← Back")}</button>}
        {others && (
          <div className="flex items-center gap-3 pt-1 text-[12px] text-muted" aria-hidden><span className="h-px flex-1 bg-fg/15" />{tr("or")}<span className="h-px flex-1 bg-fg/15" /></div>
        )}
        {!needCode && providers.map((p) => (
          <Button key={p.id} type="button" className="w-full" icon={<LogIn size={15} />} onClick={() => { window.location.href = `/api/login/oidc/${encodeURIComponent(p.id)}${location.pathname.startsWith("/sso/") ? "?next=" + encodeURIComponent(location.pathname) : ""}`; }}>{tr("Sign in with {0}", p.name)}</Button>
        ))}
        {!needCode && pk?.available && (
          <Button type="button" className="w-full" loading={pkBusy} icon={<FingerprintPattern size={15} />} onClick={passkey}>{tr("Sign in with a passkey")}</Button>
        )}
        {!needCode && pk && !pk.available && <p className="text-center text-muted text-[12px]">{tr("Passkeys unavailable here:")}{" "}{srv(pk.reason)}</p>}
        {!needCode && <button type="button" className="block w-full pt-1 text-center text-muted text-[12.5px] hover:text-fg" onClick={() => setRecover(true)}>{tr("Forgot password? Use a recovery code from the NAS screen")}</button>}
      </form>
    </AuthScreen>
  );
}
