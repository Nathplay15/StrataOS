import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Cloud, Copy, Download, HardDrive, KeyRound, Server, Sparkles } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { useJobs } from "../../lib/jobs";
import { copyText } from "../../lib/clipboard";
import type { BackupTask, SystemInfo } from "../../lib/types";
import { Badge, Button, Checkbox, ErrorBox, Field, Input, Modal, Notice, Select } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { UsbPicker, type Sources } from "../backup/shared";

export type Suggestion = { need: "" | "offsite" | "copy"; targets: Target[]; left: number };
type Target = "usb" | "vault" | "cloud";
type Pairing = { vaultUrl: string; vaultToken: string; vaultCert: string; appendOnly: boolean };
type Created = { task: BackupTask; password: string; job?: unknown };

// S3-compatible providers: the endpoint to start from.
const providers = [
  { id: "b2", label: "Backblaze B2", endpoint: "https://s3.eu-central-003.backblazeb2.com" },
  { id: "wasabi", label: "Wasabi", endpoint: "https://s3.eu-central-1.wasabisys.com" },
  { id: "s3", label: "Amazon S3", endpoint: "https://s3.eu-west-3.amazonaws.com" },
  { id: "other", label: "", endpoint: "https://" },
];

function TargetCard({ t, first, usbOK, onPick }: { t: Target; first: boolean; usbOK: boolean; onPick: () => void }) {
  const info = {
    usb: { icon: <HardDrive className="text-accent" />, title: tr("USB disk"), text: usbOK ? tr("A disk plugged into the NAS: quick and cheap. Unplug it and keep it elsewhere to make it the off-site copy.") : tr("Plug a USB disk into the NAS: it is prepared here.") },
    vault: { icon: <Server className="text-accent" />, title: tr("A friend's StrataOS NAS"), text: tr("At a friend's, family or the office: they create a vault and give you its code. Free, and encrypted here: they cannot read your files.") },
    cloud: { icon: <Cloud className="text-accent" />, title: tr("Cloud"), text: tr("Backblaze B2, Wasabi, Amazon S3…: a few euros a month for hundreds of GB. Encrypted on the NAS before leaving.") },
  }[t];
  return (
    <button type="button" onClick={onPick} className="flex items-start gap-3 rounded-2xl border border-line bg-panel-2 p-4 text-left transition hover:border-accent/50">
      <span className="mt-0.5 shrink-0">{info.icon}</span>
      <span className="min-w-0">
        <span className="flex items-center gap-2 text-[13.5px] font-medium">{info.title}{first && <Badge tone="accent">{tr("Recommended")}</Badge>}</span>
        <span className="block text-muted text-[12.5px]">{info.text}</span>
      </span>
    </button>
  );
}

/** The recovery sheet: what is needed to restore the backup on another NAS. */
function recoverySheet(c: Created, nas: string): string {
  const t = c.task;
  const where = t.destType === "s3" ? `${t.s3Endpoint} / ${t.destPath}` : t.destType === "strataos" ? (t.vaultUrl ?? "") : t.destPath;
  return [
    tr("StrataOS backup recovery sheet"),
    "",
    `${tr("NAS")}: ${nas}`,
    `${tr("Backup")}: ${t.name}`,
    `${tr("Where")}: ${where}`,
    `${tr("Password")}: ${c.password}`,
    `${tr("Date")}: ${new Date().toLocaleString()}`,
    "",
    tr("Keep this sheet away from the NAS (on paper, or in a password manager). Without this password, nobody can read the backup, not even you."),
    "",
  ].join("\n");
}

