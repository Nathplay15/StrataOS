import { useState } from "react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { tr } from "../lib/i18n";
import { Button, ErrorBox, Field, Input, Modal } from "./ui";

/** Opens an encrypted shared folder with its passphrase or its recovery key. */
export function UnlockModal({ name, onClose }: { name: string; onClose: () => void }) {
  const [secret, setSecret] = useState("");
  const [recovery, setRecovery] = useState(false);
  const unlock = useAction(() => api.post(`/api/shares/${encodeURIComponent(name)}/unlock`, recovery ? { recoveryKey: secret } : { passphrase: secret }), { success: tr("Folder unlocked"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Unlock {0}", name)} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" disabled={!secret} loading={unlock.isPending} onClick={() => unlock.mutate()}>{tr("Unlock")}</Button></>}>
      <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); if (secret) unlock.mutate(); }}>
        <Field label={recovery ? tr("Recovery key") : tr("Passphrase")}><Input autoFocus type={recovery ? "text" : "password"} className={recovery ? "mono" : ""} value={secret} onChange={(e) => setSecret(e.target.value)} /></Field>
        <button type="button" className="text-accent text-[12.5px]" onClick={() => { setRecovery(!recovery); setSecret(""); }}>{recovery ? tr("Use the passphrase") : tr("Forgot the passphrase? Use the recovery key")}</button>
        <ErrorBox error={unlock.error} />
      </form>
    </Modal>
  );
}
