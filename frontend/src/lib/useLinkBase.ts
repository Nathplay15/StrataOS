import { useQuery } from "@tanstack/react-query";
import { api } from "./api";
import { linkBase, type LinkBase, type LinkInfo } from "./linkBase";

/** The base of the links given to others, for this NAS. */
export function useLinkBase(page = false): LinkBase {
  const q = useQuery({ queryKey: ["connect"], queryFn: () => api.get<LinkInfo>("/api/connect"), staleTime: 60_000 });
  return linkBase(location.origin, q.data, page);
}
