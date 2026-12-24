import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeftRight, Building2, Copy, Gauge, Plus, RefreshCw, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { cx } from "../../lib/format";
import { Badge, Button, Card, Checkbox, ErrorBox, Field, Input, Modal, Notice, Select, Spinner, useUI } from "../../components/ui";
import { tr } from "../../lib/i18n";

/* Ceph across sites (backend: api/h_ceph_sites.go, ceph/sites.go, ceph/mirror.go). */

type Site = { name: string; hosts: string[] };
type Layout = { sites: Site[]; tiebreaker?: string };
type SiteHealth = { name: string; hosts: string[]; osds: number; osdsUp: number; osdsIn: number; mons: number; monsInQuorum: number; state: string };
type SiteHost = { name: string; member?: string; addr?: string; osds: number; mon: boolean; site?: string };
type MirrorImage = { name: string; state: string; description: string; primary: boolean; peerState?: string };
type RBDMirror = {
  pool: string; mode: string; siteName: string; peers: { uuid: string; siteName: string; direction: string }[]; health: string; daemonHealth: string; imageHealth: string;
  states: Record<string, number>; images: MirrorImage[]; every?: number; last?: string; lastError?: string; here: boolean; error?: string;
};
type FSMirror = { fs: string; peers: { uuid: string; siteName: string; fs: string }[]; directories: number; failed: number; error?: string };
type SitesData = {
  mode: string; layout: Layout; stretch: { enabled: boolean; degraded: boolean; recovering: boolean; sites: number }; health: SiteHealth[]; hosts: SiteHost[];
  ecPools: string[]; ecPresets: { k: number; m: number; keepsWorking: boolean }[]; maxRtt: number;
  rbdMirrorInstalled: boolean; fsMirrorInstalled: boolean; rbdMirrors: RBDMirror[]; fsMirrors: FSMirror[];
};
type Links = { links: { name: string; addr: string; avg: number; max: number; ok: boolean }[]; worst: number; recommend: string; maxRtt: number };

const stateTone = (s: string) => (s === "ok" ? "ok" : s === "down" ? "danger" : "warn");
const stateLabel = (s: string) => (s === "ok" ? tr("Everything answers") : s === "down" ? tr("Nothing answers") : tr("Partly down"));
const mirrorTone = (h?: string) => (h === "OK" ? "ok" : h === "WARNING" ? "warn" : h === "ERROR" ? "danger" : "neutral");

/* ---------- Choosing: stretched cluster or mirroring ---------- */

function Choice() {
  const [measure, setMeasure] = useState(false);
  const links = useQuery({ queryKey: ["ceph-site-links"], queryFn: () => api.get<Links>("/api/ceph/sites/links"), enabled: measure, staleTime: 60_000 });
  const l = links.data;
  return (
    <Card title={tr("Spread the data over several buildings")} actions={<Button size="sm" icon={<Gauge size={14} />} loading={links.isFetching} onClick={() => { setMeasure(true); if (measure) links.refetch(); }}>{tr("Measure the links")}</Button>}>
      <div className="space-y-3 text-[13px]">
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="rounded-xl border border-line p-3">
            <div className="mb-1 font-semibold">{tr("Fast link: one cluster over the sites")}</div>
            <div className="text-muted">{tr("For buildings linked by fibre with a few milliseconds between them. Every write reaches every site before it is confirmed: when a building goes down, nothing is lost and the other sites go on.")}</div>
          </div>
          <div className="rounded-xl border border-line p-3">
            <div className="mb-1 font-semibold">{tr("Slow or distant link: mirroring")}</div>
            <div className="text-muted">{tr("For sites far apart or linked by an Internet connection. Each site has its own Ceph cluster and sends its changes to the other every few minutes: writes stay fast, but a disaster loses the last minutes, and you switch to the other site by hand.")}</div>
          </div>
        </div>
        <ErrorBox error={links.error} />
        {l && <div className="space-y-2">
          {l.links.length === 0 && <div className="text-muted">{tr("No other Ceph node to measure.")}</div>}
          {l.links.map((x) => (
            <div key={x.name} className="flex items-center gap-3 rounded-lg border border-line px-3 py-1.5">
              <span className="flex-1"><b>{x.name}</b> <span className="mono text-muted text-[12px]">{x.addr}</span></span>
              {x.ok ? <Badge tone={x.avg <= l.maxRtt ? "ok" : "warn"}>{tr("{0} ms", x.avg.toFixed(1))}</Badge> : <Badge tone="danger">{tr("No answer")}</Badge>}
            </div>
          ))}
          {l.recommend === "stretch" && <Notice>{tr("Every link answers within {0} ms: one cluster stretched over the sites suits them.", l.maxRtt)}</Notice>}
          {l.recommend === "mirror" && <Notice tone="warn">{tr("A link takes more than {0} ms: a stretched cluster would make every write slow. Use one cluster per site with mirroring.", l.maxRtt)}</Notice>}
          <div className="text-muted text-[12px]">{tr("Measured from this NAS only, over the Ceph network.")}</div>
        </div>}
      </div>
    </Card>
  );
}

