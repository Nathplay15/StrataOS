import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Baby, Clock, ExternalLink, Hourglass, Moon, Pencil, Play, Plus, ShieldHalf, Trash2, Wifi, WifiOff } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { Badge, Button, Card, Details, Empty, ErrorBox, Field, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, useUI } from "../../components/ui";
import { AppLink } from "../../components/AppLink";
import { locale, tr } from "../../lib/i18n";
import { byChild, daysText, minutesUntil, normMac, overnight, randomMac, sameRule, RULE_PRESETS, type Client, type Config, type Device, type Filter, type Rule, type Status, type View } from "../../lib/parental";

const dayName = (d: number) => new Intl.DateTimeFormat(locale, { weekday: "short" }).format(new Date(2026, 0, 4 + d));

/** "18:30" today, "Thu 07:00" another day. */
function when(iso: string | undefined, now: Date): string {
  if (!iso) return "";
  const d = new Date(iso);
  const time = new Intl.DateTimeFormat(locale, { hour: "2-digit", minute: "2-digit" }).format(d);
  if (d.toDateString() === now.toDateString()) return time;
  return `${new Intl.DateTimeFormat(locale, { weekday: "short" }).format(d)} ${time}`;
}

const presetName = (id: string) => ({
  school: tr("School nights (Sunday to Thursday, 21:00 → 07:00)"),
  night: tr("Every night (22:00 → 07:00)"),
  weekend: tr("Weekend nights (Friday and Saturday, 23:00 → 08:00)"),
  "school-day": tr("School hours (8:30 → 16:30, not Wednesday)"),
})[id] ?? id;

const filterName = (f: Filter | undefined) => (f === "family" ? tr("Family filter") : f === "strict" ? tr("Strict filter") : tr("No filter"));

function StatusBadge({ st, now }: { st?: Status; now: Date }) {
  if (!st) return null;
  if (st.blocked && st.reason === "paused") return <Badge tone="danger" dot>{st.until ? tr("Paused until {0}", when(st.until, now)) : tr("Paused")}</Badge>;
  if (st.blocked) return <Badge tone="warn" dot>{tr("No Internet until {0}", when(st.until, now))}</Badge>;
  if (st.bonus) return <Badge tone="accent" dot>{tr("Extra time until {0}", when(st.bonus, now))}</Badge>;
  return <Badge tone="ok" dot>{tr("Internet on")}</Badge>;
}

