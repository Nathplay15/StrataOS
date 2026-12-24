import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { BellRing, Gauge, Pencil, Plug, Plus, ScanEye, ScanFace, ShieldCheck, Trash2, Tv, Upload } from "lucide-react";
import { api, streamOK } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { bytes, dateTime } from "../../lib/format";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, Select, Spinner, Switch, useUI } from "../../components/ui";
import { locale, tr } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { parseZones, ZoneEditor } from "./zones";

// The "Detection and alerts" tab of Surveillance (0.21): the local person
// and vehicle detection, its CPU limits, the alert rules ("someone at the
// door between 22:00 and 07:00") and the opt-in face recognition.

export type DetectRule = { id: string; name: string; enabled: boolean; camera?: string; objects: string[]; zones?: string; from?: string; to?: string; days?: number[]; who?: string };
export type Detection = {
  installed: boolean; builtin: boolean; hook: boolean; modelSize: number; tvAlerts: boolean;
  light: boolean; threads: number; cpus: number; rules: DetectRule[];
  faces: { installed: boolean; enabled: boolean; modelSize: number; people: number; unknown: number };
};
type Cam = { id: string; name: string; engine?: string; motion?: boolean };
type DetectData = { cameras: Cam[]; detection: Detection };

/** The objects the local detection names, in the interface's language. */
export const objectLabel = (l: string) => ({
  person: tr("person"), bicycle: tr("bicycle"), car: tr("car"), motorcycle: tr("motorcycle"), bus: tr("bus"), truck: tr("truck"),
  bird: tr("bird"), cat: tr("cat"), dog: tr("dog"), horse: tr("horse"),
} as Record<string, string>)[l] ?? l;

const kindLabel = (k: string) => ({ person: tr("People"), vehicle: tr("Vehicles"), animal: tr("Animals") } as Record<string, string>)[k] ?? k;
// Day names of the interface language (2026-01-04 is a Sunday).
const dayShort = () => [0, 1, 2, 3, 4, 5, 6].map((d) => new Intl.DateTimeFormat(locale, { weekday: "short" }).format(new Date(2026, 0, 4 + d)));
// Monday first, as on most calendars of the interface.
const DAY_ORDER = [1, 2, 3, 4, 5, 6, 0];

export function DetectionTab({ data }: { data: DetectData }) {
  return (
    <div className="space-y-5">
      <DetectionCard d={data.detection} />
      {data.detection.installed && <AlertRules data={data} />}
      <FacesCard d={data.detection} />
    </div>
  );
}

/* ---------- Detection ---------- */

type CheckResult = { labels: string[]; label: string; notify: boolean; known: string[]; unknown: number; rules: string[]; subject: string; message: string };

