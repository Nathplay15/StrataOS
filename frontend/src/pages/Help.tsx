import { Fragment, useEffect, useMemo, type ReactNode } from "react";
import { ArrowRight, LifeBuoy } from "lucide-react";
import guideEn from "../../../docs/GUIDE.md?raw";
import guideFr from "../../../docs/GUIDE.fr.md?raw";
import { Card, PageHeader } from "../components/ui";
import { lang, tr } from "../lib/i18n";
import { BRANDS, namesOf } from "../lib/otherNas";
import { useIntent } from "../lib/intent";
import { AppLink } from "../components/AppLink";
import { useQuery } from "@tanstack/react-query";
import { api } from "../lib/api";
import type { Me } from "../lib/types";
import { useUILevel } from "../lib/uilevel";
import { pageOff } from "../desktop/apps";

// The guide exists in English and French.
const guide = lang === "fr" ? guideFr : guideEn;

// Inline Markdown: **bold**, `code`, [text](url).
function inline(text: string): ReactNode[] {
  const out: ReactNode[] = [];
  const re = /(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)]+\))/g;
  let last = 0;
  for (const m of text.matchAll(re)) {
    if (m.index! > last) out.push(text.slice(last, m.index));
    const t = m[0];
    if (t.startsWith("**")) out.push(<b key={out.length}>{t.slice(2, -2)}</b>);
    else if (t.startsWith("`")) out.push(<code key={out.length} className="mono rounded bg-panel-2 px-1 text-[12px]">{t.slice(1, -1)}</code>);
    else {
      const [, label, href] = /\[([^\]]+)\]\(([^)]+)\)/.exec(t)!;
      out.push(<a key={out.length} href={href} target="_blank" rel="noreferrer" className="text-accent hover:underline">{label}</a>);
    }
    last = m.index! + t.length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

