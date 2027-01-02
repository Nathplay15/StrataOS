import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import QRCode from "qrcode";
import { useLinkBase } from "../lib/useLinkBase";
import { Copy, MonitorSmartphone, Maximize, Settings, Tablet, Trash2, Tv } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { copyText } from "../lib/clipboard";
import { locale, srv, tr } from "../lib/i18n";
import { DASH_SECTIONS, sectionLabel, wallURL, type DashSection, type DashSettings, type WallScreen } from "../lib/dashboard";
import { Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Spinner, Switch, useUI } from "../components/ui";
import { DashboardScreen, useDashboard } from "./tv/TvDashboard";

// The Family dashboard page: what the TV and the wall tablets show, for
// the signed-in account (a tablet signed in can simply stay on this page
// in full screen), the links of the wall tablets, and the administrator's
// settings (on/off, the parts shown, the parts hidden for kids profiles).

export default function FamilyDashboard({ me }: { me: Me }) {
  const admin = me.role === "admin";
  const q = useDashboard("page");
  const [wall, setWall] = useState(false);
  const [settings, setSettings] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const off = q.error instanceof ApiError && q.error.status === 403;
  return (
    <div className="space-y-4">
      <PageHeader title={tr("Family dashboard")} icon={<MonitorSmartphone size={20} />}
        subtitle={tr("One screen for the TV and a tablet on the wall: today's agenda, the weather, the shopping list, the family photos.")}
        actions={<>
          {q.data && <Button icon={<Maximize size={15} />} onClick={() => box.current?.requestFullscreen().catch(() => {})}>{tr("Full screen")}</Button>}
          {!off && <Button icon={<Tablet size={15} />} onClick={() => setWall(true)}>{tr("Wall tablet")}</Button>}
          {admin && <IconButton title={tr("Settings")} onClick={() => setSettings(true)}><Settings size={16} /></IconButton>}
        </>} />
      {off ? (
        <Empty icon={<MonitorSmartphone size={28} />} title={tr("The family dashboard is turned off.")} text={admin ? tr("Turn it on in the settings (gear button).") : tr("An administrator can turn it on.")} />
      ) : q.error ? <ErrorBox error={q.error} /> : !q.data ? <Spinner /> : (
        <>
          <Notice><span className="flex items-center gap-2"><Tv size={15} className="shrink-0" />{tr("On the TV plugged into the NAS, choose \"Family dashboard\" in the menu. Kids profiles see fewer parts.")}</span></Notice>
          <div ref={box} className="overflow-auto rounded-2xl bg-neutral-950">
            <DashboardScreen data={q.data} active={false} />
          </div>
        </>
      )}
      {wall && <WallModal onClose={() => setWall(false)} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}

function WallModal({ onClose }: { onClose: () => void }) {
  const { toast, confirm } = useUI();
  const qc = useQueryClient();
  const list = useQuery({ queryKey: ["dashboard-screens"], queryFn: () => api.get<WallScreen[]>("/api/dashboard/screens") });
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const { base } = useLinkBase(true);
  const [made, setMade] = useState<{ url: string; qr: string } | null>(null);
  const create = useAction(() => api.post<{ token: string; screen: WallScreen }>("/api/dashboard/screens", { name, password }), {
    onDone: async (r) => {
      const url = wallURL(base, r.token);
      setMade({ url, qr: await QRCode.toDataURL(url, { margin: 1, width: 240 }) });
      setPassword("");
      setName("");
    },
  });
  const remove = async (s: WallScreen) => {
    if (!(await confirm({ title: tr("Remove the screen \"{0}\"?", s.name), text: tr("Its link stops working at once."), confirm: tr("Remove"), danger: true }))) return;
    try {
      await api.del(`/api/dashboard/screens/${encodeURIComponent(s.id)}`);
      toast(tr("Screen removed"));
      void qc.invalidateQueries({ queryKey: ["dashboard-screens"] });
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
  };
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Tablet size={16} />{tr("Wall tablet")}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <div className="space-y-4 text-[13.5px]">
        <p>{tr("Make a link for a tablet on the wall: it shows your family dashboard in full screen, without signing in, and nothing else of the NAS.")}</p>
        {made ? (
          <div className="space-y-3 rounded-xl border border-line p-3">
            <p className="font-medium">{tr("Open this address on the tablet, then add it to its home screen.")}</p>
            <div className="flex flex-wrap items-center gap-4">
              <img src={made.qr} alt={tr("QR code of the link")} className="h-40 w-40 rounded bg-white p-1" />
              <div className="min-w-0 flex-1 space-y-2">
                <code className="block break-all rounded bg-panel-2 p-2 text-[12px]">{made.url}</code>
                <Button size="sm" icon={<Copy size={14} />} onClick={async () => toast((await copyText(made.url)) ? tr("Copied") : tr("Copy failed"))}>{tr("Copy")}</Button>
              </div>
            </div>
            <Notice tone="warn">{tr("Anyone who has this address sees this dashboard: keep it on the tablet only. It is shown only now.")}</Notice>
          </div>
        ) : (
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Name of the screen")}><Input value={name} maxLength={60} placeholder={tr("Kitchen")} onChange={(e) => setName(e.target.value)} /></Field>
            <Field label={tr("Your password")} hint={tr("Asked again because the link opens your dashboard.")}><Input type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} /></Field>
            <div className="sm:col-span-2"><Button variant="primary" disabled={!name.trim()} loading={create.isPending} onClick={() => create.mutate()}>{tr("Make the link")}</Button></div>
          </div>
        )}
        <div>
          <h3 className="mb-2 font-medium">{tr("My wall screens")}</h3>
          {!list.data ? <Spinner /> : !list.data.length ? <p className="text-muted">{tr("No wall screen yet.")}</p> : (
            <ul className="divide-y divide-line rounded-xl border border-line">
              {list.data.map((s) => (
                <li key={s.id} className="flex items-center gap-3 p-2.5">
                  <Tablet size={16} className="shrink-0 text-muted" />
                  <div className="min-w-0 flex-1">
                    <div className="truncate font-medium">{s.name}</div>
                    <div className="text-[12px] text-muted">{s.lastUsed ? tr("Last seen {0}", new Date(s.lastUsed).toLocaleString(locale)) : tr("Not used yet")}</div>
                  </div>
                  <IconButton title={tr("Remove")} onClick={() => remove(s)}><Trash2 size={15} /></IconButton>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const s = useQuery({ queryKey: ["dashboard-settings"], queryFn: () => api.get<DashSettings>("/api/dashboard/settings") });
  const [f, setF] = useState<DashSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/dashboard/settings", { off: f!.off, hidden: f!.hidden, kidsHidden: f!.kidsHidden }), {
    success: tr("Settings saved"),
    onDone: () => { void qc.invalidateQueries({ queryKey: ["ui"] }); onClose(); },
  });
  const toggle = (l: DashSection[], x: DashSection, on: boolean) => (on ? [...l.filter((y) => y !== x), x] : l.filter((y) => y !== x));
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Family dashboard settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("App turned on")} hint={tr("Turned off, it leaves the menus and the TV, and the wall tablet links stop working; nothing is deleted.")} />
          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <h3 className="mb-2 font-medium">{tr("Parts shown")}</h3>
              <div className="space-y-1.5">
                {DASH_SECTIONS.map((x) => <Checkbox key={x} checked={!f.hidden.includes(x)} onChange={(v) => setF({ ...f, hidden: toggle(f.hidden, x, !v) })} label={sectionLabel(x)} />)}
              </div>
            </div>
            <div>
              <h3 className="mb-2 font-medium">{tr("Hidden for kids profiles")}</h3>
              <div className="space-y-1.5">
                {DASH_SECTIONS.map((x) => <Checkbox key={x} checked={f.kidsHidden.includes(x)} onChange={(v) => setF({ ...f, kidsHidden: toggle(f.kidsHidden, x, v) })} label={sectionLabel(x)} />)}
              </div>
            </div>
          </div>
          <p className="text-muted">{tr("Each screen only shows what its account may open: the TV shows the TV account's calendars, lists and albums; a wall tablet those of the person who made its link.")}</p>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}
