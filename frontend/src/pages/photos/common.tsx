import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, ChevronLeft, ChevronRight, Download, Expand, Heart, Play, SquareCheck, Upload, X } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { bytes, cx, dateTime } from "../../lib/format";
import { locale, tr, trn } from "../../lib/i18n";
import type { Share } from "../../lib/types";
import { CastButton } from "../../components/Cast";
import { Button, Checkbox, ErrorBox, Field, Input, MenuItem, Modal, Notice, Select } from "../../components/ui";
import { HeartButton, useFavorites } from "../../components/Favorites";
import { ContextMenu, MenuSeparator, menuPoint } from "../../desktop/ContextMenu";
import { ViewerSocial, roleOf, type Album } from "./Family";
import { monthMarks, ZOOM_SIZES, type DayGroup, type Item } from "./layout";

// Pieces shared by the sections of Photos: the viewer, the day grid with its
// scrubber, the import and album dialogs.

export type { Item };
export type ImportFolder = { path: string; name: string };
export type Page = { installed: boolean; total: number; items: Item[]; running: boolean; updated: string; folders?: string[]; preparing?: boolean; importTo?: ImportFolder[] };

export const PAGE = 300;
export const viewable = (p: string) => /\.(jpe?g|png|gif|webp)$/i.test(p);
export const playable = (p: string) => /\.(mp4|webm|m4v)$/i.test(p);
export const thumb = (p: string, size = "s") => `/api/photos/thumb${q({ path: p, size })}`;
export const original = (p: string, inline = true) => `/api/files/download${q({ path: p, inline: inline ? 1 : undefined })}`;

/** Day headers: "Sat, 12 Mar 2023". */
export const dayLabel = (d: Date) => new Intl.DateTimeFormat(locale, { weekday: "short", day: "numeric", month: "short", year: "numeric" }).format(d);

/** Downloads the originals, one after the other (the browser may ask once). */
export function downloadAll(paths: string[]) {
  paths.slice(0, 50).forEach((p, i) => setTimeout(() => {
    const a = document.createElement("a");
    a.href = original(p, false);
    a.download = "";
    document.body.appendChild(a);
    a.click();
    a.remove();
  }, i * 400));
}

/** Height of the phone tab bar of the classic interface, when it covers the
 *  bottom of the page (0 in a desktop window or on a large screen): the
 *  bars of Photos float just above it. */
export function useShellInset() {
  const [h, setH] = useState(0);
  useEffect(() => {
    const measure = () => {
      const el = document.querySelector<HTMLElement>(".shell-tabbar");
      if (!el || getComputedStyle(el).display === "none") return setH(0);
      setH(Math.max(0, Math.round(window.innerHeight - el.getBoundingClientRect().top)));
    };
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, []);
  return h;
}

export function Viewer({ items, index, onIndex, onClose, album }: { items: Item[]; index: number; onIndex: (i: number) => void; onClose: () => void; album?: string }) {
  const it = items[index];
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
      if (e.key === "ArrowRight" && index < items.length - 1) onIndex(index + 1);
      if (e.key === "ArrowLeft" && index > 0) onIndex(index - 1);
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, [index, items.length, onClose, onIndex]);
  const fav = useFavorites();
  if (!it) return null;
  const name = it.path.split("/").pop();
  return createPortal(
    <div className="fixed inset-0 z-[9600] flex flex-col bg-black/95 text-white" role="dialog" aria-modal="true" aria-label={name}>
      <div className="flex items-center gap-3 px-4 py-3 text-[13px]">
        <div className="min-w-0 flex-1"><div className="truncate font-medium">{name}</div><div className="text-white/60">{dateTime(it.date * 1000)} · {bytes(it.size)}</div></div>
        {album && <ViewerSocial album={album} photo={it.path} />}
        <HeartButton dark on={fav.set.has(it.path)} disabled={!fav.loaded} onClick={() => fav.toggle([it.path], !fav.set.has(it.path))} />
        <CastButton path={it.path} name={name ?? ""} dark />
        <a href={original(it.path, false)} className="rounded-lg p-2 hover:bg-white/10" title={tr("Download")}><Download size={18} /></a>
        <button className="rounded-lg p-2 hover:bg-white/10" onClick={onClose} title={tr("Close")}><X size={20} /></button>
      </div>
      <div className="relative flex min-h-0 flex-1 items-center justify-center px-14 pb-6">
        {it.video ? (
          playable(it.path) ? <video key={it.path} src={original(it.path)} controls autoPlay className="max-h-full max-w-full" /> : <div className="text-center"><img src={thumb(it.path, "l")} alt="" className="max-h-[70vh]" /><div className="mt-3 text-white/70 text-[13px]">{tr("Video format not playable in the browser: download it.")}</div></div>
        ) : (
          <img key={it.path} src={viewable(it.path) ? original(it.path) : thumb(it.path, "l")} alt="" className="max-h-full max-w-full object-contain" />
        )}
        {index > 0 && <button className="absolute left-2 rounded-full bg-white/10 p-2 hover:bg-white/20" onClick={() => onIndex(index - 1)} title={tr("Previous")}><ChevronLeft size={26} /></button>}
        {index < items.length - 1 && <button className="absolute right-2 rounded-full bg-white/10 p-2 hover:bg-white/20" onClick={() => onIndex(index + 1)} title={tr("Next")}><ChevronRight size={26} /></button>}
      </div>
    </div>,
    document.body,
  );
}