export default function Parental() {
  const { confirm } = useUI();
  const { data, isLoading, error } = useQuery({ queryKey: ["parental"], queryFn: () => api.get<View>("/api/parental"), refetchInterval: 15000 });
  const [edit, setEdit] = useState<{ device: Device; isNew: boolean } | null>(null);
  const put = useAction((c: Config) => api.put<View>("/api/parental", c), { success: tr("Parental control saved"), onDone: () => setEdit(null) });
  const pause = useAction((a: { mac?: string; child?: string; minutes: number }) => api.post("/api/parental/pause", a), { success: tr("Internet paused") });
  const resume = useAction((a: { mac?: string; child?: string }) => api.post("/api/parental/resume", a), { success: tr("Internet resumed") });
  const bonus = useAction((a: { mac: string; minutes: number }) => api.post("/api/parental/bonus", a), { success: tr("Extra time granted") });

  const header = <PageHeader title={tr("Parental control")} subtitle={tr("Internet time and a content filter for the children's devices")} icon={<Baby size={20} />} actions={data && <Button variant="primary" icon={<Plus size={15} />} onClick={() => setEdit({ device: { mac: "", name: "", child: "", filter: "family", rules: [RULE_PRESETS[0].rule] }, isNew: true })}>{tr("Add a device")}</Button>} />;
  if (isLoading || !data) return <div>{header}<ErrorBox error={error} /><Spinner /></div>;

  const now = new Date();
  const cfg = data.config;
  const status = (mac: string) => data.status.find((s) => s.mac === mac);
  const save = (devices: Device[], enabled = cfg.enabled) => put.mutate({ enabled, devices });
  const remove = async (d: Device) => {
    if (await confirm({ title: tr("Remove {0}?", d.name), text: tr("Its time slots and filter are deleted; the device gets the Internet normally again."), danger: true })) save(cfg.devices.filter((x) => x.mac !== d.mac));
  };
  const pauseMenu = (target: { mac?: string; child?: string }, self: boolean) => (
    <Select aria-label={tr("Pause the Internet")} className="w-auto" value="" disabled={!cfg.enabled || self || pause.isPending} onChange={(e) => { const v = e.target.value; if (v) pause.mutate({ ...target, minutes: v === "morning" ? minutesUntil("07:00", new Date()) : +v }); }}>
      <option value="">{tr("Pause…")}</option>
      <option value="30">{tr("30 minutes")}</option>
      <option value="60">{tr("1 hour")}</option>
      <option value="120">{tr("2 hours")}</option>
      <option value="morning">{tr("Until tomorrow 7:00")}</option>
      <option value="0">{tr("Until I resume it")}</option>
    </Select>
  );

  return (
    <div>
      {header}
      <ErrorBox error={put.error ?? pause.error ?? resume.error ?? bonus.error} />
      <div className="space-y-4">
        {!data.hotspot && (
          <Notice tone="warn">
            <div>
              <div className="font-medium">{tr("The rules only apply to devices connected to the NAS's Wi-Fi hotspot.")}</div>
              <div className="mt-1">{tr("The NAS is not your Internet box: it can only control the traffic that goes through it. Turn on its Wi-Fi hotspot (Network → Wi-Fi), then connect the children's devices to it rather than to the box.")}</div>
              <AppLink to="/system/network"><Button className="mt-2" size="sm" icon={<ExternalLink size={13} />}>{tr("Open the network settings")}</Button></AppLink>
            </div>
          </Notice>
        )}
        {data.error && <Notice tone="warn">{tr("The rules are not in force: {0}", data.error)}</Notice>}
        {!data.error && cfg.enabled && !data.applied && <Notice tone="warn">{tr("The rules are not loaded right now; the NAS tries again within a minute.")}</Notice>}

        <Card>
          <div className="space-y-3">
            <Switch checked={cfg.enabled} onChange={(v) => save(cfg.devices, v)} disabled={put.isPending} label={tr("Parental control on")} hint={tr("Off: every device has the Internet normally; the devices and time slots are kept.")} />
            <Details label={tr("What it can and cannot do")}>
              <ul className="mt-1 list-disc space-y-1 pl-5 text-[12.5px]">
                <li>{tr("It works on devices connected to the NAS's Wi-Fi hotspot. A device on the box's Wi-Fi, on mobile data (4G/5G) or at a friend's house is out of its reach.")}</li>
                <li>{tr("Devices are recognized by their MAC address. Phones and computers often use a \"private address\" that changes from one Wi-Fi network to another, and sometimes over time: turn it off for the NAS hotspot in the child's Wi-Fi settings, otherwise the device may look new.")}</li>
                <li>{tr("The filter works through name resolution (DNS): a VPN app, a browser using \"secure DNS\" (DNS over HTTPS) or a proxy can get around it. The strict filter also blocks most VPN and proxy sites.")}</li>
                <li>{tr("With a filter, the device's DNS queries go to a public family filtering service ({0} or {1}) instead of your usual one.", data.resolvers.family ?? "", data.resolvers.strict ?? "")}</li>
                <li>{tr("The NAS itself (files, photos, media) stays reachable from every device: only the Internet is cut.")}</li>
                <li>{tr("A determined child can get around it by changing networks: talking about the rules works better than any filter.")}</li>
              </ul>
            </Details>
          </div>
        </Card>

        {cfg.devices.length === 0 ? (
          <Card><Empty icon={<Baby />} title={tr("No device yet")} text={tr("Add a child's tablet, phone or console: choose it in the list of devices seen by the NAS.")} /></Card>
        ) : byChild(cfg.devices).map((g) => {
          const anyPaused = g.devices.some((d) => d.paused);
          return (
            <Card key={g.child || g.devices[0].mac} title={g.child ? <span className="flex items-center gap-2"><Baby size={16} className="text-accent" />{g.child}</span> : undefined}
              actions={g.child && g.devices.length > 1 ? <div className="flex flex-wrap gap-2">{anyPaused ? <Button size="sm" icon={<Play size={14} />} loading={resume.isPending} onClick={() => resume.mutate({ child: g.child })}>{tr("Resume all")}</Button> : pauseMenu({ child: g.child }, g.devices.some((d) => d.mac === data.myMac))}</div> : undefined}>
              <div className="divide-y divide-line">
                {g.devices.map((d) => {
                  const st = status(d.mac);
                  const seen = data.seen[d.mac];
                  const self = d.mac === data.myMac;
                  return (
                    <div key={d.mac} className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0 sm:flex-row sm:items-center">
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-medium">{d.name}</span>
                          {cfg.enabled ? <StatusBadge st={st} now={now} /> : <Badge>{tr("Not controlled")}</Badge>}
                          {self && <Badge tone="accent">{tr("This device")}</Badge>}
                        </div>
                        <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] text-muted">
                          <span className="flex items-center gap-1"><ShieldHalf size={12} />{filterName(d.filter)}</span>
                          {d.rules.length > 0 && <span className="flex items-center gap-1"><Moon size={12} />{d.rules.map((r) => `${daysText(r.days, dayName, tr("every day"))} ${r.from}→${r.to}`).join(" · ")}</span>}
                          {cfg.enabled && st && !st.blocked && st.nextOff && <span className="flex items-center gap-1"><Clock size={12} />{tr("Next cut: {0}", when(st.nextOff, now))}</span>}
                          {seen ? (seen.viaNas ? <span className="flex items-center gap-1 text-ok"><Wifi size={12} />{tr("On the NAS hotspot")}</span> : <span className="flex items-center gap-1 text-warn"><WifiOff size={12} />{tr("Seen on the box's network: the rules do not reach it")}</span>) : <span className="flex items-center gap-1"><WifiOff size={12} />{tr("Not connected now")}</span>}
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        {d.paused ? <Button size="sm" variant="primary" icon={<Play size={14} />} loading={resume.isPending && resume.variables?.mac === d.mac} onClick={() => resume.mutate({ mac: d.mac })}>{tr("Resume")}</Button> : pauseMenu({ mac: d.mac }, self)}
                        {cfg.enabled && st?.blocked && st.reason === "schedule" && <Button size="sm" icon={<Hourglass size={14} />} loading={bonus.isPending} onClick={() => bonus.mutate({ mac: d.mac, minutes: 30 })}>{tr("+30 minutes")}</Button>}
                        {st?.bonus && <Button size="sm" variant="ghost" onClick={() => bonus.mutate({ mac: d.mac, minutes: 0 })}>{tr("End the extra time")}</Button>}
                        <Button size="sm" variant="ghost" icon={<Pencil size={14} />} aria-label={tr("Edit")} title={tr("Edit")} onClick={() => setEdit({ device: structuredClone(d), isNew: false })} />
                        <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} aria-label={tr("Remove")} title={tr("Remove")} onClick={() => remove(d)} />
                      </div>
                    </div>
                  );
                })}
              </div>
            </Card>
          );
        })}
      </div>

      {edit && <DeviceModal key={edit.device.mac || "new"} view={data} start={edit.device} isNew={edit.isNew} saving={put.isPending} error={put.error}
        onClose={() => { setEdit(null); put.reset(); }}
        onSave={(d) => save(edit.isNew ? [...cfg.devices, d] : cfg.devices.map((x) => (x.mac === edit.device.mac ? d : x)))} />}
    </div>
  );
}

