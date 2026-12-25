import type { Perm, Share } from "../lib/types";
import { api } from "../lib/api";
import { tr } from "../lib/i18n";
import { accessOf, whoLabel } from "../lib/shares";
import { PermPicker } from "./PermPicker";

export type AccessMap = Record<string, Perm | undefined>;

/** The own right of a user ("bob") or a group ("@family") on each shared folder. */
export const accessFor = (shares: Share[], who: string): AccessMap => Object.fromEntries(shares.map((sh) => [sh.name, who ? sh.permissions[who] : undefined]));

/** The rights of a share with the own right of who set (or removed). */
function withOwn(perms: Record<string, Perm>, who: string, own?: Perm): Record<string, Perm> {
  const out = { ...perms };
  if (own) out[who] = own; else delete out[who];
  return out;
}

/** Saves the rights changed in a FolderAccess table, one shared folder at a time. */
export async function saveFolderAccess(shares: Share[], who: string, access: AccessMap) {
  for (const sh of shares) {
    const want = access[sh.name];
    if (want === sh.permissions[who]) continue;
    const permissions = { ...sh.permissions };
    if (want) permissions[who] = want; else delete permissions[who];
    await api.put(`/api/shares/${encodeURIComponent(sh.name)}`, { ...sh, permissions });
  }
}

/** One row per shared folder with the right of one user or group on it.
 *  For a user (groups given), a folder left unset says what applies instead
 *  ("Read only through Group family"). */
export function FolderAccess({ shares, who, groups, value, onChange }: { shares: Share[]; who: string; groups?: string[]; value: AccessMap; onChange: (v: AccessMap) => void }) {
  if (!shares.length) return <p className="text-[13px] text-muted">{tr("No shared folder yet.")}</p>;
  return (
    <div className="divide-y divide-line rounded-[var(--radius-card)] border border-line" data-folder-access>
      {shares.map((sh) => {
        const own = value[sh.name];
        const eff = groups && !who.startsWith("@") ? accessOf({ ...sh, permissions: withOwn(sh.permissions, who, own) }, who, groups) : null;
        return (
          <div key={sh.name} className="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-3 py-2 text-[13px]">
            <div className="min-w-[120px] flex-1">
              <div className="font-medium">{sh.name}</div>
              {!own && eff?.via && eff.perm !== "none" && <div className="text-muted text-[11.5px]">{eff.perm === "rw" ? tr("Read and write through {0}", whoLabel(eff.via)) : tr("Read only through {0}", whoLabel(eff.via))}</div>}
            </div>
            <PermPicker label={sh.name} value={own} onChange={(p) => onChange({ ...value, [sh.name]: p })} />
          </div>
        );
      })}
    </div>
  );
}
