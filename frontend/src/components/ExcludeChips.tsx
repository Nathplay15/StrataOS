import { useState } from "react";
import { Plus, RotateCcw, X } from "lucide-react";
import { addExcludes, DEFAULT_EXCLUDES } from "../lib/excludes";
import { tr } from "../lib/i18n";
import { Button, Field, Input } from "./ui";

/** The files a backup leaves out, one chip each, with a field to add more. */
export function ExcludeChips({ value, onChange, hint }: { value: string[]; onChange: (v: string[]) => void; hint?: string }) {
  const [text, setText] = useState("");
  const add = () => { onChange(addExcludes(value, text)); setText(""); };
  const missing = DEFAULT_EXCLUDES.some((e) => !value.includes(e));
  return (
    <div className="space-y-2" data-excludes>
      <Field label={tr("Files left out")} hint={hint}>
        <div className="flex gap-2">
          <Input className="mono" value={text} placeholder="*.iso" onChange={(e) => setText(e.target.value)} onBlur={() => text.trim() && add()} onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); add(); } }} />
          <Button icon={<Plus size={14} />} disabled={!text.trim()} onClick={add}>{tr("Add")}</Button>
        </div>
      </Field>
      {value.length > 0 && (
        <ul className="flex flex-wrap gap-1.5">
          {value.map((x) => (
            <li key={x} className="inline-flex max-w-full items-center gap-1 rounded-full border border-line bg-panel-2 py-0.5 pl-2.5 pr-1 text-[12px]">
              <span className="mono min-w-0 truncate">{x}</span>
              <button type="button" className="rounded-full p-1 text-muted hover:text-danger" aria-label={tr("Stop leaving out {0}", x)} title={tr("Stop leaving out {0}", x)} onClick={() => onChange(value.filter((y) => y !== x))}><X size={12} /></button>
            </li>
          ))}
        </ul>
      )}
      {missing && <Button size="sm" variant="ghost" icon={<RotateCcw size={13} />} onClick={() => onChange(addExcludes(value, DEFAULT_EXCLUDES.join("\n")))}>{tr("Add the usual ones (temporary and system files)")}</Button>}
    </div>
  );
}