function clientLabel(c: Client): string {
  const name = c.hostname || tr("Unnamed device");
  return `${name} · ${c.ips[0] ?? c.mac}${c.viaNas ? "" : ` (${tr("box network")})`}`;
}

function DeviceModal({ view, start, isNew, saving, error, onClose, onSave }: { view: View; start: Device; isNew: boolean; saving: boolean; error: Error | null; onClose: () => void; onSave: (d: Device) => void }) {
  const [d, setD] = useState<Device>(start);
  const [manual, setManual] = useState(false);
  const taken = new Set(view.config.devices.map((x) => x.mac).filter((m) => m !== start.mac));
  const choices = view.clients.filter((c) => !taken.has(c.mac));
  const mac = normMac(d.mac);
  const protectedWhy = mac ? view.protected[mac] : undefined;
  const problem = !d.name.trim() ? tr("Give the device a name.") : !mac ? tr("Choose a device or type its MAC address.") : taken.has(mac) ? tr("This device is already in the list.") : protectedWhy ? tr("This address is the NAS itself or your box: it cannot be controlled.") : d.rules.some((r) => !r.days.length || r.from === r.to) ? tr("Each time slot needs at least one day and two different times.") : "";
  const setRule = (i: number, r: Partial<Rule>) => setD({ ...d, rules: d.rules.map((x, j) => (j === i ? { ...x, ...r } : x)) });
  const pick = (m: string) => {
    const c = view.clients.find((x) => x.mac === m);
    setD({ ...d, mac: m, name: d.name || c?.hostname || "" });
  };

  return (
    <Modal open wide onClose={onClose} title={isNew ? tr("Add a device") : tr("Edit {0}", start.name)}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" disabled={!!problem} loading={saving} onClick={() => onSave({ ...d, mac, name: d.name.trim(), child: (d.child ?? "").trim() })}>{tr("Save")}</Button></>}>
      <div className="space-y-4">
        <ErrorBox error={error} />
        {isNew && !manual ? (
          <Field label={tr("Device")} hint={choices.length ? tr("Devices the NAS sees now. Connect the device to the NAS hotspot first if it is not in the list.") : undefined}>
            {choices.length ? (
              <Select value={d.mac} onChange={(e) => pick(e.target.value)}>
                <option value="">{tr("Choose a device…")}</option>
                {choices.map((c) => <option key={c.mac} value={c.mac}>{clientLabel(c)}{c.mac === view.myMac ? ` — ${tr("this device")}` : ""}</option>)}
              </Select>
            ) : <div className="text-[13px] text-muted">{tr("The NAS sees no device right now.")}</div>}
            <button type="button" className="mt-1.5 text-[12px] text-accent hover:underline" onClick={() => setManual(true)}>{tr("Type a MAC address instead")}</button>
          </Field>
        ) : (
          <Field label={tr("MAC address")} hint={tr("Written on the device, in its Wi-Fi or \"About\" settings.")}>
            <Input className="mono" placeholder="aa:bb:cc:dd:ee:ff" value={d.mac} disabled={!isNew} onChange={(e) => setD({ ...d, mac: e.target.value })} />
          </Field>
        )}
        {mac && randomMac(mac) && <Notice tone="warn">{tr("This device uses a private (random) address. Turn off \"Private Wi-Fi address\" for the NAS hotspot on the device, or it may change and escape the rules.")}</Notice>}
        {mac && view.seen[mac] && !view.seen[mac].viaNas && <Notice tone="warn">{tr("This device is connected to your box's network, not to the NAS hotspot: the rules will only apply once it uses the NAS hotspot.")}</Notice>}
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("Device name")}><Input maxLength={64} placeholder={tr("Léa's tablet")} value={d.name} onChange={(e) => setD({ ...d, name: e.target.value })} /></Field>
          <Field label={tr("Child")} hint={tr("Optional: groups the devices of one child, to pause them together.")}><Input maxLength={64} value={d.child ?? ""} onChange={(e) => setD({ ...d, child: e.target.value })} /></Field>
        </div>
        <Field label={tr("Content filter")} hint={d.filter ? tr("Uses {0}.", view.resolvers[d.filter] ?? "") : undefined}>
          <Select value={d.filter ?? ""} onChange={(e) => setD({ ...d, filter: e.target.value as Filter })}>
            <option value="family">{tr("Family: adult and dangerous sites blocked")}</option>
            <option value="strict">{tr("Strict: also safe search on Google, Bing and YouTube, VPN and proxy sites blocked")}</option>
            <option value="">{tr("No filter")}</option>
          </Select>
        </Field>
        <div>
          <div className="mb-1.5 text-[12.5px] font-medium text-muted">{tr("Time without Internet")}</div>
          <div className="space-y-2">
            {d.rules.map((r, i) => (
              <div key={i} className="rounded-xl border border-line p-3">
                <div className="flex flex-wrap gap-1">
                  {[1, 2, 3, 4, 5, 6, 0].map((x) => (
                    <button key={x} type="button" aria-pressed={r.days.includes(x)} className={`rounded-lg border px-2 py-1 text-[12px] ${r.days.includes(x) ? "border-accent bg-accent-soft text-fg" : "border-line text-muted"}`}
                      onClick={() => setRule(i, { days: r.days.includes(x) ? r.days.filter((y) => y !== x) : [...r.days, x] })}>{dayName(x)}</button>
                  ))}
                </div>
                <div className="mt-2 flex flex-wrap items-center gap-2 text-[13px]">
                  <span>{tr("from")}</span><Input type="time" className="w-28" aria-label={tr("from")} value={r.from} onChange={(e) => setRule(i, { from: e.target.value })} />
                  <span>{tr("to")}</span><Input type="time" className="w-28" aria-label={tr("to")} value={r.to} onChange={(e) => setRule(i, { to: e.target.value })} />
                  {overnight(r) && r.from !== r.to && <span className="text-[12px] text-muted">{tr("(the next morning)")}</span>}
                  <Button size="sm" variant="ghost" className="ml-auto text-danger" icon={<Trash2 size={14} />} aria-label={tr("Remove")} onClick={() => setD({ ...d, rules: d.rules.filter((_, j) => j !== i) })} />
                </div>
              </div>
            ))}
          </div>
          <div className="mt-2 flex flex-wrap gap-2">
            {RULE_PRESETS.filter((p) => !d.rules.some((r) => sameRule(r, p.rule))).map((p) => <Button key={p.id} size="sm" icon={<Plus size={13} />} disabled={d.rules.length >= 20} onClick={() => setD({ ...d, rules: [...d.rules, { ...p.rule, days: [...p.rule.days] }] })}>{presetName(p.id)}</Button>)}
            <Button size="sm" variant="ghost" icon={<Plus size={13} />} disabled={d.rules.length >= 20} onClick={() => setD({ ...d, rules: [...d.rules, { days: [1, 2, 3, 4, 5], from: "20:00", to: "07:00" }] })}>{tr("Other time slot")}</Button>
          </div>
        </div>
        {problem && (d.mac || d.name) && <div className="text-[12.5px] text-warn">{problem}</div>}
      </div>
    </Modal>
  );
}
