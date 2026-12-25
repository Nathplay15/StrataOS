import type { Me } from "../lib/types";
import Photos from "./Photos";

/** Family albums: the Photos app opened on its shared albums (the family
 * activity, albums shared with me and by me, comments and likes). */
export default function FamilyAlbums({ me }: { me: Me }) {
  return <Photos me={me} initialSection="shared" />;
}