/* ---------- Placing the NAS in sites ---------- */

function SitesWizard({ d, onClose }: { d: SitesData; onClose: () => void }) {
  const cur = d.layout.sites;
  const [count, setCount] = useState(cur.length === 2 ? 2 : 3);
  const [names, setNames] = useState<string[]>([cur[0]?.name ?? "site-a", cur[1]?.name ?? "site-b", cur[2]?.name ?? "site-c"]);
  const [place, setPlace] = useState<Record<string, string>>(() => {
    const p: Record<string, string> = {};
    for (const h of d.hosts) {
      const i = cur.findIndex((s) => s.hosts.includes(h.name));
      p[h.name] = d.layout.tiebreaker === h.name ? "tiebreaker" : i >= 0 ? String(i) : "";
    }
    return p;
  });
  const [ok, setOk] = useState(false);
  const layout: Layout = {
    sites: names.slice(0, count).map((n, i) => ({ name: n.trim(), hosts: d.hosts.filter((h) => place[h.name] === String(i)).map((h) => h.name) })),
    tiebreaker: count === 2 ? d.hosts.find((h) => place[h.name] === "tiebreaker")?.name : undefined,
  };
  const apply = useAction(() => api.post("/api/ceph/sites", { ...layout, confirm: ok }), { onDone: onClose });
  const stretchOn = d.stretch.enabled;
  return (
    <Modal open wide onClose={onClose} title={tr("Place the NAS in sites")} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={apply.isPending} disabled={count === 2 && !stretchOn && !ok} onClick={() => apply.mutate()}>{tr("Apply")}</Button></>}>
      <div className="space-y-4 text-[13px]">
        <Field label={tr("Number of sites")}>
          <Select value={count} disabled={stretchOn} onChange={(e) => setCount(Number(e.target.value))}>
            <option value={3}>{tr("Three sites: one copy in each")}</option>
            <option value={2}>{tr("Two sites: two copies in each, and a tiebreaker")}</option>
          </Select>
        </Field>
        <Notice>{count === 3
          ? tr("Each site keeps a whole copy of the data. Any one site can go down: the other two go on. Each site needs a NAS with disks and a monitor.")
          : tr("Each site keeps two copies, on two different NAS. A small NAS with a monitor and no disks, at a third place (another building, a cloud server), decides which site goes on when the link between them breaks.")}</Notice>
        <div className={cx("grid gap-3", count === 3 ? "sm:grid-cols-3" : "sm:grid-cols-2")}>
          {names.slice(0, count).map((n, i) => (
            <Field key={i} label={tr("Site {0}", i + 1)}><Input value={n} disabled={stretchOn} onChange={(e) => setNames(names.map((x, j) => (j === i ? e.target.value.toLowerCase() : x)))} /></Field>
          ))}
        </div>
        <div className="space-y-2">
          {d.hosts.filter((h) => h.osds > 0 || h.mon).map((h) => (
            <div key={h.name} className="flex flex-wrap items-center gap-3 rounded-xl border border-line px-3 py-2">
              <span className="flex-1"><b>{h.name}</b> <span className="text-muted text-[12px]">{[h.osds ? tr("{0} disks", h.osds) : tr("no disks"), h.mon ? tr("monitor") : ""].filter(Boolean).join(" · ")}</span></span>
              <Select className="w-56" value={place[h.name] ?? ""} onChange={(e) => setPlace({ ...place, [h.name]: e.target.value })}>
                <option value="">{tr("In no site")}</option>
                {names.slice(0, count).map((n, i) => <option key={i} value={String(i)}>{n || tr("Site {0}", i + 1)}</option>)}
                {count === 2 && h.mon && !h.osds && <option value="tiebreaker">{tr("Tiebreaker (third place)")}</option>}
              </Select>
            </div>
          ))}
        </div>
        {count === 2 && !stretchOn && <Notice tone="warn">
          <div className="space-y-2">
            <div>{tr("Ceph cannot turn the two-site mode off again (Ceph 18 of Debian 13). Every pool then keeps 4 copies, and erasure-coded pools are not possible.")}</div>
            <Checkbox checked={ok} onChange={setOk} label={tr("I understand")} />
          </div>
        </Notice>}
        <div className="text-muted">{tr("Ceph then moves data so that every site holds its copies: this can take hours on a full cluster, and the cluster stays usable meanwhile. Pools created later follow the sites.")}</div>
        <ErrorBox error={apply.error} />
      </div>
    </Modal>
  );
}

