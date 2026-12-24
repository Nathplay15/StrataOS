import { useEffect, useState, type ReactNode } from "react";
import { AlertTriangle } from "lucide-react";
import { tr } from "../lib/i18n";
import { Button, Checkbox, ErrorBox, Modal } from "./ui";
import { ConfirmPassword, useNeedPassword } from "./ConfirmPassword";

/**
 * The pattern of destructive actions (erase a drive, delete a volume, reset):
 *  1. a warning that says plainly what will be lost;
 *  2. a button named after the action ("Erase", "Delete all data"), not "OK",
 *     enabled once the "I understand" box is ticked when `accept` is given;
 *  3. the account's password typed again (skipped for an account without a
 *     password: the server then asks for a recent sign-in instead).
 * `onConfirm` receives the password ("" when none was asked) to send with
 * the request; the server checks it. If it throws, the error shows in the
 * dialog and the person can try again.
 *
 *   <DangerDialog open={open} onClose={() => setOpen(false)}
 *     title={tr("Erase the drive {0}?", name)}
 *     consequence={tr("Everything on this drive will be lost.")}
 *     action={tr("Erase")} accept={tr("I understand")}
 *     onConfirm={(password) => api.post(`/api/storage/disks/${id}/erase`, { password })} />
 */
export function DangerDialog({ open, onClose, title, consequence, action, accept, password = true, onConfirm, onDone }: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  /** What will be lost, in one or two plain sentences. */
  consequence: ReactNode;
  /** Label of the button: the verb of the action. */
  action: string;
  /** Label of a box to tick before the button is enabled (e.g. "I understand"). */
  accept?: string;
  /** Ask for the account's password (default true). */
  password?: boolean;
  onConfirm: (password: string) => Promise<unknown> | unknown;
  /** Called after onConfirm succeeded (the dialog closes itself). */
  onDone?: () => void;
}) {
  const needPassword = useNeedPassword() && password;
  const [step, setStep] = useState<"warn" | "password">("warn");
  const [accepted, setAccepted] = useState(false);
  const [pw, setPw] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    if (!open) return;
    setStep("warn");
    setAccepted(false);
    setPw("");
    setError(null);
  }, [open]);

  const run = async () => {
    setBusy(true);
    setError(null);
    try {
      await onConfirm(needPassword ? pw : "");
      onClose();
      onDone?.();
    } catch (e) {
      setError(e);
      setPw("");
    } finally {
      setBusy(false);
    }
  };
  const next = () => (needPassword ? setStep("password") : run());

  return (
    <Modal
      open={open}
      onClose={busy ? () => {} : onClose}
      title={title}
      footer={
        <>
          <Button onClick={step === "password" ? () => { setStep("warn"); setError(null); } : onClose} disabled={busy}>{step === "password" ? tr("Back") : tr("Cancel")}</Button>
          <Button variant="danger" loading={busy} disabled={step === "warn" ? !!accept && !accepted : !pw} onClick={step === "warn" ? next : run} data-danger-action>
            {action}
          </Button>
        </>
      }
    >
      {step === "warn" ? (
        <div className="space-y-4 text-[13.5px]">
          <div className="flex items-start gap-3">
            <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-danger/10 text-danger"><AlertTriangle size={18} /></span>
            <div className="min-w-0 pt-1.5">{consequence}</div>
          </div>
          {accept && <Checkbox checked={accepted} onChange={setAccepted} label={accept} />}
          {!needPassword && error ? <ErrorBox error={error} /> : null}
        </div>
      ) : (
        <form className="space-y-4 text-[13.5px]" onSubmit={(e) => { e.preventDefault(); if (pw && !busy) run(); }}>
          <p className="text-muted">{tr("For your safety, type the password of your account again.")}</p>
          <ConfirmPassword value={pw} onChange={setPw} />
          {error ? <ErrorBox error={error} /> : null}
        </form>
      )}
    </Modal>
  );
}
