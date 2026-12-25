import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { LogOut, Power, RefreshCcw, SlidersHorizontal, UserRound } from "lucide-react";
import { api } from "../lib/api";
import type { Me } from "../lib/types";
import { tr } from "../lib/i18n";
import { MenuItem, useUI } from "../components/ui";
import { focusFirstItem, menuKeys, useDismiss } from "../lib/a11y";
import { useAccountDialog, type AccountDialog } from "../lib/intent";
import { PasswordModal } from "../components/Layout";
import { TwoFactorModal } from "../components/TwoFactor";
import { PasskeysModal } from "../components/Passkeys";
import { SecurityKeysModal } from "../components/SecurityKeys";
import { S3KeysModal } from "../components/S3Keys";
import { MyMailModal } from "../components/MyMail";
import { MyAppsModal } from "../components/MyApps";
import { MobileDevicesModal } from "../components/MobileDevices";
import { AppearanceModal } from "../components/Appearance";
import { ApiTokensModal } from "../components/ApiTokens";
import { SessionsModal } from "../components/Sessions";
import { AccountWindow, type AccountSection } from "./AccountWindow";
import { PersonalWindow, type PersonalSection } from "./PersonalWindow";
import { avatarInitial } from "../lib/avatar";

// The account button at the right of the top bar ("Me"): the name opens the
// Account window, then Personal, restart and shut down (administrators) and
// sign out. The settings themselves are in the two windows, which open the
// existing dialogs (password, two-factor, appearance…).

type MeWindow = { kind: "account"; section?: AccountSection } | { kind: "personal"; section?: PersonalSection };

/** Opens the Account or Personal window from anywhere in the desktop (the desktop menu, a widget…). */
export function openMeWindow(w: MeWindow) {
  window.dispatchEvent(new CustomEvent("strata:me-window", { detail: w }));
}

export function Avatar({ me, size = 28 }: { me: Me; size?: number }) {
  return (
    <span aria-hidden className="flex shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-accent to-accent-2 font-semibold text-white" style={{ width: size, height: size, fontSize: size * 0.43 }}>
      {avatarInitial(me)}
    </span>
  );
}

export function MeButton({ me }: { me: Me }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  useDismiss(ref, open, () => { setOpen(false); button.current?.focus(); });
  const { confirm } = useUI();
  const qc = useQueryClient();
  const go = (w: MeWindow) => { setOpen(false); openMeWindow(w); };
  const power = async (action: "reboot" | "poweroff") => {
    setOpen(false);
    if (await confirm({ title: action === "reboot" ? tr("Restart the NAS?") : tr("Shut down the NAS?"), text: tr("Shares and applications will be interrupted."), danger: true, confirm: action === "reboot" ? tr("Restart") : tr("Shut down") })) await api.post(`/api/system/power/${action}`);
  };
  const name = me.fullName || me.username;
  return (
    <div className="relative" ref={ref}>
      <button ref={button} type="button" onClick={() => setOpen(!open)} aria-haspopup="menu" aria-expanded={open} aria-label={tr("Account menu of {0}", name)} title={name} className="flex h-8 w-8 items-center justify-center rounded-full hover:ring-2 hover:ring-dk-active">
        <Avatar me={me} size={26} />
      </button>
      {open && (
        <div role="menu" aria-label={tr("Account")} ref={focusFirstItem} onKeyDown={menuKeys} className="card card-raised absolute right-0 top-10 z-[9999] w-64 p-1.5 text-[13px] text-fg">
          <button type="button" role="menuitem" data-account-header onClick={() => go({ kind: "account" })} className="mb-1 flex w-full items-center gap-3 rounded-lg px-2.5 py-2 text-left outline-none hover:bg-field focus-visible:bg-field">
            <Avatar me={me} size={36} />
            <span className="min-w-0">
              <span className="block truncate font-semibold">{name}</span>
              <span className="block truncate text-[12px] text-muted">{me.role === "admin" ? tr("Administrator") : tr("User")} · {me.username}</span>
            </span>
          </button>
          <MenuItem icon={<UserRound size={15} />} onClick={() => go({ kind: "account" })}>{tr("Account")}</MenuItem>
          <MenuItem icon={<SlidersHorizontal size={15} />} onClick={() => go({ kind: "personal" })}>{tr("Personal")}</MenuItem>
          {me.role === "admin" && (
            <>
              <div role="separator" className="my-1 border-t border-line" />
              <MenuItem icon={<RefreshCcw size={15} />} onClick={() => power("reboot")}>{tr("Restart")}</MenuItem>
              <MenuItem icon={<Power size={15} />} onClick={() => power("poweroff")}>{tr("Shut down")}</MenuItem>
            </>
          )}
          <div role="separator" className="my-1 border-t border-line" />
          <MenuItem danger icon={<LogOut size={15} />} onClick={async () => { await api.post("/api/logout").catch(() => {}); qc.clear(); window.location.href = "/"; }}>{tr("Sign out")}</MenuItem>
        </div>
      )}
    </div>
  );
}

/**
 * The Account and Personal windows and the dialogs they open. While a dialog
 * is open its window steps aside, and comes back when it closes. Links of
 * the pages (openAccountDialog) open the dialogs directly.
 */
export function MeDialogs({ me, onWidgets }: { me: Me; onWidgets: () => void }) {
  const [win, setWin] = useState<MeWindow | null>(null);
  const [dialog, setDialog] = useState<AccountDialog | null>(null);
  useAccountDialog((d) => (d === "widgets" ? onWidgets() : setDialog(d)));
  useEffect(() => {
    const h = (e: Event) => setWin((e as CustomEvent<MeWindow>).detail);
    window.addEventListener("strata:me-window", h);
    return () => window.removeEventListener("strata:me-window", h);
  }, []);
  const close = () => setDialog(null);
  const is = (d: AccountDialog) => dialog === d;
  return (
    <>
      {win?.kind === "account" && <AccountWindow me={me} open={!dialog} section={win.section} onSection={(section) => setWin({ kind: "account", section })} onDialog={setDialog} onClose={() => setWin(null)} />}
      {win?.kind === "personal" && <PersonalWindow me={me} open={!dialog} section={win.section} onSection={(section) => setWin({ kind: "personal", section })} onDialog={setDialog} onWidgets={onWidgets} onClose={() => setWin(null)} />}
      <PasswordModal open={is("password")} onClose={close} />
      <TwoFactorModal open={is("2fa")} onClose={close} />
      <PasskeysModal open={is("passkeys")} onClose={close} />
      <SecurityKeysModal open={is("securitykeys")} onClose={close} />
      <S3KeysModal open={is("s3")} onClose={close} />
      <ApiTokensModal open={is("tokens")} onClose={close} />
      <MyMailModal open={is("mail")} onClose={close} />
      <MyAppsModal open={is("apps")} onClose={close} />
      <MobileDevicesModal open={is("devices")} onClose={close} />
      <SessionsModal open={is("sessions")} onClose={close} me={me} />
      <AppearanceModal open={is("appearance")} onClose={close} />
    </>
  );
}