function DetectionCard({ d }: { d: Detection }) {
  const simple = simpleMode(useUILevel());
  const install = useAction(() => api.post("/api/system/components/detect/install"));
  const tv = useAction((on: boolean) => api.put("/api/nvr/detection", { tvAlerts: on }), { success: tr("Settings saved") });
  const light = useAction((on: boolean) => api.put("/api/nvr/detection", { light: on }), { success: tr("Settings saved") });
  const test = useAction(() => api.post("/api/nvr/detection/test"), { success: tr("Sent to the TV") });
  // Try it on a picture of your own: what the model sees.
  const [seen, setSeen] = useState<CheckResult | null>(null);
  const check = useAction(async (f: File) => {
    const res = await streamOK(await fetch("/api/nvr/detection/check", { method: "POST", credentials: "same-origin", headers: { "X-Strata": "1" }, body: f }));
    return (await res.json()) as CheckResult;
  }, { onDone: setSeen });
  return (
    <Card title={<span className="flex items-center gap-2"><ScanEye size={16} /> {tr("People and vehicles (local detection)")} {d.installed ? <Badge tone="ok" dot>{tr("on")}</Badge> : <Badge>{tr("not installed")}</Badge>}</span>}>
      <div className="space-y-4">
        <p className="text-[13px] text-muted">{tr("When a camera sees a movement, a small model checks the picture on the NAS: a person or a vehicle sends \"Someone in front of the camera…\" with the picture; shadows, rain and leaves are recorded but do not notify. No picture leaves the NAS.")}</p>
        {!d.installed && (
          <div className="flex flex-wrap items-center gap-3">
            <Button variant="primary" icon={<Plug size={15} />} loading={install.isPending} onClick={() => install.mutate()}>{tr("Install the detection")}</Button>
            <span className="text-[12px] text-muted">{tr("About 60 MB with its runtime; the model (9 MB) is checked before use. It runs on the processor, a fraction of a second per movement.")}</span>
          </div>
        )}
        {d.hook && !simple && <Notice>{tr("A detection program of your own (strata-detect) is used.")}</Notice>}
        {d.builtin && !simple && <p className="text-[12px] text-muted">{tr("Model: YOLOX-S (Apache 2.0), {0}. It runs for the cameras recorded by the built-in recorder with movement detection on.", bytes(d.modelSize))}</p>}
        {d.installed && (
          <div className="flex flex-wrap items-center gap-3">
            <label className="btn inline-flex cursor-pointer items-center gap-1.5 rounded-[9px] border border-line bg-panel px-3 py-1.5 text-[12.5px] font-medium hover:border-accent/50">
              <ScanEye size={14} />{check.isPending ? tr("Looking…") : tr("Try with a picture")}
              <input type="file" accept="image/jpeg" className="hidden" disabled={check.isPending} onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) { setSeen(null); check.mutate(f); } }} />
            </label>
            {seen && (
              <span className="text-[12.5px]">
                {seen.labels.length ? tr("Seen: {0}", seen.labels.map(objectLabel).join(", ")) : tr("Nothing seen (only the background)")}
                {" · "}{seen.notify ? <Badge tone="warn">{tr("would notify")}</Badge> : <Badge>{tr("would not notify")}</Badge>}
              </span>
            )}
          </div>
        )}
        {d.installed && (
          <Switch checked={d.light} disabled={light.isPending} onChange={(v) => light.mutate(v)} label={<span className="inline-flex items-center gap-1.5"><Gauge size={14} />{tr("Light mode for a small NAS")}</span>}
            hint={<>
              {tr("One picture at a time, at most one every 10 seconds, and none while the processor is already busy: the NAS stays responsive. A movement that could not be checked is still notified during the hours of your alert rules.")}
              {!simple && ` ${tr("Now: {0} of the {1} processor cores, lowest priority.", d.threads, d.cpus)}`}
            </>} />
        )}
        <div className="flex flex-wrap items-center gap-3">
          <div className="min-w-0 flex-1">
            <Switch checked={d.tvAlerts} disabled={!d.installed || tv.isPending} onChange={(v) => tv.mutate(v)} label={tr("Show the alerts on the TV")}
              hint={tr("A small notification with the picture appears in a corner of the TV menu (HDMI output) for a few seconds.")} />
          </div>
          {d.tvAlerts && <Button size="sm" variant="ghost" icon={<Tv size={14} />} loading={test.isPending} onClick={() => test.mutate()}>{tr("Test on the TV")}</Button>}
        </div>
        <ErrorBox error={install.error ?? tv.error ?? light.error ?? test.error ?? check.error} />
      </div>
    </Card>
  );
}

/* ---------- Alert rules ---------- */

const blankRule = (): DetectRule => ({ id: "", name: "", enabled: true, camera: "", objects: ["person"], zones: "", from: "", to: "", days: [], who: "" });

/** "People · Door · 22:00–07:00 · Mon, Tue" */
function ruleSummary(r: DetectRule, cams: Cam[]): string {
  const days = dayShort();
  const parts = [r.objects.map(kindLabel).join(", ")];
  parts.push(r.camera ? cams.find((c) => c.id === r.camera)?.name ?? "?" : tr("every camera"));
  if (parseZones(r.zones ?? "").length) parts.push(tr("{0} zones", parseZones(r.zones ?? "").length));
  parts.push(r.from ? `${r.from}–${r.to}` : tr("all day"));
  if (r.days?.length) parts.push(DAY_ORDER.filter((x) => r.days?.includes(x)).map((x) => days[x]).join(", "));
  if (r.who === "unknown") parts.push(tr("only people it does not know"));
  return parts.join(" · ");
}