function SitesCard({ d }: { d: SitesData }) {
  const [wizard, setWizard] = useState(false);
  const [ec, setEc] = useState<{ name: string; preset: number } | null>(null);
  const mkEc = useAction(() => api.post("/api/ceph/sites/ec-pools", { name: ec?.name, k: d.ecPresets[ec?.preset ?? 0]?.k, m: d.ecPresets[ec?.preset ?? 0]?.m }), { onDone: () => setEc(null) });
  const modeLabel = d.mode === "stretch" ? tr("Two sites (stretch mode)") : d.mode === "sites" ? tr("Three sites") : tr("Not spread over sites");
  return (
    <Card title={tr("Sites")} actions={<div className="flex gap-2">
      {d.mode === "sites" && <Button size="sm" icon={<Plus size={14} />} onClick={() => setEc({ name: "", preset: 0 })}>{tr("Erasure-coded pool")}</Button>}
      <Button size="sm" variant={d.mode ? "secondary" : "primary"} icon={<Building2 size={14} />} onClick={() => setWizard(true)}>{d.mode ? tr("Change") : tr("Place the NAS in sites")}</Button>
    </div>}>
      <div className="space-y-3 text-[13px]">
        <div className="flex flex-wrap items-center gap-2"><Badge tone={d.mode ? "accent" : "neutral"}>{modeLabel}</Badge>
          {d.stretch.degraded && <Badge tone="danger">{tr("A site is down: running on one site")}</Badge>}
          {d.stretch.recovering && <Badge tone="warn">{tr("The site is back: copies catching up")}</Badge>}
        </div>
        {d.health.length > 0 && <div className="grid gap-3 sm:grid-cols-3">
          {d.health.map((s) => (
            <div key={s.name} className="rounded-xl border border-line p-3">
              <div className="mb-1 flex items-center gap-2"><Building2 size={15} className="text-muted" /><b className="flex-1">{s.name === "tiebreaker" ? tr("Tiebreaker") : s.name}</b><Badge tone={stateTone(s.state)} dot>{stateLabel(s.state)}</Badge></div>
              <div className="text-muted">{s.hosts.join(", ")}</div>
              <div className="mt-1 text-[12px]">{s.osds > 0 && <>{tr("Disks: {0} of {1} working", s.osdsUp, s.osds)} · </>}{tr("Monitors: {0} of {1} in quorum", s.monsInQuorum, s.mons)}</div>
            </div>
          ))}
        </div>}
        {!d.mode && d.health.length === 0 && <div className="text-muted">{tr("The NAS of this cluster are not placed in sites yet: Ceph only makes sure the copies are on different NAS.")}</div>}
      </div>
      {wizard && <SitesWizard d={d} onClose={() => setWizard(false)} />}
      <Modal open={!!ec} onClose={() => setEc(null)} title={tr("New erasure-coded pool")} footer={<><Button onClick={() => setEc(null)}>{tr("Cancel")}</Button><Button variant="primary" disabled={!ec?.name} loading={mkEc.isPending} onClick={() => mkEc.mutate()}>{tr("Create")}</Button></>}>
        {ec && <div className="space-y-4 text-[13px]">
          <Notice>{tr("Erasure coding cuts the data in pieces plus parity pieces, two in each site: it takes less space than three copies. The pool holds volumes and VM disks (RBD).")}</Notice>
          <Field label={tr("Name")}><Input value={ec.name} onChange={(e) => setEc({ ...ec, name: e.target.value.trim() })} /></Field>
          <Field label={tr("Protection")}>
            <Select value={ec.preset} onChange={(e) => setEc({ ...ec, preset: Number(e.target.value) })}>
              {d.ecPresets.map((p, i) => <option key={i} value={i}>{p.keepsWorking ? tr("{0}+{1}: keeps working without a site (2× the space)", p.k, p.m) : tr("{0}+{1}: less space (1.5×), pauses while a site is down", p.k, p.m)}</option>)}
            </Select>
          </Field>
          <ErrorBox error={mkEc.error} />
        </div>}
      </Modal>
    </Card>
  );
}