/** The day-grouped grid. Hovering a thumbnail shows its check box; once
 *  something is selected (or "Select" was pressed), a click selects instead
 *  of opening. */
export function Grid({ groups, size, selected, selecting, onSelect, onOpen }: {
  groups: DayGroup[]; size: number; selected: string[]; selecting: boolean;
  onSelect?: (paths: string[], on: boolean) => void; onOpen: (i: number) => void;
}) {
  const sel = new Set(selected);
  const fav = useFavorites();
  // The right-click menu of a thumbnail (Shift+F10 or the menu key too).
  const [menu, setMenu] = useState<{ x: number; y: number; index: number; item: Item } | null>(null);
  // At least three columns, even on a phone.
  const style = { gridTemplateColumns: `repeat(auto-fill, minmax(min(${size}px, calc((100% - 8px) / 3)), 1fr))` } as CSSProperties;
  return (
    <div className="space-y-5">
      {groups.map((g) => {
        const all = g.items.every((i) => sel.has(i.path));
        return (
          <section key={g.key + g.start} data-day={g.key} className="group/day scroll-mt-14">
            <h3 className="sticky top-0 z-10 -mx-1 mb-1.5 flex items-center gap-2 bg-bg/90 px-1 py-1.5 text-[13.5px] font-semibold backdrop-blur">
              {onSelect && (
                <button type="button" onClick={() => onSelect(g.items.map((i) => i.path), !all)} aria-pressed={all} title={all ? tr("Clear selection") : tr("Select all")}
                  className={cx("flex h-[18px] w-[18px] items-center justify-center rounded-full border-2 transition", all ? "border-accent bg-accent text-white" : "border-muted/60 text-transparent", !selecting && "opacity-0 group-hover/day:opacity-100 focus-visible:opacity-100")}>
                  <Check size={11} strokeWidth={3} />
                </button>
              )}
              <span className="first-letter:uppercase">{g.label}</span>
              <span className="font-normal text-muted text-[12px]">{g.items.length}</span>
            </h3>
            <div className="grid gap-1" style={style}>
              {g.items.map((it, k) => {
                const on = sel.has(it.path);
                const isFav = fav.set.has(it.path);
                return (
                  <div key={it.path} className={cx("group relative aspect-square overflow-hidden rounded-md bg-panel-2", on && "ring-3 ring-accent")} data-photo={it.path}
                    onContextMenu={(e) => { e.preventDefault(); setMenu({ ...menuPoint(e), index: g.start + k, item: it }); }}>
                    <button type="button" className="block h-full w-full" onClick={() => (selecting && onSelect ? onSelect([it.path], !on) : onOpen(g.start + k))} aria-label={it.path.split("/").pop()}>
                      <img src={thumb(it.path, size > 180 ? "l" : "s")} alt="" loading="lazy" className={cx("h-full w-full object-cover transition", on ? "scale-90 rounded" : "group-hover:scale-105")} />
                    </button>
                    {it.video && <span className="pointer-events-none absolute right-1.5 bottom-1.5 rounded-full bg-black/60 p-1 text-white"><Play size={12} /></span>}
                    {fav.loaded && !selecting && (
                      <button type="button" onClick={() => fav.toggle([it.path], !isFav)} aria-pressed={isFav} aria-label={isFav ? tr("Remove from favourites") : tr("Add to favourites")} title={isFav ? tr("Remove from favourites") : tr("Add to favourites")} data-fav={isFav ? "on" : "off"}
                        className={cx("absolute top-1 right-1 rounded-full p-1 text-white drop-shadow transition", isFav ? "" : "opacity-0 group-hover:opacity-100 focus-visible:opacity-100")}>
                        <Heart size={16} fill={isFav ? "currentColor" : "rgba(0,0,0,0.25)"} />
                      </button>
                    )}
                    {selecting && isFav && <span className="pointer-events-none absolute top-1.5 right-1.5 text-white drop-shadow" aria-label={tr("Favourite")}><Heart size={14} fill="currentColor" /></span>}
                    {onSelect && (
                      <button type="button" onClick={() => onSelect([it.path], !on)} aria-pressed={on} aria-label={tr("Select")}
                        className={cx("absolute top-1.5 left-1.5 flex h-5 w-5 items-center justify-center rounded-full border-2 transition", on ? "border-accent bg-accent text-white" : "border-white/90 bg-black/30 text-transparent", !selecting && !on && "opacity-0 group-hover:opacity-100 focus-visible:opacity-100")}>
                        <Check size={12} strokeWidth={3} />
                      </button>
                    )}
                  </div>
                );
              })}
            </div>
          </section>
        );
      })}
      {menu && (
        <ContextMenu x={menu.x} y={menu.y} label={menu.item.path.split("/").pop() ?? ""} onClose={() => setMenu(null)}>
          <MenuItem icon={<Expand size={15} />} onClick={() => { setMenu(null); onOpen(menu.index); }}>{tr("Open")}</MenuItem>
          {fav.set.has(menu.item.path)
            ? <MenuItem icon={<Heart size={15} fill="currentColor" />} onClick={() => { setMenu(null); fav.toggle([menu.item.path], false); }}>{tr("Remove from favourites")}</MenuItem>
            : <MenuItem icon={<Heart size={15} />} onClick={() => { setMenu(null); fav.toggle([menu.item.path], true); }}>{tr("Add to favourites")}</MenuItem>}
          {onSelect && <MenuItem icon={<SquareCheck size={15} />} onClick={() => { setMenu(null); onSelect([menu.item.path], !sel.has(menu.item.path)); }}>{sel.has(menu.item.path) ? tr("Clear selection") : tr("Select")}</MenuItem>}
          <MenuSeparator />
          <MenuItem icon={<Download size={15} />} onClick={() => { setMenu(null); downloadAll([menu.item.path]); }}>{tr("Download")}</MenuItem>
        </ContextMenu>
      )}
    </div>
  );
}

