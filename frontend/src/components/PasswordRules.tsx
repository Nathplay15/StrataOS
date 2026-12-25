import { useQuery } from "@tanstack/react-query";
import { Check, X } from "lucide-react";
import { api } from "../lib/api";
import { BASE_POLICY, rules, strength, type PolicyView, type RuleId } from "../lib/passpolicy";
import { tr } from "../lib/i18n";

/** The password rules of the NAS (any signed-in person may read them). */
export function usePasswordPolicy(enabled = true): PolicyView {
  const q = useQuery({ queryKey: ["password-policy"], queryFn: () => api.get<PolicyView>("/api/password-policy"), staleTime: 60_000, enabled });
  return q.data ?? BASE_POLICY;
}

const ruleText = (id: RuleId, p: PolicyView) =>
  id === "length" ? tr("At least {0} characters", p.minLength)
    : id === "mixed" ? tr("At least three kinds of characters: lowercase letters, capital letters, digits, symbols")
    : id === "name" ? tr("Does not contain the login name")
    : tr("No line breaks and no colon (:)");

const strengthText = (s: number) => (s === 1 ? tr("Weak: a longer password is safer") : s === 2 ? tr("Good") : tr("Strong"));

/** Plain-language hints under a new password: each rule of the NAS ticked
 *  as it is met, and a rough strength. */
export function PasswordRules({ policy, name, password }: { policy: PolicyView; name: string; password: string }) {
  const list = rules(policy, name, password);
  const s = strength(password);
  return (
    <div className="mt-1.5 space-y-1 text-[12px]" data-password-rules>
      <ul className="space-y-0.5">
        {list.map((r) => (
          <li key={r.id} className={"flex items-center gap-1.5 " + (password && !r.ok ? "text-danger" : r.ok && password ? "text-ok" : "text-muted")}>
            {password && r.ok ? <Check size={13} /> : password ? <X size={13} /> : <span className="inline-block w-[13px] text-center">·</span>}
            {ruleText(r.id, policy)}
          </li>
        ))}
        {policy.noCommon && <li className="flex items-center gap-1.5 text-muted"><span className="inline-block w-[13px] text-center">·</span>{tr("Not a common password (like password1 or azertyuiop)")}</li>}
      </ul>
      {password && s > 0 && (
        <div className="flex items-center gap-2">
          <div className="flex gap-0.5" aria-hidden>
            {[1, 2, 3].map((i) => <span key={i} className={"h-1.5 w-6 rounded-full " + (i <= s ? (s === 1 ? "bg-warn" : "bg-ok") : "bg-line")} />)}
          </div>
          <span className={s === 1 ? "text-warn" : "text-ok"}>{strengthText(s)}</span>
        </div>
      )}
    </div>
  );
}
