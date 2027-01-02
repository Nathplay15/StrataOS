import { Component, createContext, useCallback, useContext, useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode, type ButtonHTMLAttributes, type InputHTMLAttributes, type SelectHTMLAttributes } from "react";
import { createPortal } from "react-dom";
import { AlertTriangle, CheckCircle2, Info, Loader2, RefreshCcw, X, XCircle } from "lucide-react";
import { cx } from "../lib/format";
import { InWindow } from "../desktop/context";
import { srv, tr } from "../lib/i18n";
import { reportError } from "../lib/errlog";
import { errorDetail } from "../lib/api";

/* ---------- Page error boundary ---------- */

/** Keeps a page that crashes inside its own frame: the rest of the interface
 *  (other windows, menus) goes on working. Give it a key that changes with the
 *  page so that leaving the page clears the error. */
export class PageBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null };
  static getDerivedStateFromError(error: Error) { return { error }; }
  componentDidCatch(error: Error) { console.error(error); reportError("render", error); }
  render() {
    if (!this.state.error) return this.props.children;
    return (
      <div className="card mx-auto mt-6 max-w-xl p-6 text-center">
        <AlertTriangle className="mx-auto text-warn" size={28} />
        <div className="mt-3 font-semibold">{tr("This page hit an error")}</div>
        <div className="text-muted mt-1 break-words text-[12.5px]">{this.state.error.message}</div>
        <Button className="mt-4" icon={<RefreshCcw size={14} />} onClick={() => this.setState({ error: null })}>{tr("Try again")}</Button>
      </div>
    );
  }
}

/** The last resort around the whole interface: a card instead of a blank page. */
export class RootBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null };
  static getDerivedStateFromError(error: Error) { return { error }; }
  componentDidCatch(error: Error) { console.error(error); reportError("render", error); }
  render() {
    if (!this.state.error) return this.props.children;
    return (
      <div className="flex min-h-full items-center justify-center p-4">
        <div className="card max-w-md p-6 text-center">
          <AlertTriangle className="mx-auto text-warn" size={28} />
          <div className="mt-3 font-semibold">{tr("Something went wrong")}</div>
          <div className="text-muted mt-1 text-[13px]">{tr("The error was recorded in the NAS log. Reloading the page usually fixes it.")}</div>
          <Button className="mt-4" variant="primary" icon={<RefreshCcw size={14} />} onClick={() => location.reload()}>{tr("Reload")}</Button>
        </div>
      </div>
    );
  }
}

/* ---------- Buttons ---------- */

type Variant = "primary" | "secondary" | "ghost" | "danger";

export function Button({ variant = "secondary", size = "md", loading, icon, className, children, disabled, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; size?: "sm" | "md"; loading?: boolean; icon?: ReactNode }) {
  const styles: Record<Variant, string> = {
    primary: "bg-accent-fill border border-transparent text-white hover:brightness-110 shadow-sm",
    // Grey filled (standard look) or outlined (glass, modern): look variables of index.css.
    secondary: "bg-[var(--btn2-bg)] border border-[var(--btn2-line)] hover:bg-[var(--btn2-bg-hover)] hover:border-[var(--btn2-line-hover)] text-fg",
    ghost: "border border-transparent hover:bg-field text-fg",
    danger: "bg-danger-fill border border-transparent text-white hover:brightness-110",
  };
  return (
    <button
      className={cx(
        "btn inline-flex items-center justify-center gap-2 rounded-[var(--radius-ctl)] font-medium transition disabled:opacity-50 disabled:pointer-events-none whitespace-nowrap",
        `btn-${variant}`,
        size === "sm" ? "px-2.5 py-1.5 text-[12.5px]" : "px-3.5 py-2 text-[13.5px]",
        styles[variant],
        className,
      )}
      disabled={disabled || loading}
      {...rest}
    >
      {loading ? <Loader2 size={15} className="animate-spin" /> : icon}
      {children}
    </button>
  );
}