/** The heart of the selection bar: adds the selection to the favourites,
 *  or removes it when every selected item is already one. */
export function FavSelectionButton({ paths }: { paths: string[] }) {
  const fav = useFavorites();
  const add = paths.some((p) => !fav.set.has(p));
  const label = add ? tr("Add to favourites") : tr("Remove from favourites");
  return <Button size="sm" icon={<Heart size={14} fill={add ? "none" : "currentColor"} />} disabled={!paths.length || !fav.loaded} loading={fav.pending} onClick={() => fav.toggle(paths, add)} title={label} aria-label={label} data-fav-selection={add ? "add" : "remove"}><span className="hidden @xl:inline">{add ? tr("Favourite") : tr("Remove from favourites")}</span></Button>;
}

/** The year/month scrubber on the right edge of the timeline. */
export function Scrubber({ groups, onJump, more, onMore }: { groups: DayGroup[]; onJump: (key: string) => void; more?: boolean; onMore?: () => void }) {
  const marks = monthMarks(groups);
  if (marks.length === 0 || (marks.length === 1 && marks[0].months.length < 2 && !more)) return null;
  const month = new Intl.DateTimeFormat(locale, { month: "short" });
  return (
    <nav aria-label={tr("Jump to a date")} className="photos-scrubber sticky top-2 hidden max-h-[calc(100vh-140px)] w-14 shrink-0 self-start overflow-y-auto text-right text-[11.5px] @3xl:block">
      {marks.map((y) => (
        <div key={y.year} className="mb-1.5">
          <button type="button" className="w-full rounded px-1.5 py-0.5 font-semibold hover:bg-field hover:text-accent" onClick={() => onJump(y.months[0].key)}>{y.year}</button>
          {y.months.map((m) => (
            <button type="button" key={m.key} className="block w-full rounded px-1.5 py-px text-muted hover:bg-field hover:text-accent" onClick={() => onJump(m.key)}>
              {month.format(new Date(y.year, m.month - 1, 1))}
            </button>
          ))}
        </div>
      ))}
      {more && onMore && <button type="button" className="w-full rounded px-1.5 py-0.5 text-muted hover:bg-field hover:text-accent" onClick={onMore} title={tr("Load older photos")}>…</button>}
    </nav>
  );
}