/** Anchor of a heading, for the table of contents. */
const slug = (s: string) => "help-" + s.toLowerCase().normalize("NFD").replace(/[\u0300-\u036f]/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");

/** Renders the user guide (headings, paragraphs, lists). */
function Markdown({ src }: { src: string }) {
  const blocks: ReactNode[] = [];
  let list: { ordered: boolean; items: string[] } | null = null;
  const flush = () => {
    if (!list) return;
    const Tag = list.ordered ? "ol" : "ul";
    blocks.push(<Tag key={blocks.length} className={`${list.ordered ? "list-decimal" : "list-disc"} space-y-1 pl-6`}>{list.items.map((it, i) => <li key={i}>{inline(it)}</li>)}</Tag>);
    list = null;
  };
  for (const raw of src.split("\n")) {
    const line = raw.trimEnd();
    const item = /^\s*(-|\d+\.)\s+(.*)$/.exec(line);
    if (item) {
      const ordered = item[1] !== "-";
      if (!list || list.ordered !== ordered) { flush(); list = { ordered, items: [] }; }
      list.items.push(item[2]);
      continue;
    }
    flush();
    if (!line) continue;
    if (line.startsWith("# ")) continue; // the page header shows the title
    if (line.startsWith("![")) continue; // screenshots: shown on GitHub and the website only
    if (line.startsWith("#### ")) blocks.push(<h4 key={blocks.length} className="mt-3 text-[13.5px] font-semibold">{inline(line.slice(5))}</h4>);
    else if (line.startsWith("### ")) blocks.push(<h3 key={blocks.length} id={slug(line.slice(4))} className="mt-4 scroll-mt-4 text-[14.5px] font-semibold">{inline(line.slice(4))}</h3>);
    else if (line.startsWith("## ")) blocks.push(<h2 key={blocks.length} id={slug(line.slice(3))} data-chapter={/^(\d+)\./.exec(line.slice(3))?.[1]} className="mt-6 scroll-mt-4 text-[16px] font-semibold">{inline(line.slice(3))}</h2>);
    else blocks.push(<p key={blocks.length}>{inline(line)}</p>);
  }
  flush();
  return <div className="space-y-3 text-[13.5px] leading-relaxed">{blocks.map((b, i) => <Fragment key={i}>{b}</Fragment>)}</div>;
}

/** "Coming from Synology, QNAP, UGREEN or TerraMaster": the names over
 *  there and the page here, from the table of the global search. */
function OtherNas() {
  // A page of an app not installed or turned off is left out, like in the menus.
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me"), staleTime: 60_000 }).data;
  const ui = useUILevel(me);
  const admin = me?.role === "admin";
  return (
    <Card id="autre-nas" className="mb-5 scroll-mt-4" title={tr("Coming from Synology, QNAP, UGREEN or TerraMaster")}>
      <p className="mb-3 text-muted text-[12.5px]">{tr("The names you know and where the same thing is here. The search (Ctrl K) knows them too.")}</p>
      <div className="grid gap-5 lg:grid-cols-2">
        {BRANDS.map((b) => (
          <div key={b}>
            <h3 className="mb-1.5 text-[13.5px] font-semibold">{b}</h3>
            <table className="w-full text-[12.5px]">
              <thead><tr className="text-left text-muted"><th className="py-1 pr-2 font-medium">{tr("Name on {0}", b)}</th><th className="py-1 pr-2 font-medium">{tr("Here")}</th><th className="py-1 font-medium">{tr("Good to know")}</th></tr></thead>
              <tbody>
                {namesOf(b, tr).filter((n) => !pageOff(ui, n.target, admin)).map((n) => (
                  <tr key={n.name} className="border-t border-line align-top">
                    <td className="py-1.5 pr-2 font-medium">{n.name}</td>
                    <td className="py-1.5 pr-2"><AppLink to={n.target.split("#")[0]} className="inline-flex items-center gap-1 text-accent hover:underline"><ArrowRight size={12} />{n.label}</AppLink></td>
                    <td className="py-1.5 text-muted">{n.note ?? ""}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ))}
      </div>
    </Card>
  );
}

/** Scrolls to an anchor of Help: "autre-nas", or "section-N" (chapter N of the guide). */
function jumpTo(anchor: string) {
  const id = anchor.startsWith("section-") ? document.querySelector<HTMLElement>(`[data-chapter="${anchor.slice(8)}"]`)?.id : anchor;
  const el = id ? document.getElementById(id) : null;
  el?.scrollIntoView({ behavior: "smooth", block: "start" });
  return !!el;
}

export default function Help() {
  // The sections of the guide, in order, so a beginner sees the whole map
  // before scrolling (and jumps straight to the one they need).
  const toc = useMemo(() => guide.split("\n")
    .filter((l) => l.startsWith("## "))
    .map((l) => l.slice(3).trim()), []);
  const jump = (title: string) => document.getElementById(slug(title))?.scrollIntoView({ behavior: "smooth", block: "start" });
  // Opened on a place: /help#autre-nas, or from the search.
  const go = (anchor: string) => { let n = 0; const t = setInterval(() => { if (jumpTo(anchor) || ++n > 20) clearInterval(t); }, 100); };
  useEffect(() => { if (location.hash.length > 1) go(location.hash.slice(1)); }, []);
  useIntent("help", (i) => go(i.anchor));
  return (
    <div>
      <PageHeader title={tr("Help")} subtitle={tr("StrataOS user guide")} icon={<LifeBuoy size={20} />} />
      <Card title={tr("Contents of the guide")} className="mb-5">
        <ol className="grid gap-x-6 gap-y-1.5 sm:grid-cols-2">
          <li><button type="button" onClick={() => jumpTo("autre-nas")} className="text-left text-[13px] text-accent hover:underline">{tr("Coming from Synology, QNAP, UGREEN or TerraMaster")}</button></li>
          {toc.map((title) => (
            <li key={title}><button type="button" onClick={() => jump(title)} className="text-left text-[13px] text-accent hover:underline">{title}</button></li>
          ))}
        </ol>
      </Card>
      <OtherNas />
      <Card><div className="mx-auto max-w-3xl"><Markdown src={guide} /></div></Card>
    </div>
  );
}
