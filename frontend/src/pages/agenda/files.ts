import { tr } from "../../lib/i18n";

/** The text of a chosen file (.ics, .vcf), within the API's 4 MB. */
export async function readFileText(f: File): Promise<string> {
  if (f.size > 3.5 * 1024 * 1024) throw new Error(tr("This file is too large (3.5 MB at most). Split it, or sync it from the phone instead."));
  return f.text();
}