/** The bar that floats at the bottom while photos are selected. */
export function SelectionBar({ count, bottom, onAll, onClear, children }: { count: number; bottom: number; onAll?: () => void; onClear: () => void; children?: ReactNode }) {
  return (
    <div className="photos-selbar pointer-events-none sticky z-30 mt-4 flex justify-center" style={{ bottom: bottom + 12 }}>
      <div className="card-raised pointer-events-auto flex max-w-full flex-wrap items-center gap-1.5 rounded-[var(--radius-card)] border border-line bg-panel px-3 py-2 text-[13px] shadow-[var(--shadow-raised)]" role="toolbar" aria-label={tr("Selected photos")}>
        <span className="px-1 font-medium" aria-live="polite">{tr("{0} selected", count)}</span>
        {onAll && <Button size="sm" variant="ghost" onClick={onAll}>{tr("Select all")}</Button>}
        {children}
        <Button size="sm" variant="ghost" icon={<X size={14} />} onClick={onClear} title={tr("Cancel")} aria-label={tr("Cancel")} />
      </div>
    </div>
  );
}

/** The zoom slider of the top bar. */
export function ZoomSlider({ value, onChange }: { value: number; onChange: (v: number) => void }) {
  return (
    <input type="range" min={0} max={ZOOM_SIZES.length - 1} step={1} value={value} onChange={(e) => onChange(Number(e.target.value))}
      aria-label={tr("Thumbnail size")} title={tr("Thumbnail size")} className="w-24 accent-[var(--accent)]" />
  );
}

/** The photo folders (administrators): the shared folders shown in Photos. */
export function FoldersPicker({ current, onDone }: { current: string[]; onDone?: () => void }) {
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares") });
  const [sel, setSel] = useState<string[]>(current);
  const save = useAction(() => api.put("/api/photos/settings", { folders: sel }), { success: tr("Saved"), onDone });
  const changed = sel.length !== current.length || sel.some((f) => !current.includes(f));
  return (
    <div className="space-y-3">
      <p className="text-muted text-[13px]">{tr("Photos and videos in these shared folders appear in Photos. Each user only sees those from shares they can access.")}</p>
      {shares.data?.map((s) => <Checkbox key={s.name} checked={sel.includes(s.path)} onChange={(v) => setSel(v ? [...sel, s.path] : sel.filter((x) => x !== s.path))} label={<span title={s.path}>{s.name}</span>} />)}
      {/* Folders chosen earlier that are not a whole shared folder: kept, shown by their path. */}
      {shares.data && current.filter((f) => !shares.data.some((s) => s.path === f)).map((f) => <Checkbox key={f} checked={sel.includes(f)} onChange={(v) => setSel(v ? [...sel, f] : sel.filter((x) => x !== f))} label={<span className="mono text-[12px]">{f}</span>} />)}
      <ErrorBox error={save.error ?? shares.error} />
      <div className="flex justify-end"><Button variant="primary" disabled={!changed} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save and index")}</Button></div>
    </div>
  );
}