function AlertRules({ data }: { data: DetectData }) {
  const { confirm } = useUI();
  const rules = data.detection.rules;
  const cams = data.cameras.filter((c) => !c.engine);
  const [edit, setEdit] = useState<DetectRule | null>(null);
  const save = useAction((list: DetectRule[]) => api.put("/api/nvr/detection/rules", { rules: list }), { success: tr("Alert rules saved"), onDone: () => setEdit(null) });
  const put = (r: DetectRule) => save.mutate(r.id ? rules.map((x) => (x.id === r.id ? r : x)) : [...rules, r]);
  const remove = async (r: DetectRule) => {
    if (await confirm({ title: tr("Delete this alert rule?"), text: ruleSummary(r, cams), danger: true, confirm: tr("Delete") })) save.mutate(rules.filter((x) => x.id !== r.id));
  };
  const noMotion = cams.filter((c) => !c.motion);
  return (
    <Card title={<span className="flex items-center gap-2"><BellRing size={16} /> {tr("Alert rules")}</span>}
      actions={<Button size="sm" variant="primary" icon={<Plus size={14} />} onClick={() => setEdit(blankRule())}>{tr("Add a rule")}</Button>} pad={!rules.length}>
      {!rules.length ? (
        <Empty icon={<BellRing />} title={tr("Every person, vehicle or animal is notified")}
          text={tr("Add a rule to be warned only of what matters: for example someone at the door between 22:00 and 07:00.")}
          action={<Button icon={<Plus size={14} />} onClick={() => setEdit({ ...blankRule(), name: tr("Someone at the door"), from: "22:00", to: "07:00" })}>{tr("Someone at the door at night")}</Button>} />
      ) : (
        <div className="space-y-3 p-4">
          <p className="text-[12.5px] text-muted">{tr("A camera with rules warns you only when one of them matches; the other events stay on its timeline. A camera without rules notifies every person, vehicle or animal.")}</p>
          {rules.map((r) => (
            <div key={r.id} className="flex flex-wrap items-center gap-3 rounded-lg border border-line px-3 py-2">
              <Switch checked={r.enabled} disabled={save.isPending} onChange={(v) => save.mutate(rules.map((x) => (x.id === r.id ? { ...x, enabled: v } : x)))} aria-label={tr("Enabled")} />
              <div className="min-w-0 flex-1">
                <div className="text-[13px] font-medium">{r.name || tr("Detection alert")}</div>
                <div className="text-[12px] text-muted">{ruleSummary(r, cams)}</div>
              </div>
              <IconButton title={tr("Edit")} onClick={() => setEdit(r)}><Pencil size={15} /></IconButton>
              <IconButton title={tr("Delete")} onClick={() => remove(r)}><Trash2 size={15} /></IconButton>
            </div>
          ))}
        </div>
      )}
      {!!noMotion.length && rules.length > 0 && <div className="px-4 pb-4"><Notice tone="warn">{tr("Movement detection is off for {0}: turn it on in the camera's settings for the rules to apply.", noMotion.map((c) => c.name).join(", "))}</Notice></div>}
      {edit && <RuleModal rule={edit} cams={cams} faces={data.detection.faces.enabled} pending={save.isPending} error={save.error} onSave={put} onClose={() => setEdit(null)} />}
    </Card>
  );
}

