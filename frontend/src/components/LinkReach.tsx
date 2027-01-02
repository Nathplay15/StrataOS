import { tr } from "../lib/i18n";
import type { Reach } from "../lib/linkBase";
import { Notice } from "./ui";

/** Under a link given to someone: where it opens. Nothing when everywhere. */
export function LinkReach({ reach }: { reach: Reach }) {
  if (reach === "internet") return null;
  return <div className="text-left" data-link-reach="home"><Notice tone="warn">{tr("This link only opens on your home network: the other person's phone must be on your Wi-Fi. To make it work everywhere, an administrator can give the NAS an Internet address in Remote access.")}</Notice></div>;
}
