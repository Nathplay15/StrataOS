/**
 * The time zones offered in a list, with the current one always among them.
 * Intl.supportedValuesOf("timeZone") leaves out "UTC" (and old names such as
 * "Etc/GMT"): a browser in such a zone would show the first entry of the list
 * (Africa/Abidjan) while another value is sent.
 */
export function timeZoneChoices(zones: readonly string[], current: string): string[] {
  const list = [...zones];
  if (current && !list.includes(current)) list.unshift(current);
  return list.length ? list : ["Europe/Paris"];
}
