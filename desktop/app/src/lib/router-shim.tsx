// The NAS web interface's shared files may link to its pages with
// react-router's Link (components/AppLink.tsx) or open them from code with
// useNavigate (useOpenPage). The app has no router: it provides OpenPath
// (App.tsx), which opens those pages in a web interface window, so this Link
// is only a plain link should a file render one, and navigate hands the path
// to OpenPath the same way.
import { useContext, type AnchorHTMLAttributes, type ReactNode } from "react";
import { OpenPath } from "@nas/desktop/context";

export function Link({ to, children, ...rest }: Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> & { to: string; children?: ReactNode }) {
  return <a href={to} {...rest}>{children}</a>;
}

export function useNavigate() {
  const openPath = useContext(OpenPath);
  return (to: string) => { openPath?.(to); };
}
