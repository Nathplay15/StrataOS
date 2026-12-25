import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ImageIcon, RotateCcw, Upload } from "lucide-react";
import { api } from "../lib/api";
import { srv, tr } from "../lib/i18n";
import { useAuthBackground } from "../pages/Auth";
import { prepareImage } from "./Appearance";
import { Button, Card, ErrorBox, useUI } from "./ui";

/** Settings card "Sign-in page": the picture behind the sign-in card
 *  (api/h_loginbg.go). Applied at once, for everybody. */
export function LoginBackgroundCard() {
  const qc = useQueryClient();
  const { toast } = useUI();
  const background = useAuthBackground();
  const custom = background.includes("/api/login/background");
  const file = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<unknown>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: ["setup"] });

  const upload = async (f: File | undefined) => {
    if (!f) return;
    setBusy(true);
    setErr(null);
    try {
      const blob = await prepareImage(f);
      const res = await fetch("/api/login/background", { method: "PUT", headers: { "Content-Type": "image/jpeg", "X-Strata": "1" }, body: blob, credentials: "same-origin" });
      if (!res.ok) throw new Error(srv((await res.json().catch(() => ({}))).error ?? res.statusText));
      await refresh();
      toast(tr("Sign-in page background changed"));
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
      if (file.current) file.current.value = "";
    }
  };
  const reset = async () => {
    setBusy(true);
    setErr(null);
    try {
      await api.del("/api/login/background");
      await refresh();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card id="settings-login-page" title={<span className="flex items-center gap-2"><ImageIcon size={16} /> {" "}{tr("Sign-in page")}</span>}>
      <div className="flex flex-wrap items-center gap-4">
        {/* A small picture of the sign-in page: the background and the card. */}
        <div className="relative flex h-24 w-40 shrink-0 items-center justify-center overflow-hidden rounded-[var(--radius-ctl)] border border-line" style={{ background }} aria-hidden>
          <div className="h-12 w-12 rounded-md bg-white/85 shadow" />
        </div>
        <div className="min-w-[12rem] flex-1 space-y-3">
          <p className="text-[13px] text-muted">{tr("The picture shown behind the sign-in card, for everybody. JPEG, PNG or GIF; large pictures are made smaller.")}</p>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="primary" icon={<Upload size={14} />} loading={busy} onClick={() => file.current?.click()}>{tr("Change the background")}</Button>
            {custom && <Button size="sm" icon={<RotateCcw size={14} />} disabled={busy} onClick={reset}>{tr("Use the default")}</Button>}
          </div>
          <input ref={file} type="file" accept="image/jpeg,image/png,image/gif,image/webp" className="hidden" onChange={(e) => upload(e.target.files?.[0])} />
          <ErrorBox error={err} />
        </div>
      </div>
    </Card>
  );
}