export function IconButton({ title, className, children, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { title: string }) {
  return (
    <button title={title} aria-label={title} className={cx("inline-flex h-8 w-8 items-center justify-center rounded-[var(--radius-ctl)] text-muted hover:bg-field hover:text-fg transition disabled:opacity-40", className)} {...rest}>
      {children}
    </button>
  );
}

/* ---------- Layout primitives ---------- */

export function PageHeader({ title, subtitle, icon, actions }: { title: string; subtitle?: string; icon?: ReactNode; actions?: ReactNode }) {
  // Inside a desktop window the title bar already names the app: keep a compact header.
  const inWindow = useContext(InWindow);
  if (inWindow) {
    return (
      <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-[16px] font-semibold tracking-tight">{title}</h1>
          {subtitle && <p className="text-muted text-[12.5px]">{subtitle}</p>}
        </div>
        {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
      </div>
    );
  }
  return (
    <div className="page-head mb-6 flex flex-wrap items-start justify-between gap-4">
      <div className="flex items-center gap-3">
        {icon && <div className="page-head-icon flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-accent-soft text-accent">{icon}</div>}
        <div>
          <h1 className="text-[20px] font-semibold tracking-tight">{title}</h1>
          {subtitle && <p className="text-muted text-[13px]">{subtitle}</p>}
        </div>
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

export function Card({ id, title, actions, children, className, pad = true, ...data }: { id?: string; title?: ReactNode; actions?: ReactNode; children: ReactNode; className?: string; pad?: boolean } & { [k: `data-${string}`]: string | undefined }) {
  // data-* attributes (data-app…) are kept: tests and the guided tours find cards by them.
  return (
    <section id={id} className={cx("card overflow-hidden scroll-mt-4", className)} {...data}>
      {(title || actions) && (
        <header className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 border-b border-line px-5 py-3.5">
          <h2 className="font-semibold text-[14px]">{title}</h2>
          {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </header>
      )}
      <div className={pad ? "p-5" : ""}>{children}</div>
    </section>
  );
}

export function Stat({ label, value, sub, icon, tone = "accent" }: { label: string; value: ReactNode; sub?: ReactNode; icon?: ReactNode; tone?: "accent" | "ok" | "warn" | "danger" }) {
  const tones = { accent: "text-accent bg-accent-soft", ok: "text-ok bg-ok/10", warn: "text-warn bg-warn/10", danger: "text-danger bg-danger/10" };
  return (
    <div className="card flex items-center gap-4 p-4">
      {icon && <div data-tone={tone} className={cx("stat-icon flex h-11 w-11 shrink-0 items-center justify-center rounded-xl", tones[tone])}>{icon}</div>}
      <div className="min-w-0">
        <div className="text-muted text-[12px]">{label}</div>
        <div className="text-[19px] font-semibold leading-tight">{value}</div>
        {sub && <div className="text-muted text-[12px] truncate">{sub}</div>}
      </div>
    </div>
  );
}

export function Badge({ tone = "neutral", children, dot, title }: { tone?: "neutral" | "ok" | "warn" | "danger" | "accent"; children: ReactNode; dot?: boolean; title?: string }) {
  const tones = {
    neutral: "bg-panel-2 text-muted border-line",
    ok: "bg-ok/10 text-ok border-ok/20",
    warn: "bg-warn/10 text-warn border-warn/20",
    danger: "bg-danger/10 text-danger border-danger/20",
    accent: "bg-accent-soft text-accent border-accent/20",
  };
  return (
    <span title={title} className={cx("badge inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11.5px] font-medium whitespace-nowrap", tones[tone])}>
      {dot && <span className="h-1.5 w-1.5 rounded-full bg-current" />}
      {children}
    </span>
  );
}

export function healthTone(h: string): "ok" | "warn" | "danger" | "neutral" {
  const s = h.toLowerCase();
  if (["healthy", "online", "running", "active", "passed", "success"].includes(s)) return "ok";
  if (["degraded", "rebuilding", "partial", "unmounted", "paused", "restarting"].includes(s)) return "warn";
  if (["failed", "faulted", "unavail", "removed", "dead", "exited", "error"].includes(s)) return "danger";
  return "neutral";
}

const healthLabels: Record<string, string> = {
  healthy: tr("Healthy"), degraded: tr("Degraded"), rebuilding: tr("Rebuilding"), failed: tr("Failed"), inactive: tr("Inactive"), unmounted: tr("Not mounted"),
  running: tr("In progress"), stopped: tr("Stopped"), partial: tr("Partial"), exited: tr("Stopped"), created: tr("Created"), paused: tr("Paused"), restarting: tr("Restarting"),
};

export function Health({ value }: { value: string }) {
  return <Badge tone={healthTone(value)} dot>{healthLabels[value] ?? value}</Badge>;
}

export function Progress({ value, tone, className, indeterminate }: { value: number; tone?: "ok" | "warn" | "danger" | "accent"; className?: string; indeterminate?: boolean }) {
  const t = tone ?? (value > 90 ? "danger" : value > 75 ? "warn" : "accent");
  const colors = { accent: "bg-gradient-to-r from-accent to-accent-2", ok: "bg-ok", warn: "bg-warn", danger: "bg-danger" };
  return (
    <div className={cx("bar-track h-2 w-full overflow-hidden rounded-full bg-panel-2 border border-line", className)}>
      <div className={cx("bar-fill h-full rounded-full transition-all duration-500", colors[t], indeterminate && "animate-pulse")} style={{ width: `${indeterminate ? 100 : Math.max(0, Math.min(100, value))}%` }} />
    </div>
  );
}

export function Spinner({ label }: { label?: string }) {
  return (
    <div className="flex items-center justify-center gap-2 py-10 text-muted">
      <Loader2 className="animate-spin" size={18} /> {label ?? tr("Loading…")}
    </div>
  );
}

export function Empty({ icon, title, text, action }: { icon?: ReactNode; title: string; text?: string; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center gap-2 py-12 text-center">
      {icon && <div className="mb-1 flex h-12 w-12 items-center justify-center rounded-2xl bg-panel-2 text-muted">{icon}</div>}
      <div className="font-medium">{title}</div>
      {text && <div className="max-w-md text-muted text-[13px]">{text}</div>}
      {action && <div className="mt-3">{action}</div>}
    </div>
  );
}

export function ErrorBox({ error }: { error: unknown }) {
  if (!error) return null;
  const detail = errorDetail(error);
  return (
    <div className="flex items-start gap-2 rounded-xl border border-danger/30 bg-danger/10 px-4 py-3 text-danger text-[13px]">
      <XCircle size={16} className="mt-0.5 shrink-0" />
      <div className="min-w-0">
        <span className="break-words">{srv(error instanceof Error ? error.message : String(error))}</span>
        {detail && <TechnicalDetails text={detail} />}
      </div>
    </div>
  );
}

/** The raw text behind a plain error message, folded: for the curious and for support. */
export function TechnicalDetails({ text }: { text: string }) {
  return (
    <details className="mt-1.5 text-[12px] text-muted">
      <summary className="cursor-pointer select-none">{tr("Technical details")}</summary>
      <pre className="mt-1 max-h-40 overflow-auto whitespace-pre-wrap break-all font-mono text-[11.5px]">{text}</pre>
    </details>
  );
}

/** Technical detail kept out of the way in plain language: folded under "Details". */
export function Details({ children, label, className }: { children: ReactNode; label?: string; className?: string }) {
  return (
    <details className={cx("text-[12px] text-muted", className)}>
      <summary className="cursor-pointer select-none">{label ?? tr("Details")}</summary>
      <div className="mt-1 break-words">{children}</div>
    </details>
  );
}

export function Notice({ tone = "info", children }: { tone?: "info" | "warn"; children: ReactNode }) {
  return (
    <div className={cx("flex items-start gap-2 rounded-xl border px-4 py-3 text-[13px]", tone === "warn" ? "border-warn/30 bg-warn/10 text-warn" : "border-accent/25 bg-accent-soft text-fg")}>
      {tone === "warn" ? <AlertTriangle size={16} className="mt-0.5 shrink-0" /> : <Info size={16} className="mt-0.5 shrink-0 text-accent" />}
      <div>{children}</div>
    </div>
  );
}

export function Tabs<T extends string>({ tabs, value, onChange }: { tabs: { id: T; label: ReactNode }[]; value: T; onChange: (v: T) => void }) {
  return (
    <div className="seg tabs mb-5 flex gap-1 overflow-x-auto rounded-xl border border-line bg-panel p-1">
      {tabs.map((t) => (
        <button key={t.id} onClick={() => onChange(t.id)} aria-pressed={value === t.id} className={cx("seg-item rounded-lg px-3.5 py-1.5 text-[13px] font-medium whitespace-nowrap transition", value === t.id ? "bg-accent text-white shadow-sm" : "text-muted hover:text-fg hover:bg-panel-2")}>
          {t.label}
        </button>
      ))}
    </div>
  );
}

/* ---------- Side menu ---------- */

export interface SideNavItem {
  id: string;
  label: ReactNode;
  icon?: ReactNode;
  /** Heading of the group (consecutive items with the same group share one). */
  group?: string;
}

/** The side menu of a suite window or an app with sections: icon + label
 *  items, the current one highlighted, optional group headings, and an
 *  optional footer pinned at the bottom (settings, refresh…). */
export function SideNav({ items, value, onChange, footer, className, label }: { items: SideNavItem[]; value: string; onChange: (id: string) => void; footer?: ReactNode; className?: string; label?: string }) {
  let group: string | undefined;
  return (
    <nav aria-label={label} className={cx("side-nav flex flex-col", className)}>
      <div className="space-y-0.5">
        {items.map((s) => {
          const heading = s.group && s.group !== group ? s.group : null;
          group = s.group;
          return (
            <div key={s.id}>
              {heading && <div className="side-nav-group px-3 pb-1 pt-3 text-[11px] font-semibold uppercase tracking-wide text-muted">{heading}</div>}
              <button
                type="button"
                onClick={() => onChange(s.id)}
                aria-current={s.id === value ? "page" : undefined}
                className={cx("side-item flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-left text-[13px] transition", s.id === value ? "bg-accent-soft font-medium text-accent" : "text-muted hover:bg-panel-2 hover:text-fg")}
              >
                {s.icon}
                {s.label}
              </button>
            </div>
          );
        })}
      </div>
      {footer && <div className="mt-auto space-y-0.5 pt-2">{footer}</div>}
    </nav>
  );
}

/* ---------- Forms ---------- */

// The label and hint of the enclosing Field, so that its Input / Select get
// an accessible name and description even when the Field holds several controls.
const FieldCtx = createContext<{ labelId: string; hintId?: string } | null>(null);

function useFieldAria(p: { "aria-label"?: string; "aria-labelledby"?: string; "aria-describedby"?: string }) {
  const f = useContext(FieldCtx);
  if (!f) return {};
  return {
    "aria-labelledby": p["aria-labelledby"] ?? (p["aria-label"] ? undefined : f.labelId),
    "aria-describedby": p["aria-describedby"] ?? f.hintId,
  };
}

export function Field({ label, hint, children, className }: { label: string; hint?: ReactNode; children: ReactNode; className?: string }) {
  const id = useId();
  const ctx = { labelId: `${id}-label`, hintId: hint ? `${id}-hint` : undefined };
  return (
    <label className={cx("block", className)}>
      <span id={ctx.labelId} className="mb-1.5 block text-[12.5px] font-medium text-muted">{label}</span>
      <FieldCtx.Provider value={ctx}>{children}</FieldCtx.Provider>
      {hint && <span id={ctx.hintId} className="mt-1 block text-[11.5px] text-muted">{hint}</span>}
    </label>
  );
}

export function Input(props: InputHTMLAttributes<HTMLInputElement>) {
  const aria = useFieldAria(props);
  return <input {...props} {...aria} className={cx("input", props.className)} />;
}

export function Select({ children, ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  const aria = useFieldAria(props);
  return (
    <select {...props} {...aria} className={cx("input appearance-none pr-8", props.className)} style={{ backgroundImage: "linear-gradient(45deg,transparent 50%,var(--muted) 50%),linear-gradient(135deg,var(--muted) 50%,transparent 50%)", backgroundPosition: "calc(100% - 15px) 50%, calc(100% - 10px) 50%", backgroundSize: "5px 5px", backgroundRepeat: "no-repeat" }}>
      {children}
    </select>
  );
}

export function Switch({ checked, onChange, label, hint, disabled, "aria-label": ariaLabel }: { checked: boolean; onChange: (v: boolean) => void; label?: ReactNode; hint?: ReactNode; disabled?: boolean; "aria-label"?: string }) {
  const id = useId();
  const field = useContext(FieldCtx);
  // Named by its own label, else by the enclosing Field's.
  const labelledBy = ariaLabel ? undefined : label ? `${id}-label` : field?.labelId;
  return (
    <label className={cx("flex items-start gap-3 select-none", disabled ? "opacity-50" : "cursor-pointer")}>
      <button type="button" role="switch" aria-checked={checked} aria-label={ariaLabel} aria-labelledby={labelledBy} aria-describedby={hint ? `${id}-hint` : field?.hintId} disabled={disabled} onClick={() => onChange(!checked)} className={cx("relative mt-0.5 h-5 w-9 shrink-0 rounded-full transition", checked ? "bg-accent" : "bg-line")}>
        <span className={cx("absolute top-0.5 h-4 w-4 rounded-full bg-white shadow transition-all", checked ? "left-[18px]" : "left-0.5")} />
      </button>
      {(label || hint) && (
        <span>
          {label && <span id={`${id}-label`} className="block text-[13.5px]">{label}</span>}
          {hint && <span id={`${id}-hint`} className="block text-[12px] text-muted">{hint}</span>}
        </span>
      )}
    </label>
  );
}

export function Checkbox({ checked, onChange, label, disabled }: { checked: boolean; onChange: (v: boolean) => void; label?: ReactNode; disabled?: boolean }) {
  return (
    <label className={cx("inline-flex items-center gap-2 select-none", disabled ? "opacity-50" : "cursor-pointer")}>
      <input type="checkbox" className="h-4 w-4 accent-[var(--accent)]" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  );
}

/* ---------- Modal ---------- */

// Open modals, the last one on top: Escape closes only the top one (a dialog
// opened from another dialog must not close both).
const openModals: symbol[] = [];

export function Modal({ open, onClose, title, children, footer, wide }: { open: boolean; onClose: () => void; title: ReactNode; children: ReactNode; footer?: ReactNode; wide?: boolean | "xl" }) {
  const titleId = useId();
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  useEffect(() => {
    if (!open) return;
    const me = Symbol("modal");
    openModals.push(me);
    const h = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || openModals[openModals.length - 1] !== me) return;
      closeRef.current();
    };
    window.addEventListener("keydown", h);
    return () => {
      window.removeEventListener("keydown", h);
      const i = openModals.indexOf(me);
      if (i >= 0) openModals.splice(i, 1);
    };
  }, [open]);
  if (!open) return null;
  // Portal to <body>: inside a desktop window the dialog must cover every window and the taskbar.
  // Bold title on the left, × on the right, actions at the bottom right (Cancel, then the main one).
  return createPortal(
    <div className="fixed inset-0 z-[9500] flex items-start justify-center overflow-y-auto bg-black/45 p-4 backdrop-blur-[2px] sm:items-center" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div role="dialog" aria-modal="true" aria-labelledby={titleId} className={cx("modal card card-raised my-8 flex max-h-[90vh] w-full flex-col", wide === "xl" ? "max-w-5xl" : wide ? "max-w-3xl" : "max-w-lg")}>
        <header className="flex items-center justify-between gap-3 px-6 pb-1 pt-4">
          <h3 id={titleId} className="text-[15.5px] font-semibold tracking-tight">{title}</h3>
          <IconButton title={tr("Close")} onClick={onClose} className="-mr-2">
            <X size={17} />
          </IconButton>
        </header>
        <div className="overflow-y-auto px-6 py-4">{children}</div>
        {footer && <footer className="flex flex-wrap justify-end gap-2 px-6 pb-5 pt-2">{footer}</footer>}
      </div>
    </div>,
    document.body,
  );
}

/** An item of a menu (Popover role="menu"): icon and label; danger in red,
 *  for destructive actions (delete, erase…). */
export function MenuItem({ icon, children, danger, className, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { icon?: ReactNode; danger?: boolean }) {
  return (
    <button type="button" role="menuitem" data-danger={danger || undefined} className={cx("menu-item", className)} {...rest}>
      {icon}
      <span className="min-w-0 flex-1 truncate">{children}</span>
    </button>
  );
}

/* ---------- Toasts & confirmations ---------- */

type Toast = { id: number; tone: "ok" | "error" | "info"; text: string; detail?: string };
type ConfirmOpts = { title: string; text: ReactNode; confirm?: string; danger?: boolean; typeToConfirm?: string };

interface UICtx {
  /** detail: the technical text behind an error, folded under "Technical details". */
  toast: (text: string, tone?: Toast["tone"], detail?: string) => void;
  confirm: (o: ConfirmOpts) => Promise<boolean>;
}

const Ctx = createContext<UICtx>({ toast: () => {}, confirm: async () => false });
export const useUI = () => useContext(Ctx);

export function UIProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [conf, setConf] = useState<(ConfirmOpts & { resolve: (v: boolean) => void }) | null>(null);
  const [typed, setTyped] = useState("");
  const idRef = useRef(0);

  const toast = useCallback((text: string, tone: Toast["tone"] = "ok", detail?: string) => {
    const id = ++idRef.current;
    setToasts((t) => [...t, { id, tone, text, detail }]);
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), detail ? 20000 : tone === "error" ? 8000 : 4000);
  }, []);

  const confirm = useCallback((o: ConfirmOpts) => new Promise<boolean>((resolve) => {
    setTyped("");
    setConf({ ...o, resolve });
  }), []);

  const close = (v: boolean) => {
    conf?.resolve(v);
    setConf(null);
  };

  return (
    <Ctx.Provider value={{ toast, confirm }}>
      {children}
      <div className="fixed bottom-4 right-4 z-[9600] flex w-[360px] max-w-[calc(100vw-2rem)] flex-col gap-2" role="status" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} data-tone={t.tone} className="toast card card-raised flex items-start gap-2.5 px-4 py-3 text-[13px] animate-[fadeIn_.2s]">
            {t.tone === "ok" ? <CheckCircle2 size={17} className="mt-0.5 shrink-0 text-ok" /> : t.tone === "error" ? <XCircle size={17} className="mt-0.5 shrink-0 text-danger" /> : <Info size={17} className="mt-0.5 shrink-0 text-accent" />}
            <div className="min-w-0 flex-1">
              <span className="break-words">{t.text}</span>
              {t.detail && <TechnicalDetails text={t.detail} />}
            </div>
            {t.detail && <button type="button" aria-label={tr("Close")} className="shrink-0 text-muted hover:text-fg" onClick={() => setToasts((l) => l.filter((x) => x.id !== t.id))}><X size={14} /></button>}
          </div>
        ))}
      </div>
      <Modal
        open={!!conf}
        onClose={() => close(false)}
        title={conf?.title}
        footer={
          <>
            <Button onClick={() => close(false)}>{tr("Cancel")}</Button>
            <Button variant={conf?.danger ? "danger" : "primary"} disabled={!!conf?.typeToConfirm && typed !== conf.typeToConfirm} onClick={() => close(true)}>
              {conf?.confirm ?? tr("Confirm")}
            </Button>
          </>
        }
      >
        <div className="space-y-4 text-[13.5px]">
          <div>{conf?.text}</div>
          {conf?.typeToConfirm && (
            <Field label={tr("Type \"{0}\" to confirm", conf.typeToConfirm)}>
              <Input autoFocus value={typed} onChange={(e) => setTyped(e.target.value)} />
            </Field>
          )}
        </div>
      </Modal>
    </Ctx.Provider>
  );
}

