import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Download, Eraser, HardDrive, KeyRound, Layers, Network, Plus, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { DockerImage } from "../../lib/types";
import { bytes, dateTime } from "../../lib/format";
import { Badge, Button, Card, Checkbox, Empty, ErrorBox, Field, Input, Modal, PageHeader, Select, Spinner, Tabs, useUI } from "../../components/ui";
import { DockerGuard } from "./Containers";
import { tr } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import type { Registry } from "./stackTypes";

type DVolume = { Name: string; Driver: string; Mountpoint: string; CreatedAt: string; Labels: Record<string, string> | null };
type DNetwork = { Id: string; Name: string; Driver: string; Scope: string; IPAM: { Config: { Subnet?: string; Gateway?: string }[] | null }; Containers?: Record<string, unknown> };

function ImagesTab() {
  const { confirm } = useUI();
  const [pull, setPull] = useState<string | null>(null);
  const { data, isLoading } = useQuery({ queryKey: ["images"], queryFn: () => api.get<DockerImage[]>("/api/docker/images") });
  const doPull = useAction((img: string) => api.post("/api/docker/images/pull", { image: img }), { onDone: () => setPull(null) });
  const del = useAction((id: string) => api.del(`/api/docker/images/${encodeURIComponent(id)}`), { success: tr("Image deleted") });
  return (
    <Card pad={false} title={tr("Images ({0})", data?.length ?? 0)} actions={<Button size="sm" variant="primary" icon={<Download size={14} />} onClick={() => setPull("")}>{tr("Pull an image")}</Button>}>
      {isLoading ? <Spinner /> : !data?.length ? <Empty icon={<Layers />} title={tr("No images")} /> : (
        <div className="overflow-x-auto">
          <table className="table">
            <thead><tr><th>{tr("Repository: tag")}</th><th>ID</th><th>{tr("Size")}</th><th>{tr("Created")}</th><th>{tr("Usage")}</th><th /></tr></thead>
            <tbody>
              {data.map((i) => (
                <tr key={i.Id}>
                  <td className="mono">{i.RepoTags?.filter((t) => t !== "<none>:<none>").join(", ") || <span className="text-muted">{tr("<no tag>")}</span>}</td>
                  <td className="mono text-muted">{i.Id.replace("sha256:", "").slice(0, 12)}</td>
                  <td>{bytes(i.Size)}</td>
                  <td className="text-muted text-[12.5px]">{dateTime(i.Created * 1000)}</td>
                  <td>{i.Containers > 0 ? <Badge tone="ok">{i.Containers} conteneur(s)</Badge> : i.Containers === 0 ? <Badge>{tr("Unused")}</Badge> : null}</td>
                  <td className="text-right">
                    <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={async () => { if (await confirm({ title: tr("Delete the image?"), text: i.RepoTags?.join(", ") || i.Id, danger: true })) del.mutate(i.Id); }} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <Modal open={pull !== null} onClose={() => setPull(null)} title={tr("Pull an image")} footer={<>
        <Button onClick={() => setPull(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!pull} loading={doPull.isPending} onClick={() => doPull.mutate(pull!)}>{tr("Download")}</Button>
      </>}>
        <Field label={tr("Image")} hint={tr("e.g. nginx:alpine, ghcr.io/home-assistant/home-assistant:stable")}><Input autoFocus className="mono" value={pull ?? ""} onChange={(e) => setPull(e.target.value)} /></Field>
      </Modal>
    </Card>
  );
}

function VolumesTab() {
  const { confirm } = useUI();
  const [name, setName] = useState<string | null>(null);
  const { data, isLoading } = useQuery({ queryKey: ["docker-volumes"], queryFn: () => api.get<{ Volumes: DVolume[] | null }>("/api/docker/volumes") });
  const create = useAction((n: string) => api.post("/api/docker/volumes", { name: n }), { success: tr("Volume created"), onDone: () => setName(null) });
  const del = useAction((n: string) => api.del(`/api/docker/volumes/${encodeURIComponent(n)}`), { success: tr("Volume deleted") });
  const vols = data?.Volumes ?? [];
  return (
    <Card pad={false} title={tr("Docker volumes ({0})", vols.length)} actions={<Button size="sm" variant="primary" icon={<Plus size={14} />} onClick={() => setName("")}>{tr("New volume")}</Button>}>
      {isLoading ? <Spinner /> : !vols.length ? <Empty icon={<HardDrive />} title={tr("No Docker volumes")} /> : (
        <div className="overflow-x-auto">
          <table className="table">
            <thead><tr><th>{tr("Name")}</th><th>{tr("Driver")}</th><th>{tr("Stack")}</th><th>{tr("Location")}</th><th /></tr></thead>
            <tbody>
              {vols.map((v) => (
                <tr key={v.Name}>
                  <td className="mono max-w-[280px] truncate">{v.Name}</td><td>{v.Driver}</td>
                  <td>{v.Labels?.["com.docker.compose.project"] ?? "—"}</td>
                  <td className="mono max-w-[320px] truncate text-muted">{v.Mountpoint}</td>
                  <td className="text-right"><Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={async () => { if (await confirm({ title: tr("Delete the volume?"), text: tr("Data on {0} will be lost.", v.Name), danger: true })) del.mutate(v.Name); }} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <Modal open={name !== null} onClose={() => setName(null)} title={tr("New Docker volume")} footer={<>
        <Button onClick={() => setName(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!name} onClick={() => create.mutate(name!)}>{tr("Create")}</Button>
      </>}>
        <Field label={tr("Name")}><Input autoFocus value={name ?? ""} onChange={(e) => setName(e.target.value)} /></Field>
      </Modal>
    </Card>
  );
}

function NetworksTab() {
  const { confirm } = useUI();
  const [form, setForm] = useState<{ name: string; driver: string; subnet: string; gateway: string } | null>(null);
  const { data, isLoading } = useQuery({ queryKey: ["docker-networks"], queryFn: () => api.get<DNetwork[]>("/api/docker/networks") });
  const create = useAction(() => api.post("/api/docker/networks", form), { success: tr("Network created"), onDone: () => setForm(null) });
  const del = useAction((id: string) => api.del(`/api/docker/networks/${id}`), { success: tr("Network deleted") });
  const builtin = ["bridge", "host", "none"];
  return (
    <Card pad={false} title={tr("Networks ({0})", data?.length ?? 0)} actions={<Button size="sm" variant="primary" icon={<Plus size={14} />} onClick={() => setForm({ name: "", driver: "bridge", subnet: "", gateway: "" })}>{tr("New network")}</Button>}>
      {isLoading ? <Spinner /> : (
        <div className="overflow-x-auto">
          <table className="table">
            <thead><tr><th>{tr("Name")}</th><th>{tr("Driver")}</th><th>{tr("Subnet")}</th><th>{tr("Containers")}</th><th /></tr></thead>
            <tbody>
              {data?.map((n) => (
                <tr key={n.Id}>
                  <td className="font-medium">{n.Name}</td><td>{n.Driver}</td>
                  <td className="mono text-muted">{n.IPAM?.Config?.map((c) => c.Subnet).filter(Boolean).join(", ") || "—"}</td>
                  <td>{Object.keys(n.Containers ?? {}).length || "—"}</td>
                  <td className="text-right">{!builtin.includes(n.Name) && <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={async () => { if (await confirm({ title: tr("Delete {0}?", n.Name), text: tr("The network must be unused."), danger: true })) del.mutate(n.Id); }} />}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <Modal open={!!form} onClose={() => setForm(null)} title={tr("New network")} footer={<>
        <Button onClick={() => setForm(null)}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!form?.name} loading={create.isPending} onClick={() => create.mutate()}>{tr("Create")}</Button>
      </>}>
        {form && (
          <div className="space-y-4">
            <Field label={tr("Name")}><Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
            <Field label={tr("Driver")}><Select value={form.driver} onChange={(e) => setForm({ ...form, driver: e.target.value })}><option value="bridge">bridge</option><option value="macvlan">macvlan</option><option value="ipvlan">ipvlan</option></Select></Field>
            <Field label={tr("Subnet (optional)")} hint={tr("e.g. 172.30.0.0/16")}><Input className="mono" value={form.subnet} onChange={(e) => setForm({ ...form, subnet: e.target.value })} /></Field>
            <Field label={tr("Gateway (optional)")}><Input className="mono" value={form.gateway} onChange={(e) => setForm({ ...form, gateway: e.target.value })} /></Field>
          </div>
        )}
      </Modal>
    </Card>
  );
}

function PruneModal({ onClose }: { onClose: () => void }) {
  const [o, setO] = useState({ containers: true, images: true, volumes: false, networks: true, buildCache: true });
  const prune = useAction(() => api.post<Record<string, { SpaceReclaimed?: number }>>("/api/docker/prune", o), {
    success: (r) => tr("Space freed: {0}", bytes(Object.values(r ?? {}).reduce((s, x) => s + (x?.SpaceReclaimed ?? 0), 0))),
    onDone: onClose,
  });
  return (
    <Modal open onClose={onClose} title={tr("Clean up Docker")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="danger" loading={prune.isPending} onClick={() => prune.mutate()}>{tr("Clean up")}</Button>
    </>}>
      <div className="space-y-3">
        <Checkbox checked={o.containers} onChange={(v) => setO({ ...o, containers: v })} label={tr("Stopped containers")} />
        <Checkbox checked={o.images} onChange={(v) => setO({ ...o, images: v })} label={tr("Unused images")} />
        <Checkbox checked={o.networks} onChange={(v) => setO({ ...o, networks: v })} label={tr("Unused networks")} />
        <Checkbox checked={o.buildCache} onChange={(v) => setO({ ...o, buildCache: v })} label={tr("Build cache")} />
        <Checkbox checked={o.volumes} onChange={(v) => setO({ ...o, volumes: v })} label={<span className="text-danger">{tr("Unused volumes (data lost)")}</span>} />
      </div>
    </Modal>
  );
}

function RegistriesTab() {
  const { confirm } = useUI();
  const { data, isLoading } = useQuery({ queryKey: ["docker-registries"], queryFn: () => api.get<Registry[]>("/api/docker/registries") });
  const [edit, setEdit] = useState<{ id?: string; server: string; username: string; password: string } | null>(null);
  const save = useAction(() => (edit?.id ? api.put(`/api/docker/registries/${edit.id}`, edit) : api.post("/api/docker/registries", edit)), { success: tr("Registry saved"), onDone: () => setEdit(null) });
  const del = useAction((id: string) => api.del(`/api/docker/registries/${id}`), { success: tr("Registry removed") });
  return (
    <Card pad={false} title={tr("Private registries")} actions={<Button size="sm" variant="primary" icon={<Plus size={14} />} onClick={() => setEdit({ server: "docker.io", username: "", password: "" })}>{tr("Add a registry")}</Button>}>
      <div className="text-muted px-5 pt-3 text-[12.5px]">{tr("Logins used when Docker downloads images: Docker Hub (higher download limits, private images), GitHub Container Registry (ghcr.io) or a registry of your own. Passwords are kept on the NAS like its other secrets and never shown again.")}</div>
      {isLoading ? <Spinner /> : !data?.length ? <Empty icon={<KeyRound />} title={tr("No private registry")} /> : (
        <div className="overflow-x-auto">
          <table className="table">
            <thead><tr><th>{tr("Registry")}</th><th>{tr("User")}</th><th>{tr("Added")}</th><th /></tr></thead>
            <tbody>
              {data.map((r) => (
                <tr key={r.id}>
                  <td className="mono">{r.server}</td>
                  <td>{r.username}</td>
                  <td className="text-muted text-[12.5px]">{dateTime(r.createdAt)}</td>
                  <td className="whitespace-nowrap text-right">
                    <Button size="sm" variant="ghost" onClick={() => setEdit({ id: r.id, server: r.server, username: r.username, password: "" })}>{tr("Edit")}</Button>
                    <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={async () => { if (await confirm({ title: tr("Remove the login of {0}?", r.server), text: tr("Images of this registry can then only be pulled if they are public."), danger: true })) del.mutate(r.id); }} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {edit && (
        <Modal open onClose={() => setEdit(null)} title={edit.id ? tr("Edit the registry") : tr("Add a registry")} footer={<>
          <Button onClick={() => setEdit(null)}>{tr("Cancel")}</Button>
          <Button variant="primary" disabled={!edit.server || !edit.username || (!edit.id && !edit.password)} loading={save.isPending} onClick={() => save.mutate()}>{tr("Check and save")}</Button>
        </>}>
          <div className="space-y-4">
            <Field label={tr("Registry")} hint={tr("docker.io (Docker Hub), ghcr.io (GitHub) or the address of your registry")}>
              <Input className="mono" list="registry-hosts" value={edit.server} onChange={(e) => setEdit({ ...edit, server: e.target.value })} />
              <datalist id="registry-hosts"><option value="docker.io" /><option value="ghcr.io" /><option value="quay.io" /><option value="registry.gitlab.com" /></datalist>
            </Field>
            <Field label={tr("User name")}><Input autoComplete="off" value={edit.username} onChange={(e) => setEdit({ ...edit, username: e.target.value })} /></Field>
            <Field label={tr("Password or access token")} hint={edit.id ? tr("Empty: keep the saved one") : tr("Prefer an access token with read-only rights (Docker Hub: Account settings → Personal access tokens; GitHub: a token with read:packages).")}>
              <Input type="password" autoComplete="new-password" value={edit.password} onChange={(e) => setEdit({ ...edit, password: e.target.value })} />
            </Field>
          </div>
        </Modal>
      )}
    </Card>
  );
}

export default function Images() {
  const [tab, setTab] = useState<"images" | "volumes" | "networks" | "registries">("images");
  const advanced = !simpleMode(useUILevel());
  const [prune, setPrune] = useState(false);
  const info = useQuery({ queryKey: ["docker-info"], queryFn: () => api.get<{ available: boolean; info?: { ServerVersion: string; DockerRootDir: string; Driver: string }; df?: { LayersSize: number } }>("/api/docker/info") });
  const i = info.data?.info;
  return (
    <div>
      <PageHeader title={tr("Images, volumes and networks")} subtitle={i ? tr("Docker {0} · storage {1} · {2} · {3} of images", i.ServerVersion, i.Driver, i.DockerRootDir, bytes(info.data?.df?.LayersSize ?? 0)) : tr("Docker Engine")} icon={<Network size={20} />} actions={<Button icon={<Eraser size={15} />} onClick={() => setPrune(true)}>{tr("Clean up")}</Button>} />
      <DockerGuard>
        <Tabs value={tab} onChange={setTab} tabs={[{ id: "images", label: tr("Images") }, { id: "volumes", label: tr("Volumes") }, { id: "networks", label: tr("Networks") }, ...(advanced ? [{ id: "registries" as const, label: tr("Registries") }] : [])]} />
        <ErrorBox error={info.error} />
        {tab === "images" ? <ImagesTab /> : tab === "volumes" ? <VolumesTab /> : tab === "registries" ? <RegistriesTab /> : <NetworksTab />}
      </DockerGuard>
      {prune && <PruneModal onClose={() => setPrune(false)} />}
    </div>
  );
}