function RuleModal({ rule, cams, faces, pending, error, onSave, onClose }: { rule: DetectRule; cams: Cam[]; faces: boolean; pending: boolean; error: unknown; onSave: (r: DetectRule) => void; onClose: () => void }) {
  const [r, setR] = useState<DetectRule>({ ...rule, days: rule.days ?? [] });
  const up = (k: Partial<DetectRule>) => setR({ ...r, ...k });
  const [hours, setHours] = useState(!!rule.from);
  const days = dayShort();
  const toggle = <T,>(list: T[], v: T) => (list.includes(v) ? list.filter((x) => x !== v) : [...list, v]);
  const out = (): DetectRule => ({ ...r, from: hours ? r.from || "22:00" : "", to: hours ? r.to || "07:00" : "", zones: r.camera ? r.zones : "", who: r.objects.includes("person") ? r.who : "" });
  return (
    <Modal open wide onClose={onClose} title={rule.id ? tr("Edit the alert rule") : tr("New alert rule")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={pending} disabled={!r.objects.length} onClick={() => onSave(out())}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <ErrorBox error={error} />
        <Field label={tr("Title of the notification")} hint={tr("Empty: \"Person detected\", \"Vehicle detected\"…")}>
          <Input value={r.name} maxLength={80} onChange={(e) => up({ name: e.target.value })} placeholder={tr("Someone at the door")} />
        </Field>
        <Field label={tr("Warn me of")}>
          <div className="flex flex-wrap gap-4">
            {["person", "vehicle", "animal"].map((k) => <Checkbox key={k} checked={r.objects.includes(k)} onChange={() => up({ objects: toggle(r.objects, k) })} label={kindLabel(k)} />)}
          </div>
        </Field>
        <Field label={tr("Camera")}>
          <Select value={r.camera ?? ""} onChange={(e) => up({ camera: e.target.value, zones: "" })}>
            <option value="">{tr("Every camera")}</option>
            {cams.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </Select>
        </Field>
        <div className="space-y-2">
          <Switch checked={hours} onChange={setHours} label={tr("Only at certain hours")} hint={tr("Across midnight when the end is before the start (22:00 to 07:00).")} />
          {hours && (
            <div className="ml-1 space-y-3">
              <div className="flex flex-wrap items-center gap-2 text-[13px]">
                {tr("From")} <Input type="time" className="w-28" value={r.from || "22:00"} onChange={(e) => up({ from: e.target.value })} />
                {tr("to")} <Input type="time" className="w-28" value={r.to || "07:00"} onChange={(e) => up({ to: e.target.value })} />
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {DAY_ORDER.map((x) => (
                  <button key={x} type="button" onClick={() => up({ days: toggle(r.days ?? [], x) })}
                    className={`rounded-full border px-2.5 py-0.5 text-[12px] ${r.days?.includes(x) ? "border-accent bg-accent-soft text-accent" : "border-line text-muted"}`}>{days[x]}</button>
                ))}
                <span className="text-[12px] text-muted">{r.days?.length ? tr("The nights that start on these days.") : tr("Every day")}</span>
              </div>
            </div>
          )}
        </div>
        {faces && r.objects.includes("person") && (
          <Field label={tr("Which people")}>
            <Select value={r.who ?? ""} onChange={(e) => up({ who: e.target.value })}>
              <option value="">{tr("Anyone")}</option>
              <option value="unknown">{tr("Only people it does not know (face recognition)")}</option>
            </Select>
          </Field>
        )}
        {r.camera ? (
          <ZoneEditor key={r.camera} camId={r.camera} img={null} value={r.zones ?? ""} onChange={(v) => up({ zones: v })}
            title={tr("Zones of the rule (optional)")} hint={tr("Draw where it matters, the door or the driveway: someone elsewhere in the picture does not trigger this rule.")} />
        ) : (
          <div className="text-[12px] text-muted">{tr("Choose one camera to draw zones for this rule.")}</div>
        )}
      </div>
    </Modal>
  );
}

/* ---------- Face recognition ---------- */

type PersonView = { id: string; name: string; samples: number; cameras: string[]; lastSeen?: string; createdAt: string };
type UnknownView = { id: string; camera: string; first: string; last: string; count: number };
type FacesData = { installed: boolean; detection: boolean; enabled: boolean; modelSize: number; people: PersonView[]; unknown: UnknownView[]; cameras: { id: string; name: string; faces: boolean }[] };

function PrivacyText() {
  return (
    <div className="space-y-1.5 rounded-lg border border-line bg-panel-2 p-3 text-[12.5px]">
      <div className="flex items-center gap-1.5 font-medium"><ShieldCheck size={14} />{tr("How your privacy is protected")}</div>
      <ul className="ml-5 list-disc space-y-1 text-muted">
        <li>{tr("Off until you turn it on, then only for the cameras you choose.")}</li>
        <li>{tr("Everything happens on the NAS: no picture or face is sent to any company or online service.")}</li>
        <li>{tr("The NAS only knows the people you name. The faces are used for the camera alerts and nothing else: not by Photos, the search or the backups.")}</li>
        <li>{tr("Turning it off for a camera deletes the faces learned from it; turning it off here deletes every face and name.")}</li>
        <li>{tr("Filming the street or a neighbor may be forbidden where you live, and people filmed may have to be told: check the rules first.")}</li>
      </ul>
    </div>
  );
}

function FacesCard({ d }: { d: Detection }) {
  const { confirm } = useUI();
  const { data, error } = useQuery({ queryKey: ["nvr-faces"], queryFn: () => api.get<FacesData>("/api/nvr/faces"), enabled: d.installed });
  const install = useAction(() => api.post("/api/system/components/faces/install"));
  const turn = useAction((on: boolean) => api.put("/api/nvr/faces", { enabled: on }), { success: tr("Settings saved") });
  const cam = useAction((p: { id: string; on: boolean }) => api.put(`/api/nvr/faces/cameras/${p.id}`, { faces: p.on }), { success: tr("Settings saved") });
  const photo = useAction(async (f: File) => {
    const res = await streamOK(await fetch("/api/nvr/faces/photo", { method: "POST", credentials: "same-origin", headers: { "X-Strata": "1" }, body: f }));
    return (await res.json()) as { known: string[]; unknown: string[] };
  }, { success: (r) => (r.unknown.length ? tr("{0} face(s) to name below", r.unknown.length) : tr("Already known: {0}", r.known.join(", "))) });
  const enable = async () => {
    if (await confirm({ title: tr("Turn on face recognition?"), text: <PrivacyText />, confirm: tr("Turn on") })) turn.mutate(true);
  };
  const disable = async () => {
    if (await confirm({ title: tr("Turn off face recognition?"), text: tr("Every face, name and picture it learned is deleted now. This cannot be undone."), danger: true, confirm: tr("Turn off and delete") })) turn.mutate(false);
  };
  const camOff = async (c: { id: string; name: string }) => {
    if (await confirm({ title: tr("Stop recognizing faces on {0}?", c.name), text: tr("The faces learned from this camera are deleted."), danger: true, confirm: tr("Turn off") })) cam.mutate({ id: c.id, on: false });
  };
  const camName = (id: string) => (id === "photo" ? tr("photo") : data?.cameras.find((c) => c.id === id)?.name ?? "?");
  return (
    <Card title={<span className="flex items-center gap-2"><ScanFace size={16} /> {tr("Face recognition (optional)")} {d.faces.enabled ? <Badge tone="ok" dot>{tr("on")}</Badge> : <Badge>{tr("off")}</Badge>}</span>}
      actions={d.faces.enabled ? <Button size="sm" variant="danger" onClick={disable} loading={turn.isPending}>{tr("Turn off and delete")}</Button> : undefined}>
      <div className="space-y-4">
        <p className="text-[13px] text-muted">{tr("The alerts can say who is there (\"Alice in front of camera Door\"), or warn you only of people the NAS does not know.")}</p>
        <PrivacyText />
        <ErrorBox error={error ?? install.error ?? turn.error ?? cam.error ?? photo.error} />
        {!d.installed ? (
          <Notice>{tr("Install the person and vehicle detection first: faces are looked for in the people it finds.")}</Notice>
        ) : !d.faces.installed ? (
          <div className="flex flex-wrap items-center gap-3">
            <Button icon={<Plug size={15} />} loading={install.isPending} onClick={() => install.mutate()}>{tr("Install face recognition")}</Button>
            <span className="text-[12px] text-muted">{tr("Two models (about 37 MB), checked before use. Nothing is turned on by installing.")}</span>
          </div>
        ) : !d.faces.enabled ? (
          <Button variant="primary" icon={<ScanFace size={15} />} loading={turn.isPending} onClick={enable}>{tr("Turn on face recognition")}</Button>
        ) : !data ? <Spinner /> : (
          <div className="space-y-5">
            <div>
              <div className="mb-2 text-[12.5px] font-medium">{tr("Cameras")}</div>
              {!data.cameras.length && <div className="text-[12px] text-muted">{tr("No camera recorded by the built-in recorder.")}</div>}
              <div className="space-y-2">
                {data.cameras.map((c) => (
                  <Switch key={c.id} checked={c.faces} disabled={cam.isPending} onChange={(v) => (v ? cam.mutate({ id: c.id, on: true }) : camOff(c))} label={c.name} />
                ))}
              </div>
            </div>
            <div>
              <div className="mb-1 flex flex-wrap items-center gap-3">
                <div className="text-[12.5px] font-medium">{tr("Faces to name")}</div>
                <label className="btn inline-flex cursor-pointer items-center gap-1.5 rounded-[9px] border border-line bg-panel px-3 py-1 text-[12px] font-medium hover:border-accent/50">
                  <Upload size={13} />{photo.isPending ? tr("Looking…") : tr("Add from a photo")}
                  <input type="file" accept="image/jpeg" className="hidden" disabled={photo.isPending} onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) photo.mutate(f); }} />
                </label>
              </div>
              <div className="mb-2 text-[12px] text-muted">{tr("Faces the cameras saw and do not know yet, kept {0} days. Give a name to recognize the person next time; the same name gathers several faces.", 30)}</div>
              {!data.unknown.length ? <div className="text-[12px] text-muted">{tr("No face to name.")}</div> : (
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {data.unknown.map((u) => <UnknownFace key={u.id} u={u} cam={camName(u.camera)} names={data.people.map((p) => p.name)} />)}
                </div>
              )}
            </div>
            <div>
              <div className="mb-2 text-[12.5px] font-medium">{tr("People recognized")}</div>
              {!data.people.length ? <div className="text-[12px] text-muted">{tr("Nobody yet: name a face above.")}</div> : (
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {data.people.map((p) => <PersonFace key={p.id} p={p} />)}
                </div>
              )}
            </div>
          </div>
        )}
      </div>
    </Card>
  );
}