/** A menu or popover under its anchor, drawn over the whole page (through a
 * portal: a glass panel would otherwise clip it, paint later panels over it,
 * and confine its click-catcher). Closes on a click outside or Escape. */
export function Popover({ anchor, onClose, align = "right", className, children, role = "menu", label }: { anchor: React.RefObject<HTMLElement | null>; onClose: () => void; align?: "left" | "right" | "center"; className?: string; children: ReactNode; role?: string; label?: string }) {
  const [pos, setPos] = useState<CSSProperties | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  useLayoutEffect(() => {
    const place = () => {
      const r = anchor.current?.getBoundingClientRect();
      if (!r) return;
      const top = r.bottom + 4;
      setPos(align === "right" ? { top, right: Math.max(8, window.innerWidth - r.right) } : align === "left" ? { top, left: Math.max(8, r.left) } : { top, left: r.left + r.width / 2, transform: "translateX(-50%)" });
    };
    place();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => { window.removeEventListener("resize", place); window.removeEventListener("scroll", place, true); };
  }, [anchor, align]);
  useEffect(() => {
    const down = (e: MouseEvent) => {
      const t = e.target as Node;
      if (!box.current?.contains(t) && !anchor.current?.contains(t)) close.current();
    };
    const key = (e: KeyboardEvent) => { if (e.key === "Escape") { e.stopPropagation(); close.current(); } };
    document.addEventListener("mousedown", down);
    document.addEventListener("keydown", key);
    return () => { document.removeEventListener("mousedown", down); document.removeEventListener("keydown", key); };
  }, [anchor]);
  return createPortal(
    <div ref={box} role={role} aria-label={label} className={cx("card card-raised fixed z-[9990] max-h-[calc(100vh-1rem)] max-w-[calc(100vw-1rem)] overflow-y-auto", className)} style={pos ?? { visibility: "hidden" }}>
      {children}
    </div>,
    document.body,
  );
}
