import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronRight, Database, FingerprintPattern, History, KeyRound, KeySquare, Mail, ShieldCheck, TabletSmartphone, UserRound } from "lucide-react";
import { api } from "../lib/api";
import type { Me, UserQuota } from "../lib/types";
import type { AccountDialog } from "../lib/intent";
import { tr } from "../lib/i18n";
import { bytes, pct } from "../lib/format";
import { Badge, Modal, Progress, SideNav } from "../components/ui";
import { useMyMail } from "../components/MyMail";
import { Avatar } from "./MeMenu";

export type AccountSection = "profile" | "signin" | "devices" | "keys";

/** A line of the Account window: what it is, and a click to its dialog. */
function Row({ icon, title, text, status, onClick }: { icon: ReactNode; title: string; text: string; status?: ReactNode; onClick: () => void }) {
  return (
    <button type="button" onClick={onClick} className="flex w-full items-center gap-3 rounded-[var(--radius-ctl)] px-3 py-3 text-left outline-none transition hover:bg-field focus-visible:ring-2 focus-visible:ring-accent">
      <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-accent-soft text-accent">{icon}</span>
      <span className="min-w-0 flex-1">
        <span className="block text-[13.5px] font-medium">{title}</span>
        <span className="block text-[12px] text-muted">{text}</span>
      </span>
      {status}
      <ChevronRight size={16} className="shrink-0 text-muted" />
    </button>
  );
}

/**
 * Me › Account: who is signed in and the security of the account, in one
 * window with a side menu. Each line opens the dialog that already existed
 * (password, two-factor, passkeys…).
 */
export function AccountWindow({ me, open, section = "profile", onSection, onDialog, onClose }: {
  me: Me;
  open: boolean;
  section?: AccountSection;
  onSection: (s: AccountSection) => void;
  onDialog: (d: AccountDialog) => void;
  onClose: () => void;
}) {
  const quotas = useQuery({ queryKey: ["my-quotas"], queryFn: () => api.get<UserQuota[]>("/api/me/quotas"), staleTime: 60000, enabled: open });
  const mailbox = useMyMail().data?.enabled;
  const name = me.fullName || me.username;
  const items = [
    { id: "profile", label: tr("Profile"), icon: <UserRound size={16} /> },
    { id: "signin", label: tr("Sign-in and security"), icon: <ShieldCheck size={16} /> },
    { id: "devices", label: tr("Devices and sessions"), icon: <TabletSmartphone size={16} /> },
    { id: "keys", label: tr("Keys for apps"), icon: <KeySquare size={16} /> },
  ];
  return (
    <Modal open={open} onClose={onClose} title={tr("Account")} wide="xl">
      <div className="flex min-h-[420px] flex-col gap-4 sm:flex-row" data-account-window>
        <SideNav items={items} value={section} onChange={(id) => onSection(id as AccountSection)} label={tr("Account")} className="shrink-0 sm:w-52" />
        <div className="min-w-0 flex-1 space-y-1">
          {section === "profile" && (
            <>
              <div className="mb-4 flex items-center gap-4 rounded-[var(--radius-card)] bg-panel-2 p-4">
                <Avatar me={me} size={56} />
                <div className="min-w-0">
                  <div className="truncate text-[16px] font-semibold">{name}</div>
                  <div className="truncate text-[12.5px] text-muted">{me.username} · {me.role === "admin" ? tr("Administrator") : tr("User")}</div>
                </div>
              </div>
              {!!quotas.data?.length && (
                <div className="mb-3 space-y-3 px-3">
                  {quotas.data.map((q) => (
                    <div key={q.kind + q.target}>
                      <div className="mb-1.5 flex justify-between gap-2 text-[13px]"><span>{tr("My space on")}{" "}{q.name}</span><span className="text-muted">{bytes(q.used)} / {bytes(q.limit)}</span></div>
                      <Progress value={pct(q.used, q.limit)} />
                    </div>
                  ))}
                </div>
              )}
              <Row icon={<KeyRound size={17} />} title={tr("Password")} text={me.noPassword ? tr("This account signs in with a sign-in provider: you can add a password.") : tr("Change the password of this account.")} onClick={() => onDialog("password")} />
              {mailbox && <Row icon={<Mail size={17} />} title={tr("My mail")} text={tr("The mailbox of this account on the NAS.")} onClick={() => onDialog("mail")} />}
            </>
          )}
          {section === "signin" && (
            <>
              <Row icon={<KeyRound size={17} />} title={tr("Password")} text={tr("Change the password of this account.")} onClick={() => onDialog("password")} />
              <Row icon={<ShieldCheck size={17} />} title={tr("Two-factor authentication")} text={tr("A code from your phone on top of the password.")}
                status={me.twoFactor ? <Badge tone="ok">{tr("On")}</Badge> : <Badge tone="warn">{tr("Off")}</Badge>} onClick={() => onDialog("2fa")} />
              <Row icon={<FingerprintPattern size={17} />} title={tr("Passkeys")} text={tr("Sign in with your fingerprint, face or device PIN.")} onClick={() => onDialog("passkeys")} />
              <Row icon={<KeyRound size={17} />} title={tr("Security keys and sign-in")} text={tr("USB or NFC keys, recovery codes and sign-in providers.")} onClick={() => onDialog("securitykeys")} />
            </>
          )}
          {section === "devices" && (
            <>
              <Row icon={<History size={17} />} title={tr("Sessions and sign-ins")} text={tr("Where this account is signed in now, and the last sign-ins.")} onClick={() => onDialog("sessions")} />
              <Row icon={<TabletSmartphone size={17} />} title={tr("Phones and computers")} text={tr("The StrataOS app and computers paired with this account.")} onClick={() => onDialog("devices")} />
              <Row icon={<KeySquare size={17} />} title={tr("Apps signed in with the NAS")} text={tr("Applications that use this account to sign in.")} onClick={() => onDialog("apps")} />
            </>
          )}
          {section === "keys" && (
            <>
              <Row icon={<Database size={17} />} title={tr("S3 access keys")} text={tr("Keys for backup and sync programs that speak S3.")} onClick={() => onDialog("s3")} />
              <Row icon={<KeyRound size={17} />} title={tr("API tokens")} text={tr("Tokens for scripts, automations and AI assistants.")} onClick={() => onDialog("tokens")} />
            </>
          )}
        </div>
      </div>
    </Modal>
  );
}