/* ---------- Mirroring to another cluster ---------- */

function TokenModal({ token, onClose }: { token: string; onClose: () => void }) {
  return (
    <Modal open onClose={onClose} title={tr("Token for the other site")} footer={<Button variant="primary" onClick={onClose}>{tr("Done")}</Button>}>
      <div className="space-y-3 text-[13px]">
        <Notice tone="warn">{tr("Paste it on the other site's NAS, in the same place. It holds a key: copy it now, it is not shown again, and do not send it by plain email.")}</Notice>
        <div className="flex gap-2"><Input readOnly className="mono" value={token} /><Button icon={<Copy size={14} />} onClick={() => navigator.clipboard?.writeText(token)} /></div>
      </div>
    </Modal>
  );
}

function RBDMirrorRow({ m }: { m: RBDMirror }) {
  const { confirm } = useUI();
  const [setup, setSetup] = useState<{ site: string; token: string; every: number } | null>(null);
  const [token, setToken] = useState("");
  const on = m.mode !== "" && m.mode !== "disabled";
  const enable = useAction(() => api.post(`/api/ceph/mirror/rbd/${encodeURIComponent(m.pool)}`, setup), { onDone: () => setSetup(null) });
  const mkToken = useAction(() => api.post<{ token: string }>(`/api/ceph/mirror/rbd/${encodeURIComponent(m.pool)}/token`), { onDone: (r) => setToken(r.token) });
  const act = useAction((a: { action: string; force?: boolean }) => api.post(`/api/ceph/mirror/rbd/${encodeURIComponent(m.pool)}/${a.action}`, { force: !!a.force }));
  const stop = useAction(() => api.del(`/api/ceph/mirror/rbd/${encodeURIComponent(m.pool)}`));
  const primary = m.images.filter((i) => i.primary).length;
  return (
    <div className="space-y-2 rounded-xl border border-line px-4 py-3 text-[13px]">
      <div className="flex flex-wrap items-center gap-2">
        <ArrowLeftRight size={15} className="text-muted" />
        <b>{m.pool}</b> <Badge>RBD</Badge>
        {on ? <><Badge tone={mirrorTone(m.health)} dot>{m.health || tr("Unknown")}</Badge>
          <span className="text-muted">{tr("site {0}", m.siteName)}{m.peers.length > 0 ? " ⇄ " + m.peers.map((p) => p.siteName).join(", ") : " · " + tr("not connected yet")}</span>
          <span className="text-muted">· {tr("{0} images, {1} writable here", m.images.length, primary)}</span></> : <span className="text-muted">{tr("Not mirrored")}</span>}
        <span className="flex-1" />
        {!on && <Button size="sm" onClick={() => setSetup({ site: "", token: "", every: 60 })}>{tr("Mirror")}</Button>}
        {on && <Button size="sm" variant="ghost" onClick={() => setSetup({ site: m.siteName, token: "", every: m.every ?? 60 })}>{tr("Connect")}</Button>}
        {on && <Button size="sm" variant="ghost" loading={mkToken.isPending} onClick={() => mkToken.mutate()}>{tr("Token for the other site")}</Button>}
        {on && <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={async () => { if (await confirm({ title: tr("Stop mirroring {0}?", m.pool), text: tr("Each site keeps its own copy, which is no longer updated."), danger: true })) stop.mutate(); }} />}
      </div>
      {on && <div className="flex flex-wrap gap-2">
        <Button size="sm" icon={<RefreshCw size={13} />} onClick={() => act.mutate({ action: "snapshot" })}>{tr("Copy now")}</Button>
        <Button size="sm" onClick={async () => { if (await confirm({ title: tr("Hand over {0}?", m.pool), text: tr("The volumes and VM disks of this pool become read-only here, so the other site can take over. Stop what uses them first.") })) act.mutate({ action: "demote" }); }}>{tr("Hand over")}</Button>
        <Button size="sm" onClick={async () => {
          const force = m.peers.length > 0 && await confirm({ title: tr("Is the other site unreachable?"), text: tr("Answer yes only if the other site is down: this site then takes over without it, and the changes it had not sent yet are lost. Answer no for a planned switch (hand over on the other site first)."), confirm: tr("Yes, take over without it"), danger: true });
          if (await confirm({ title: tr("Take over {0} on this site?", m.pool), text: tr("The volumes and VM disks of this pool become writable here.") })) act.mutate({ action: "promote", force });
        }}>{tr("Take over")}</Button>
        <Button size="sm" onClick={async () => { if (await confirm({ title: tr("Copy {0} again from the other site?", m.pool), text: tr("After a takeover, the old copy here is thrown away and copied again from the site that took over. Only the read-only images of this site are concerned."), danger: true })) act.mutate({ action: "resync" }); }}>{tr("Copy again from the other site")}</Button>
      </div>}
      {on && m.here && <div className="text-muted text-[12px]">{tr("Copies every {0} minutes from this NAS", m.every ?? 60)}{m.last ? " · " + tr("last {0}", new Date(m.last).toLocaleString()) : ""}</div>}
      {m.lastError && <div className="text-danger text-[12px]">{m.lastError}</div>}
      {m.error && <div className="text-danger text-[12px]">{m.error}</div>}
      {m.images.length > 0 && <div className="space-y-1">{m.images.map((i) => (
        <div key={i.name} className="flex gap-2 text-[12px]"><span className="mono flex-1">{i.name}</span><Badge tone={i.primary ? "accent" : "neutral"}>{i.primary ? tr("writable here") : tr("read-only copy")}</Badge><span className="text-muted">{i.state}</span></div>
      ))}</div>}
      <ErrorBox error={enable.error || mkToken.error || act.error || stop.error} />
      {token && <TokenModal token={token} onClose={() => setToken("")} />}
      <Modal open={!!setup} onClose={() => setSetup(null)} title={tr("Mirror {0} to another site", m.pool)} footer={<><Button onClick={() => setSetup(null)}>{tr("Cancel")}</Button><Button variant="primary" disabled={!setup?.site} loading={enable.isPending} onClick={() => enable.mutate()}>{tr("Apply")}</Button></>}>
        {setup && <div className="space-y-4 text-[13px]">
          <Notice>{tr("Do this on both sites, with a pool of the same name (new and empty on the other site). On the first site, then click \"Token for the other site\" and paste the token on the second one.")}</Notice>
          <Field label={tr("Name of this site")} hint={tr("Lower-case letters, digits and dashes, e.g. office")}><Input value={setup.site} disabled={on} onChange={(e) => setSetup({ ...setup, site: e.target.value.trim().toLowerCase() })} /></Field>
          <Field label={tr("Token of the other site (optional)")}><Input className="mono" value={setup.token} onChange={(e) => setSetup({ ...setup, token: e.target.value.trim() })} /></Field>
          <Field label={tr("Copy every")}>
            <Select value={setup.every} onChange={(e) => setSetup({ ...setup, every: Number(e.target.value) })}>
              {[15, 30, 60, 180, 360, 1440].map((n) => <option key={n} value={n}>{n < 60 ? tr("{0} minutes", n) : tr("{0} hours", n / 60)}</option>)}
            </Select>
          </Field>
          {!m.here && on && <div className="text-muted">{tr("The mirroring daemon runs on this NAS from then on.")}</div>}
        </div>}
      </Modal>
    </div>
  );
}