function FaceThumb({ id }: { id: string }) {
  return <img src={`/api/nvr/faces/${id}/picture`} alt="" className="h-14 w-14 shrink-0 rounded-lg border border-line object-cover" />;
}

function UnknownFace({ u, cam, names }: { u: UnknownView; cam: string; names: string[] }) {
  const [name, setName] = useState("");
  const save = useAction(() => api.post(`/api/nvr/faces/${u.id}/name`, { name }), { success: tr("Face named") });
  const del = useAction(() => api.del(`/api/nvr/faces/${u.id}`), { success: tr("Face deleted") });
  const list = `faces-names-${u.id}`;
  return (
    <div className="flex gap-3 rounded-lg border border-line p-2.5">
      <FaceThumb id={u.id} />
      <div className="min-w-0 flex-1 space-y-1.5">
        <div className="text-[11.5px] text-muted">{tr("{0} · seen {1} times, last {2}", cam, u.count, dateTime(u.last))}</div>
        <div className="flex items-center gap-1.5">
          <Input className="h-8 min-w-0 flex-1" list={list} value={name} maxLength={60} placeholder={tr("Name")} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter" && name.trim()) save.mutate(); }} />
          <datalist id={list}>{names.map((n) => <option key={n} value={n} />)}</datalist>
          <Button size="sm" disabled={!name.trim()} loading={save.isPending} onClick={() => save.mutate()}>{tr("Name")}</Button>
          <IconButton title={tr("Delete")} onClick={() => del.mutate()}><Trash2 size={14} /></IconButton>
        </div>
      </div>
    </div>
  );
}