// "Import photos": pick photos and videos on this computer or phone, send
// them into a photo folder. A file already there is skipped, another file
// with the same name is renamed (never overwritten); the photos appear in
// the timeline a little later (the server indexes after the upload).
export function ImportPhotos({ folders, onClose, onTakeout }: { folders: ImportFolder[]; onClose: () => void; onTakeout?: (dest: string) => void }) {
  const qc = useQueryClient();
  const [target, setTarget] = useState(folders[0]?.path ?? "");
  const [pct, setPct] = useState<number | null>(null);
  const [done, setDone] = useState<{ sent: number; skipped: number } | null>(null);
  const [err, setErr] = useState<unknown>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const send = (files: File[]) => {
    const todo = files.filter((f) => /\.(jpe?g|png|gif|webp|heic|heif|tiff?|avif|mp4|mov|m4v|mkv|webm|3gp|avi)$/i.test(f.name));
    if (!todo.length) { setErr(new Error(tr("None of these files is a photo or a video."))); return; }
    setErr(null);
    setPct(0);
    const fd = new FormData();
    for (const f of todo) fd.append("file", f, f.name);
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `/api/files/upload${q({ path: target, keep: 1 })}`);
    xhr.setRequestHeader("X-Strata", "1");
    xhr.upload.onprogress = (e) => e.lengthComputable && setPct(Math.round((e.loaded / e.total) * 100));
    xhr.onload = () => {
      setPct(null);
      if (xhr.status >= 300) { setErr(new Error(JSON.parse(xhr.responseText || "{}").error ?? tr("The upload failed."))); return; }
      const r = JSON.parse(xhr.responseText || "{}") as { uploaded?: number; skipped?: number };
      setDone({ sent: r.uploaded ?? 0, skipped: r.skipped ?? 0 });
      qc.invalidateQueries({ queryKey: ["files"] });
      setTimeout(() => qc.invalidateQueries({ queryKey: ["photos"] }), 30000);
    };
    xhr.onerror = () => { setPct(null); setErr(new Error(tr("The connection to the NAS was lost during the upload."))); };
    xhr.send(fd);
  };
  return (
    <Modal open onClose={onClose} title={tr("Import photos")} footer={<Button onClick={onClose}>{done ? tr("Close") : tr("Cancel")}</Button>}>
      <div className="space-y-4">
        <input ref={fileRef} type="file" accept="image/*,video/*" multiple className="hidden" onChange={(e) => { const f = Array.from(e.target.files ?? []); e.target.value = ""; send(f); }} />
        {folders.length > 1 && (
          <Field label={tr("Into the folder")}>
            <Select value={target} onChange={(e) => setTarget(e.target.value)} disabled={pct !== null}>
              {folders.map((f) => <option key={f.path} value={f.path}>{f.name}</option>)}
            </Select>
          </Field>
        )}
        {folders.length === 1 && <p className="text-[13px]">{tr("The photos go into the folder {0}.", folders[0].name)}</p>}
        <p className="text-[12.5px] text-muted">{tr("Photos already on the NAS are skipped; nothing is overwritten.")}</p>
        {pct !== null ? <div className="text-[13px]">{tr("Sending… {0}%", pct)}</div> : (
          <Button variant="primary" icon={<Upload size={15} />} onClick={() => fileRef.current?.click()}>{done ? tr("Import more photos") : tr("Choose photos…")}</Button>
        )}
        {onTakeout && pct === null && (
          <div className="rounded-xl border border-line p-3 text-[12.5px]">
            <div className="font-medium">{tr("Coming from Google Photos?")}</div>
            <p className="text-muted">{tr("Bring your whole library with its dates from a Google Takeout archive.")}</p>
            <Button className="mt-2" size="sm" onClick={() => onTakeout(target)}>{tr("Import from Google Photos")}</Button>
          </div>
        )}
        {done && <Notice tone="info">{trn(done.sent, "{0} new photo or video sent", "{0} new photos and videos sent")}{done.skipped ? ` · ${trn(done.skipped, "{0} was already there", "{0} were already there")}` : ""}. {tr("They appear in the timeline in a minute or so.")}</Notice>}
        <ErrorBox error={err} />
      </div>
    </Modal>
  );
}

export function AddToAlbum({ items, onClose }: { items: string[]; onClose: () => void }) {
  const albums = useQuery({ queryKey: ["albums"], queryFn: () => api.get<Album[]>("/api/photos/albums") });
  const [target, setTarget] = useState<string>("new");
  const [name, setName] = useState("");
  const save = useAction(() => (target === "new" ? api.post("/api/photos/albums", { name, items }) : api.put(`/api/photos/albums/${target}`, { add: items })), { success: trn(items.length, "{0} photo added to the album", "{0} photos added to the album"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Add to album")} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={save.isPending} disabled={target === "new" && !name.trim()} onClick={() => save.mutate()}>{tr("Add")}</Button></>}>
      <div className="space-y-2">
        {albums.data?.filter((a) => roleOf(a) !== "view").map((a) => (
          <label key={a.id} className="flex cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 hover:bg-panel-2">
            <input type="radio" checked={target === a.id} onChange={() => setTarget(a.id)} />
            <span className="flex-1">{a.name}{a.from && <span className="ml-1.5 text-muted text-[12px]">· {tr("Shared by {0}", a.from)}</span>}</span><span className="text-muted text-[12px]">{a.count}</span>
          </label>
        ))}
        <label className="flex cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 hover:bg-panel-2">
          <input type="radio" checked={target === "new"} onChange={() => setTarget("new")} />
          <span>{tr("New album")}</span>
        </label>
        {target === "new" && <Input autoFocus placeholder={tr("Album name")} value={name} onChange={(e) => setName(e.target.value)} />}
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}
