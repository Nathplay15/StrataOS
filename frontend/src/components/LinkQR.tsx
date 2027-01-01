import { useEffect, useState } from "react";
import QRCode from "qrcode";
import { Copy, Download, QrCode } from "lucide-react";
import { copyText } from "../lib/clipboard";
import { qrFileName } from "../lib/qr";
import { tr } from "../lib/i18n";
import { Button, Modal, Spinner } from "./ui";

/** The QR code of a public link, to scan with a phone or to save and print. */
export function LinkQR({ url, name, size = 180 }: { url: string; name: string; size?: number }) {
  const [qr, setQr] = useState("");
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    setFailed(false);
    QRCode.toDataURL(url, { margin: 1, width: 480 }).then(setQr).catch(() => { setQr(""); setFailed(true); });
  }, [url]);
  if (failed) return null;
  return (
    <div className="flex flex-col items-center gap-3 text-center" data-link-qr={url}>
      {qr ? <img src={qr} alt={tr("QR code of the link")} width={size} height={size} className="rounded-xl bg-white p-2" /> : <Spinner />}
      <p className="text-[12.5px] text-muted">{tr("Scan this code with the camera of a phone to open the link.")}</p>
      {qr && <a href={qr} download={qrFileName(name)} className="inline-flex items-center gap-1.5 rounded-lg bg-panel-2 px-3 py-1.5 text-[12.5px] font-medium text-accent hover:bg-accent-soft"><Download size={14} />{tr("Save the code")}</a>}
    </div>
  );
}

/** The code of an existing link, in its own dialog. */
export function LinkQRModal({ url, name, onClose }: { url: string; name: string; onClose: () => void }) {
  const [copied, setCopied] = useState(false);
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><QrCode size={16} />{name}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <div className="flex flex-col items-center gap-4">
        <LinkQR url={url} name={name} size={240} />
        <code className="max-w-full break-all rounded-lg bg-panel-2 px-2 py-1 text-[12px]">{url}</code>
        <Button icon={<Copy size={14} />} onClick={async () => setCopied(await copyText(url))}>{copied ? tr("Copied") : tr("Copy the link")}</Button>
      </div>
    </Modal>
  );
}
