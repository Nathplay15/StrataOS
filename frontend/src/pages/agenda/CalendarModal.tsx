import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import type { AgendaCalendar } from "../../lib/agenda";
import type { Me } from "../../lib/types";
import { Button, Checkbox, ErrorBox, Field, Input, Modal, Switch, useUI } from "../../components/ui";

export const COLORS = ["#3b82f6", "#10b981", "#f59e0b", "#ef4444", "#8b5cf6", "#ec4899", "#14b8a6", "#64748b"];

type Who = "me" | "everyone" | "people";

/** Creates a calendar, or changes one: name, color, who sees it. */
export function CalendarModal({ cal, onClose }: { me: Me; cal: AgendaCalendar | null; onClose: () => void }) {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const manage = !cal || cal.manage;
  const family = cal?.kind === "family";
  const [name, setName] = useState(cal?.name ?? "");
  const [color, setColor] = useState(cal?.color ?? COLORS[1]);
  const [who, setWho] = useState<Who>(cal?.everyone ? "everyone" : cal?.users?.length || cal?.groups?.length ? "people" : family ? "everyone" : "me");
  const [users, setUsers] = useState<string[]>(cal?.users ?? []);
  const [groups, setGroups] = useState<string[]>(cal?.groups ?? []);
  const [muted, setMuted] = useState(!!cal?.muted);
  const people = useQuery({ queryKey: ["agenda-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/agenda/people"), enabled: manage });
  const done = () => {
    qc.invalidateQueries({ queryKey: ["agenda"] });
    qc.invalidateQueries({ queryKey: ["agenda-events"] });
    onClose();
  };
  const body = () => ({ name, color, everyone: who === "everyone", users: who === "people" ? users : [], groups: who === "people" ? groups : [] });
  const save = useAction(() => (cal ? api.put(`/api/agenda/calendars/${cal.id}`, body()) : api.post("/api/agenda/calendars", body())), { success: tr("Saved"), onDone: done });
  const mute = useAction((muted: boolean) => api.put(`/api/agenda/calendars/${cal!.id}/mute`, { muted }), { onDone: () => qc.invalidateQueries({ queryKey: ["agenda"] }) });
  const del = useAction(() => api.del(`/api/agenda/calendars/${cal!.id}`), { success: tr("Deleted"), onDone: done });
  const toggle = (l: string[], v: string) => (l.includes(v) ? l.filter((x) => x !== v) : [...l, v]);

  const remove = async () => {
    if (await confirm({ title: tr("Delete the calendar “{0}”?", cal!.name), text: tr("Its events disappear for everyone who shares it and from the phones. The NAS keeps a copy for 30 days; download it first (.ics) if you want to keep it."), confirm: tr("Delete"), danger: true })) del.mutate();
  };

  return (
    <Modal open onClose={onClose} title={cal ? tr("Calendar settings") : tr("New calendar")} footer={<>
      {cal && cal.kind === "mine" && <Button variant="danger" className="mr-auto" icon={<Trash2 size={14} />} loading={del.isPending} onClick={remove}>{tr("Delete")}</Button>}
      <Button onClick={onClose}>{manage ? tr("Cancel") : tr("Close")}</Button>
      {manage && <Button variant="primary" loading={save.isPending} disabled={!family && !name.trim()} onClick={() => save.mutate()}>{tr("Save")}</Button>}
    </>}>
      <div className="space-y-4">
        {manage ? (
          <>
            <Field label={tr("Name")}>
              <Input autoFocus value={name} maxLength={60} onChange={(e) => setName(e.target.value)} placeholder={family ? tr("Family") : tr("Holidays, sports, work…")} />
            </Field>
            <Field label={tr("Color")}>
              <div className="flex flex-wrap gap-2" role="radiogroup" aria-label={tr("Color")}>
                {COLORS.map((c) => (
                  <button key={c} type="button" role="radio" aria-checked={color === c} aria-label={c} onClick={() => setColor(c)} className={`h-7 w-7 rounded-full border-2 ${color === c ? "border-fg" : "border-transparent"}`} style={{ background: c }} />
                ))}
              </div>
            </Field>
            <Field label={tr("Who sees it and can add events")}>
              <div className="space-y-2 text-[13px]">
                {!family && <label className="flex items-center gap-2"><input type="radio" checked={who === "me"} onChange={() => setWho("me")} />{tr("Only me")}</label>}
                <label className="flex items-center gap-2"><input type="radio" checked={who === "everyone"} onChange={() => setWho("everyone")} />{tr("Everyone on the NAS")}</label>
                <label className="flex items-center gap-2"><input type="radio" checked={who === "people"} onChange={() => setWho("people")} />{tr("Chosen people or groups")}</label>
              </div>
            </Field>
            {who === "people" && (
              <div className="grid gap-4 sm:grid-cols-2">
                <div>
                  <div className="mb-1.5 text-[12.5px] font-medium text-muted">{tr("People")}</div>
                  <div className="max-h-48 space-y-1 overflow-y-auto">
                    {(people.data?.users ?? []).map((u) => <Checkbox key={u} checked={users.includes(u)} onChange={() => setUsers(toggle(users, u))} label={u} />)}
                    {people.data && !people.data.users.length && <p className="text-[12.5px] text-muted">{tr("No other account on the NAS.")}</p>}
                  </div>
                </div>
                <div>
                  <div className="mb-1.5 text-[12.5px] font-medium text-muted">{tr("Groups")}</div>
                  <div className="max-h-48 space-y-1 overflow-y-auto">
                    {(people.data?.groups ?? []).map((g) => <Checkbox key={g} checked={groups.includes(g)} onChange={() => setGroups(toggle(groups, g))} label={g} />)}
                    {people.data && !people.data.groups.length && <p className="text-[12.5px] text-muted">{tr("You are in no group.")}</p>}
                  </div>
                </div>
              </div>
            )}
          </>
        ) : (
          <p className="text-[13.5px]">{cal?.kind === "family" ? tr("The family calendar is seen by everyone on the NAS. An administrator can rename it or choose who sees it.") : tr("Shared with you by {0}. Only they can rename it or choose who sees it.", cal?.owner ?? "")}</p>
        )}
        {cal && cal.kind !== "personal" && (
          <Switch checked={!muted} onChange={(v) => { setMuted(!v); mute.mutate(!v); }} label={tr("Reminders of this calendar")} hint={tr("Turn off to stop receiving the reminders of its events on your devices; the others still get them.")} />
        )}
        <ErrorBox error={save.error ?? del.error ?? people.error} />
      </div>
    </Modal>
  );
}
