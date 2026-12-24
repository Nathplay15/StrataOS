import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { User as UserIcon, Users as UsersIcon } from "lucide-react";
import { api } from "../lib/api";
import type { Perm } from "../lib/types";
import { tr } from "../lib/i18n";
import { Input } from "./ui";
import { PermPicker } from "./PermPicker";

/** Rights of domain (Active Directory / LDAP) users and groups, with a search box. */
export function DomainPerms({ perms, local, setPerm }: { perms: Record<string, Perm>; local: Set<string>; setPerm: (who: string, p?: Perm) => void }) {
  const dir = useQuery({ queryKey: ["directory"], queryFn: () => api.get<{ joined: boolean; config: { type: string; workgroup: string } }>("/api/directory") });
  const [q, setQ] = useState("");
  const search = useQuery({ queryKey: ["directory-search", q], queryFn: () => api.get<{ users: string[]; groups: string[] }>(`/api/directory/search?q=${encodeURIComponent(q)}`), enabled: !!dir.data?.joined && q.length >= 2 });
  const extra = Object.keys(perms).filter((k) => !local.has(k));
  if (!dir.data?.joined && extra.length === 0) return null;
  const results = [...(search.data?.users ?? []), ...(search.data?.groups ?? []).map((g) => "@" + g)].filter((n) => !(n in perms)).slice(0, 12);
  return (
    <div className="mt-3 rounded-[var(--radius-card)] border border-line">
      <div className="border-b border-line px-4 py-2.5 text-[12.5px] font-medium text-muted">{tr("Directory accounts")}{" "}{dir.data?.joined ? `(${dir.data.config.type === "ad" ? dir.data.config.workgroup : "LDAP"})` : tr("(directory left)")}</div>
      {extra.map((who) => (
        <div key={who} className="flex flex-wrap items-center justify-between gap-3 px-4 py-2.5">
          <span className="flex items-center gap-2">{who.startsWith("@") ? <UsersIcon size={15} className="text-accent" /> : <UserIcon size={15} className="text-muted" />}{who}</span>
          <PermPicker label={who} value={perms[who]} onChange={(p) => setPerm(who, p)} />
        </div>
      ))}
      {dir.data?.joined && (
        <div className="space-y-2 px-4 py-3">
          <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={tr("Search for a domain user or group…")} />
          {results.map((n) => (
            <button key={n} type="button" onClick={() => { setPerm(n, "ro"); setQ(""); }} className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-[13px] hover:bg-field">
              {n.startsWith("@") ? <UsersIcon size={14} className="text-accent" /> : <UserIcon size={14} className="text-muted" />}{n}<span className="text-muted ml-auto text-[11.5px]">{tr("add")}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