function PersonFace({ p }: { p: PersonView }) {
  const { confirm } = useUI();
  const [edit, setEdit] = useState(false);
  const [name, setName] = useState(p.name);
  const rename = useAction(() => api.put(`/api/nvr/faces/${p.id}`, { name }), { success: tr("Settings saved"), onDone: () => setEdit(false) });
  const del = useAction(() => api.del(`/api/nvr/faces/${p.id}`), { success: tr("Face deleted") });
  const remove = async () => {
    if (await confirm({ title: tr("Forget {0}?", p.name), text: tr("The faces learned for this person are deleted."), danger: true, confirm: tr("Delete") })) del.mutate();
  };
  return (
    <div className="flex items-center gap-3 rounded-lg border border-line p-2.5">
      <FaceThumb id={p.id} />
      <div className="min-w-0 flex-1">
        {edit ? (
          <div className="flex items-center gap-1.5">
            <Input className="h-8 min-w-0 flex-1" value={name} maxLength={60} onChange={(e) => setName(e.target.value)} />
            <Button size="sm" disabled={!name.trim()} loading={rename.isPending} onClick={() => rename.mutate()}>{tr("Save")}</Button>
          </div>
        ) : (
          <div className="truncate text-[13px] font-medium">{p.name}</div>
        )}
        <div className="text-[11.5px] text-muted">{p.lastSeen ? tr("Last seen {0}", dateTime(p.lastSeen)) : tr("{0} faces", p.samples)}</div>
      </div>
      {!edit && <IconButton title={tr("Rename")} onClick={() => setEdit(true)}><Pencil size={14} /></IconButton>}
      <IconButton title={tr("Delete")} onClick={remove}><Trash2 size={14} /></IconButton>
    </div>
  );
}