function FSMirrorRow({ m }: { m: FSMirror }) {
  const { confirm } = useUI();
  const [recv, setRecv] = useState<string | null>(null);
  const [send, setSend] = useState<{ token: string; paths: string; hours: number } | null>(null);
  const [token, setToken] = useState("");
  const mkToken = useAction(() => api.post<{ token: string }>(`/api/ceph/mirror/fs/${encodeURIComponent(m.fs)}/token`, { site: recv }), { onDone: (r) => { setRecv(null); setToken(r.token); } });
  const start = useAction(() => api.post(`/api/ceph/mirror/fs/${encodeURIComponent(m.fs)}`, { token: send?.token, paths: send?.paths.split(/[\n,]+/).map((p) => p.trim()).filter(Boolean), hours: send?.hours }), { onDone: () => setSend(null) });
  const stop = useAction(() => api.del(`/api/ceph/mirror/fs/${encodeURIComponent(m.fs)}`));
  return (
    <div className="space-y-2 rounded-xl border border-line px-4 py-3 text-[13px]">
      <div className="flex flex-wrap items-center gap-2">
        <ArrowLeftRight size={15} className="text-muted" /><b>{m.fs}</b> <Badge tone="accent">CephFS</Badge>
        {m.peers.length > 0 ? <span className="text-muted">→ {m.peers.map((p) => p.siteName).join(", ")} · {tr("{0} folders", m.directories)}{m.failed > 0 && <> · <span className="text-danger">{tr("{0} failures", m.failed)}</span></>}</span> : <span className="text-muted">{tr("Not mirrored")}</span>}
        <span className="flex-1" />
        <Button size="sm" variant="ghost" onClick={() => setRecv("")}>{tr("Receive from another site")}</Button>
        <Button size="sm" variant="ghost" onClick={() => setSend({ token: "", paths: "/", hours: 1 })}>{tr("Send to another site")}</Button>
        {m.peers.length > 0 && <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={async () => { if (await confirm({ title: tr("Stop mirroring {0}?", m.fs), text: tr("Each site keeps its own copy, which is no longer updated."), danger: true })) stop.mutate(); }} />}
      </div>
      {m.error && <div className="text-muted text-[12px]">{tr("Mirroring of filesystems is not turned on in this cluster yet.")}</div>}
      <ErrorBox error={mkToken.error || start.error || stop.error} />
      {token && <TokenModal token={token} onClose={() => setToken("")} />}
      <Modal open={recv !== null} onClose={() => setRecv(null)} title={tr("Receive {0} from another site", m.fs)} footer={<><Button onClick={() => setRecv(null)}>{tr("Cancel")}</Button><Button variant="primary" disabled={!recv} loading={mkToken.isPending} onClick={() => mkToken.mutate()}>{tr("Create the token")}</Button></>}>
        <div className="space-y-4 text-[13px]">
          <Notice>{tr("On the site that receives the copy: create a token here, then paste it on the sending site. The copied folders are best only read here until you switch over.")}</Notice>
          <Field label={tr("Name of this site")}><Input value={recv ?? ""} onChange={(e) => setRecv(e.target.value.trim().toLowerCase())} /></Field>
        </div>
      </Modal>
      <Modal open={!!send} onClose={() => setSend(null)} title={tr("Send {0} to another site", m.fs)} footer={<><Button onClick={() => setSend(null)}>{tr("Cancel")}</Button><Button variant="primary" disabled={!send?.token || !send.paths.trim()} loading={start.isPending} onClick={() => start.mutate()}>{tr("Apply")}</Button></>}>
        {send && <div className="space-y-4 text-[13px]">
          <Field label={tr("Token of the receiving site")}><Input className="mono" value={send.token} onChange={(e) => setSend({ ...send, token: e.target.value.trim() })} /></Field>
          <Field label={tr("Folders to mirror")} hint={tr("Inside the filesystem, one per line: / for everything")}><textarea className="input mono min-h-20" value={send.paths} onChange={(e) => setSend({ ...send, paths: e.target.value })} /></Field>
          <Field label={tr("Snapshot and copy every")}>
            <Select value={send.hours} onChange={(e) => setSend({ ...send, hours: Number(e.target.value) })}>{[1, 2, 6, 12, 24].map((h) => <option key={h} value={h}>{tr("{0} hours", h)}</option>)}</Select>
          </Field>
        </div>}
      </Modal>
    </div>
  );
}

