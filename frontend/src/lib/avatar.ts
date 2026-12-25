/** The letter of a person's avatar, the same everywhere (desktop, classic,
 *  phone, Me): the first letter of the full name, else of the user name. */
export function avatarInitial(me: { fullName?: string; username: string }): string {
  const name = (me.fullName ?? "").trim() || me.username;
  return [...name][0]?.toUpperCase() ?? "?";
}
