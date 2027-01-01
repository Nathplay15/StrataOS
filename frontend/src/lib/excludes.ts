// What a new backup leaves out: the leftovers computers put in every folder
// and temporary files. Only the starting value of new tasks, shown and
// editable; tasks that exist keep their own list.
export const DEFAULT_EXCLUDES = ["Thumbs.db", ".DS_Store", "*.tmp", "~$*"];

/** The names typed in the field (several at once, one per line or separated
 *  by commas) added to the list, without duplicates or empty ones. */
export function addExcludes(list: string[], typed: string): string[] {
  const out = [...list];
  // A comma inside braces belongs to the pattern: {a,b}.
  for (const x of typed.split(typed.includes("{") ? /\n/ : /[\n,]/)) {
    const v = x.trim();
    if (v && !out.includes(v)) out.push(v);
  }
  return out;
}
