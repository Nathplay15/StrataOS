import { useQuery } from "@tanstack/react-query";
import { api } from "../lib/api";
import type { Me } from "../lib/types";
import { tr } from "../lib/i18n";
import { Field, Input } from "./ui";

/** Whether the account must type its password again for a sensitive action
 *  (creating a token, an S3 key, a pairing code, a second factor). An
 *  account created by an identity provider has no password: the server then
 *  asks for a session opened in the last 15 minutes instead. */
export function useNeedPassword(): boolean {
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me") }).data;
  return !me?.noPassword;
}

/** The password confirmation field of those actions (nothing to type for an
 *  account without a password). */
export function ConfirmPassword({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const need = useNeedPassword();
  if (!need) return null;
  return (
    <Field label={tr("Confirm your password")}>
      <Input type="password" autoComplete="current-password" value={value} onChange={(e) => onChange(e.target.value)} />
    </Field>
  );
}
