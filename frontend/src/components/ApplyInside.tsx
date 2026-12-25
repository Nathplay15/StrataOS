import { useId } from "react";
import { tr } from "../lib/i18n";
import { ConfirmPassword } from "./ConfirmPassword";

/** What rights changed on a folder do to what is inside it (server:
 *  api/h_perms_sub.go, acl.ApplyTree). */
export type ApplyMode = "merge" | "overwrite" | "none";

/** Merge is the default: what is set here also applies inside, and the
 *  rights given on a subfolder to other people stay. */
export const DEFAULT_APPLY: ApplyMode = "merge";

/** The choice of an apply mode, one plain sentence each. wholeShare: the
 *  folder is a whole shared folder, where Overwrite asks for the password
 *  again (password/onPassword). */
export function ApplyInside({ value, onChange, wholeShare, password, onPassword, disabled }: {
  value: ApplyMode;
  onChange: (m: ApplyMode) => void;
  wholeShare?: boolean;
  password?: string;
  onPassword?: (p: string) => void;
  disabled?: boolean;
}) {
  const name = useId();
  const opts: { id: ApplyMode; label: string; text: string }[] = [
    { id: "merge", label: tr("Merge (recommended)"), text: tr("Subfolders and files get these rights too; rights given to other people on a subfolder are kept.") },
    { id: "overwrite", label: tr("Overwrite"), text: tr("Subfolders and files get exactly these rights; any other right set inside is removed.") },
    { id: "none", label: tr("This folder only"), text: tr("Only this folder changes; what is already inside keeps its rights, new files follow this folder.") },
  ];
  return (
    <fieldset data-apply-inside className="space-y-2" disabled={disabled}>
      <legend className="mb-1 text-[12.5px] font-medium">{tr("What is inside")}</legend>
      {opts.map((o) => (
        <label key={o.id} className="flex cursor-pointer items-start gap-2.5 rounded-[var(--radius-ctl)] border border-line px-3 py-2 text-[13px] has-[:checked]:border-accent">
          <input type="radio" name={name} value={o.id} className="mt-1" checked={value === o.id} onChange={() => onChange(o.id)} data-apply-mode={o.id} />
          <span className="min-w-0">
            <span className="font-medium">{o.label}</span>
            <span className="block text-[12px] text-muted">{o.text}</span>
          </span>
        </label>
      ))}
      {value === "overwrite" && wholeShare && onPassword && (
        <div className="pt-1">
          <p className="mb-2 text-[12px] text-muted">{tr("This replaces every right set inside the whole shared folder.")}</p>
          <ConfirmPassword value={password ?? ""} onChange={onPassword} />
        </div>
      )}
    </fieldset>
  );
}
