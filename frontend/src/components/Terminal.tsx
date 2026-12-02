import { useEffect, useRef, useState } from "react";
import { Terminal as XTerm } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { wsURL } from "../lib/api";
import { tr } from "../lib/i18n";
import { copyText, readText } from "../lib/clipboard";
import { Button, Modal, useUI } from "./ui";

/** Interactive terminal bound to a StrataOS websocket endpoint (host shell or container exec).
 * Copy: selecting text copies it, Ctrl+Shift+C or right-click → Copy. Paste:
 * Ctrl+Shift+V (the browser's own paste) or right-click → Paste, sent as a
 * bracketed paste when the shell asked for it. Ctrl+C stays an interrupt. */
export function Terminal({ path, height = 480 }: { path: string; height?: number | string }) {
  const ref = useRef<HTMLDivElement>(null);
  const termRef = useRef<XTerm | null>(null);
  const [menu, setMenu] = useState<{ x: number; y: number; sel: boolean } | null>(null);
  const [manual, setManual] = useState<string | null>(null); // paste box when the page may not read the clipboard
  const { toast } = useUI();

  const copy = async () => {
    const t = termRef.current;
    const sel = t?.getSelection() ?? "";
    if (sel && !(await copyText(sel))) toast(tr("The browser refused the copy"), "error");
    t?.focus();
  };
  const paste = async () => {
    const text = await readText();
    if (text === null) {
      setManual("");
      return;
    }
    termRef.current?.paste(text);
    termRef.current?.focus();
  };

  useEffect(() => {
    if (!ref.current) return;
    const term = new XTerm({
      cursorBlink: true,
      fontSize: 13,
      fontFamily: "JetBrains Mono, ui-monospace, Menlo, monospace",
      theme: { background: "#0b0f1c", foreground: "#e6e9f2", cursor: "#6b83ff", selectionBackground: "#2a3557" },
    });
    termRef.current = term;
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(ref.current);
    fit.fit();
    // Ctrl+Shift+C copies; Ctrl+Shift+V is left to the browser, whose paste
    // event xterm turns into input (bracketed when the shell asked for it).
    term.attachCustomKeyEventHandler((e) => {
      if (e.type !== "keydown" || !e.ctrlKey || !e.shiftKey || e.altKey) return true;
      const k = e.key.toLowerCase();
      if (k === "c") {
        e.preventDefault();
        const sel = term.getSelection();
        if (sel) void copyText(sel);
        return false;
      }
      return k !== "v";
    });
    const ws = new WebSocket(wsURL(path));
    ws.binaryType = "arraybuffer";
    const send = (m: object) => ws.readyState === WebSocket.OPEN && ws.send(JSON.stringify(m));
    ws.onopen = () => {
      send({ type: "resize", cols: term.cols, rows: term.rows });
      term.focus();
    };
    ws.onmessage = (e) => term.write(typeof e.data === "string" ? e.data : new Uint8Array(e.data));
    ws.onclose = () => term.write(`\r\n\x1b[90m[${tr("connection closed")}]\x1b[0m\r\n`);
    const d1 = term.onData((data) => send({ type: "input", data }));
    const d2 = term.onResize(({ cols, rows }) => send({ type: "resize", cols, rows }));
    // Selecting copies (as in most terminals), once the mouse is released.
    let selTimer: number | undefined;
    const d3 = term.onSelectionChange(() => {
      window.clearTimeout(selTimer);
      selTimer = window.setTimeout(() => {
        const sel = term.getSelection();
        if (sel) void copyText(sel);
      }, 300);
    });
    const ro = new ResizeObserver(() => fit.fit());
    ro.observe(ref.current);
    return () => {
      window.clearTimeout(selTimer);
      ro.disconnect();
      d1.dispose();
      d2.dispose();
      d3.dispose();
      ws.close();
      term.dispose();
      termRef.current = null;
    };
  }, [path]);

  useEffect(() => {
    if (!menu) return;
    const close = () => setMenu(null);
    window.addEventListener("click", close);
    window.addEventListener("keydown", close);
    return () => {
      window.removeEventListener("click", close);
      window.removeEventListener("keydown", close);
    };
  }, [menu]);

  return (
    <>
      <div
        ref={ref}
        className="overflow-hidden rounded-xl border border-line bg-[#0b0f1c]"
        style={{ height }}
        onContextMenu={(e) => {
          e.preventDefault();
          setMenu({ x: e.clientX, y: e.clientY, sel: !!termRef.current?.hasSelection() });
        }}
      />
      {menu && (
        <div role="menu" className="fixed z-50 min-w-36 rounded-lg border border-line bg-panel p-1 text-[13px] shadow-lg" style={{ left: menu.x, top: menu.y }}>
          <button role="menuitem" disabled={!menu.sel} className="block w-full rounded px-3 py-1.5 text-left hover:bg-panel-2 disabled:opacity-40" onClick={() => void copy()}>{tr("Copy")}<span className="ml-4 text-muted">Ctrl+Shift+C</span></button>
          <button role="menuitem" className="block w-full rounded px-3 py-1.5 text-left hover:bg-panel-2" onClick={() => void paste()}>{tr("Paste")}<span className="ml-4 text-muted">Ctrl+Shift+V</span></button>
        </div>
      )}
      <Modal
        open={manual !== null}
        onClose={() => setManual(null)}
        title={tr("Paste into the terminal")}
        footer={<Button variant="primary" onClick={() => { termRef.current?.paste(manual ?? ""); setManual(null); termRef.current?.focus(); }}>{tr("Send")}</Button>}
      >
        <p className="mb-2 text-[12.5px] text-muted">{tr("This page may not read the clipboard (it is not opened over HTTPS): paste the text here with Ctrl+V.")}</p>
        <textarea autoFocus className="mono h-32 w-full rounded-lg border border-line bg-panel-2 p-2 text-[12.5px]" value={manual ?? ""} onChange={(e) => setManual(e.target.value)} />
      </Modal>
    </>
  );
}
