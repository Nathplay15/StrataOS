import type { Me } from "../lib/types";
import Photos from "./Photos";

/** Family albums: the Photos app opened on its albums (shared albums, the
 * family activity, comments and likes). */
export default function FamilyAlbums({ me }: { me: Me }) {
  return <Photos me={me} initialTab="albums" />;
}