/** The 3-2-1 assistant: which copy to add, the details of the place, the task made with good defaults. */
export function ProtectAssistant({ suggest, onAdvanced, onClose }: { suggest: Suggestion; onAdvanced: () => void; onClose: () => void }) {
  const qc = useQueryClient();
  const { track } = useJobs();
  const sources = useQuery({ queryKey: ["backup-sources"], queryFn: () => api.get<Sources>("/api/backups/sources") });
  const info = useQuery({ queryKey: ["sysinfo"], queryFn: () => api.get<SystemInfo>("/api/system/info") });
  const [step, setStep] = useState<"choose" | Target | "done">("choose");
  const [usb, setUsb] = useState("");
  const [host, setHost] = useState("");
  const [code, setCode] = useState("");
  const [pair, setPair] = useState<Pairing | null>(null);
  const [prov, setProv] = useState(providers[0].id);
  const [s3, setS3] = useState({ endpoint: providers[0].endpoint, bucket: "", accessKey: "", secretKey: "" });
  const [created, setCreated] = useState<Created | null>(null);
  const [noted, setNoted] = useState(false);
  const [copied, setCopied] = useState(false);
  const targets = suggest.targets.length ? suggest.targets : (["vault", "cloud", "usb"] as Target[]);
  const usbOK = (sources.data?.usb ?? []).length > 0;

  const doPair = useAction(() => api.post<Pairing>("/api/backups/vault-pair", { host: host.trim(), code: code.trim() }), { onDone: setPair });
  const names: Record<Target, string> = { usb: tr("Copy to the USB disk"), vault: tr("Off-site copy to another NAS"), cloud: tr("Off-site copy to the cloud") };
  const create = useAction((t: Target) => api.post<Created>("/api/protection/assistant", {
    target: t, name: t === "vault" && host ? `${names.vault} (${host.trim()})` : names[t], runNow: true,
    ...(t === "usb" ? { usbPath: usb } : t === "vault" ? pair : { s3Endpoint: s3.endpoint.trim(), bucket: s3.bucket.trim(), accessKey: s3.accessKey.trim(), secretKey: s3.secretKey.trim() }),
  }), {
    onDone: (r) => {
      setCreated(r);
      setStep("done");
      if (r.job) track(r.job);
      qc.invalidateQueries({ queryKey: ["protection"] });
      qc.invalidateQueries({ queryKey: ["backups"] });
    },
  });

  const download = () => {
    if (!created) return;
    const blob = new Blob([recoverySheet(created, info.data?.hostname || location.hostname)], { type: "text/plain;charset=utf-8" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `strataos-recovery-${created.task.name.replace(/[^A-Za-z0-9_-]+/g, "-").toLowerCase()}.txt`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  };

  const back = <Button onClick={() => setStep("choose")}>{tr("Back")}</Button>;
  let footer = <Button onClick={onClose}>{tr("Close")}</Button>;
  if (step === "usb") footer = <>{back}<Button variant="primary" disabled={!usb} loading={create.isPending} onClick={() => create.mutate("usb")}>{tr("Create the backup")}</Button></>;
  if (step === "vault") footer = <>{back}{pair ? <Button variant="primary" loading={create.isPending} onClick={() => create.mutate("vault")}>{tr("Create the backup")}</Button> : <Button variant="primary" disabled={!host.trim() || !code.trim()} loading={doPair.isPending} onClick={() => doPair.mutate()}>{tr("Pair")}</Button>}</>;
  if (step === "cloud") footer = <>{back}<Button variant="primary" disabled={!s3.endpoint.startsWith("https://") || !s3.bucket.trim() || !s3.accessKey.trim() || !s3.secretKey.trim()} loading={create.isPending} onClick={() => create.mutate("cloud")}>{tr("Create the backup")}</Button></>;
  if (step === "done") footer = <Button variant="primary" disabled={!noted} onClick={onClose}>{tr("Done")}</Button>;

  return (
    <Modal open onClose={step === "done" && !noted ? () => {} : onClose} wide title={<span className="flex items-center gap-2"><Sparkles size={16} />{tr("3-2-1 assistant")}</span>} footer={footer}>
      {step === "choose" && (
        <div className="space-y-4">
          <p className="text-[13px]">
            {suggest.need === "offsite" ? tr("Next step: a copy away from the NAS. It survives theft, fire, a power surge or ransomware reaching your network.")
              : suggest.need === "copy" ? tr("Next step: one more copy, on another medium than the disks of the NAS.")
                : tr("The 3-2-1 rule is met. You can still add a copy.")}
            {suggest.left > 1 && " " + tr("After this one, the assistant will suggest one more.")}
          </p>
          <div className="grid gap-3">
            {targets.map((t, i) => <TargetCard key={t} t={t} first={i === 0 && !!suggest.need} usbOK={usbOK} onPick={() => setStep(t)} />)}
          </div>
          <Notice>{tr("Every copy made here keeps earlier versions (one a day for a week, one a week for a month, one a month for a year) and is encrypted with a password made for you. It runs every night, and a first copy starts right away.")}</Notice>
          <button type="button" className="text-[12.5px] text-accent" onClick={onAdvanced}>{tr("Set everything myself (backup editor)")}</button>
        </div>
      )}
      {step === "usb" && (
        <div className="space-y-3">
          <p className="text-[13px] text-muted">{tr("Choose the USB disk. An empty disk is prepared for the backups (this erases it); a disk with files is used as it is.")}</p>
          {sources.data && <UsbPicker sources={sources.data} value={usb ? usb + "/" : ""} onPick={setUsb} />}
          <ErrorBox error={create.error} />
        </div>
      )}
      {step === "vault" && (
        <div className="space-y-3">
          <ol className="list-decimal space-y-1 pl-5 text-[13px]">
            <li>{tr("On the other StrataOS NAS: Backup → Backup vaults → New vault, then “Pairing code”.")}</li>
            <li>{tr("Type here its address (as you reach it from this NAS) and the code.")}</li>
          </ol>
          <Field label={tr("Address of the other NAS")} hint={tr("e.g. nas-family.example.net or 192.0.2.40")}><Input value={host} disabled={!!pair} onChange={(e) => setHost(e.target.value)} /></Field>
          <Field label={tr("Pairing code")}><Input value={code} disabled={!!pair} onChange={(e) => setCode(e.target.value)} placeholder="3F9A2-C41B0" /></Field>
          {pair && <Notice><span className="flex items-center gap-2"><CheckCircle2 size={15} className="text-ok" />{tr("Paired with the vault")}{pair.appendOnly ? " · " + tr("the other NAS keeps every version (nothing can be deleted from here)") : ""}</span></Notice>}
          <ErrorBox error={doPair.error || create.error} />
        </div>
      )}
      {step === "cloud" && (
        <div className="space-y-3">
          <ol className="list-decimal space-y-1 pl-5 text-[13px]">
            <li>{tr("At the provider, create a private bucket.")}</li>
            <li>{tr("Create an access key for this bucket only (Backblaze: an application key).")}</li>
            <li>{tr("Copy here the endpoint, the bucket name and the two parts of the key.")}</li>
          </ol>
          <Field label={tr("Provider")}>
            <Select value={prov} onChange={(e) => { const p = providers.find((x) => x.id === e.target.value)!; setProv(p.id); setS3({ ...s3, endpoint: p.endpoint }); }}>
              {providers.map((p) => <option key={p.id} value={p.id}>{p.label || tr("Other (S3-compatible)")}</option>)}
            </Select>
          </Field>
          <Field label={tr("Endpoint")} hint={tr("Shown with the bucket, with its region: change it if your bucket is elsewhere.")}><Input className="mono" value={s3.endpoint} onChange={(e) => setS3({ ...s3, endpoint: e.target.value })} /></Field>
          <Field label={tr("Bucket")}><Input value={s3.bucket} onChange={(e) => setS3({ ...s3, bucket: e.target.value })} /></Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Key ID")}><Input autoComplete="off" value={s3.accessKey} onChange={(e) => setS3({ ...s3, accessKey: e.target.value })} /></Field>
            <Field label={tr("Secret key")}><Input type="password" autoComplete="new-password" value={s3.secretKey} onChange={(e) => setS3({ ...s3, secretKey: e.target.value })} /></Field>
          </div>
          <ErrorBox error={create.error} />
        </div>
      )}
      {step === "done" && created && (
        <div className="space-y-4">
          <div className="flex items-center gap-2 text-[14px] font-medium"><CheckCircle2 size={18} className="text-ok" />{tr("“{0}” is created, its first copy has started.", created.task.name)}</div>
          <div className="rounded-2xl border border-warn/40 bg-warn/10 p-4">
            <div className="flex items-center gap-2 font-medium text-[13.5px]"><KeyRound size={16} />{tr("Write down the password of this backup")}</div>
            <p className="mt-1 text-[12.5px]">{tr("If the NAS is stolen or burns, this password is the only way to read the backup from another NAS. Keep it away from the NAS: on paper, or in a password manager.")}</p>
            <div className="mono mt-3 select-all break-all rounded-lg bg-panel px-3 py-2 text-[15px] tracking-wide">{created.password}</div>
            <div className="mt-3 flex flex-wrap gap-2">
              <Button size="sm" icon={<Copy size={14} />} onClick={async () => setCopied(await copyText(created.password))}>{copied ? tr("Copied") : tr("Copy")}</Button>
              <Button size="sm" icon={<Download size={14} />} onClick={download}>{tr("Download the recovery sheet")}</Button>
            </div>
          </div>
          <Checkbox checked={noted} onChange={setNoted} label={tr("I have written down the password somewhere safe")} />
        </div>
      )}
    </Modal>
  );
}