function MirrorsCard({ d }: { d: SitesData }) {
  return (
    <Card title={tr("Mirroring to another site")}>
      <div className="space-y-3">
        <div className="text-muted text-[13px]">{tr("For two Ceph clusters, one per site: the volumes and VM disks of a pool, or folders of a filesystem, are copied to the other site at regular intervals. S3 object storage between sites (RGW multisite) is not offered: the S3 service of StrataOS keeps its files in shared folders, which backups and these mirrors cover.")}</div>
        {d.rbdMirrors.map((m) => <RBDMirrorRow key={m.pool} m={m} />)}
        {d.fsMirrors.map((m) => <FSMirrorRow key={m.fs} m={m} />)}
        {d.rbdMirrors.length + d.fsMirrors.length === 0 && <div className="text-muted text-[13px]">{tr("No pool or filesystem yet.")}</div>}
      </div>
    </Card>
  );
}

function FailoverGuide() {
  return (
    <Card title={tr("Switching to the other site and back")}>
      <ol className="list-decimal space-y-1.5 pl-5 text-[13px]">
        <li>{tr("Planned switch: stop the VMs and volumes using the pool, click \"Copy now\", then \"Hand over\" on the site that stops and \"Take over\" on the other one.")}</li>
        <li>{tr("Disaster: on the surviving site, click \"Take over\" and answer that the other site is unreachable. The changes of the last minutes that had not been copied are lost.")}</li>
        <li>{tr("When the lost site is back: on it, click \"Hand over\", then \"Copy again from the other site\", and wait until its images show \"replaying\".")}</li>
        <li>{tr("Coming back: do a planned switch the other way.")}</li>
        <li>{tr("With a stretched cluster there is nothing to do: the remaining sites go on by themselves, and the site catches up when it comes back.")}</li>
      </ol>
    </Card>
  );
}

export default function CephSites() {
  const d = useQuery({ queryKey: ["ceph-sites"], queryFn: () => api.get<SitesData>("/api/ceph/sites"), refetchInterval: 15000 });
  if (!d.data) return <div><ErrorBox error={d.error} />{!d.error && <Spinner />}</div>;
  return (
    <div className="space-y-5">
      <Choice />
      <SitesCard d={d.data} />
      <MirrorsCard d={d.data} />
      <FailoverGuide />
    </div>
  );
}
