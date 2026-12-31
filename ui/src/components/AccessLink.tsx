import { Link, type LinkComponentProps } from "@tanstack/react-router";
import { useAccess } from "./AuthGate";

/** Workspace shortcuts use the same route grants as the sidebar. */
export function AccessLink(props: LinkComponentProps) {
  const access = useAccess();
  return typeof props.to === "string" && access.canPath(props.to) ? <Link {...props} /> : null;
}
