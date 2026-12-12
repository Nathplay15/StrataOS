// The NAS web interface's shared files may link to its pages with
// react-router's Link (components/AppLink.tsx). The app has no router: it
// provides OpenPath (App.tsx), which opens those pages in a web interface
// window, so this Link is only a plain link should a file render one.
import type { AnchorHTMLAttributes, ReactNode } from "react";

export function Link({ to, children, ...rest }: Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> & { to: string; children?: ReactNode }) {
  return <a href={to} {...rest}>{children}</a>;
}
