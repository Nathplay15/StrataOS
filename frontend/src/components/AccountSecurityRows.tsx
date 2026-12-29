import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Ban, History, KeyRound, ShieldCheck } from "lucide-react";
import { api } from "../lib/api";
import type { Me } from "../lib/types";
import { useAction } from "../lib/hooks";
import { openAccountDialog } from "../lib/intent";
import { tr, trn } from "../lib/i18n";
import { requestTab } from "../pages/system/cp/tabs";
import { RowCard, RowList } from "./RowCard";
import { ErrorBox } from "./ui";

// Control Panel › Security › Account security: the main account protections
// as rows (title, current state, Manage or a switch). The detailed
// two-factor policy stays in its card under the rows.

type Admin = { username: string; totp: boolean; passkeys: number; securityKeys: number };
type Policy = { require: boolean; requireKey: boolean; keyUv: string; graceDays: number; admins: Admin[] };

export function AccountSecurityRows() {
  const qc = useQueryClient();
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me") }).data?.username;
  const { data } = useQuery({ queryKey: ["2fa-policy"], queryFn: () => api.get<Policy>("/api/security/2fa-policy") });
  const require = useAction((on: boolean) => api.put("/api/security/2fa-policy", { require: on, requireKey: on && data!.requireKey, keyUv: data!.keyUv, graceDays: data!.graceDays }),
    { success: tr("Saved"), onDone: () => qc.invalidateQueries({ queryKey: ["2fa-policy"] }) });
  const mine = data?.admins.find((a) => a.username === me);
  const methods = mine ? [
    mine.totp && tr("Authenticator app"),
    mine.passkeys > 0 && trn(mine.passkeys, "{0} passkey", "{0} passkeys"),
    mine.securityKeys > 0 && trn(mine.securityKeys, "{0} security key", "{0} security keys"),
  ].filter(Boolean).join(", ") : "";
  const manage = tr("Manage");
  return (
    <div className="mb-5">
      <ErrorBox error={require.error} />
      <RowList label={tr("Account security")}>
        <RowCard id="my-2fa" icon={<KeyRound size={19} />} title={tr("Two-factor sign-in for my account")}
          value={methods || tr("Not set up: a code or a passkey protects the account if the password leaks")} settingsLabel={manage} onSettings={() => openAccountDialog("2fa")} />
        {data && <RowCard id="require-2fa" icon={<ShieldCheck size={19} />} title={tr("Require two-factor for administrators")}
          value={data.require ? tr("On: administrators must set up a second factor") : tr("Off: administrators are only invited to set one up")}
          toggle={{ checked: data.require, disabled: require.isPending, onChange: (v) => require.mutate(v) }} />}
        <RowCard id="activity" icon={<History size={19} />} title={tr("Account activity")} value={tr("Devices and sessions signed in to my account")} settingsLabel={manage} onSettings={() => openAccountDialog("sessions")} />
        <RowCard id="blocking" icon={<Ban size={19} />} title={tr("Blocking after failed sign-ins")} value={tr("Addresses that fail to sign in too often are blocked for a while")} settingsLabel={manage} onSettings={() => requestTab("security", "blocking")} />
      </RowList>
    </div>
  );
}
