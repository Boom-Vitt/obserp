import { Link, useRouterState } from "@tanstack/react-router";
import { BookOpenCheck } from "lucide-react";
import { canOpenKbManage, useKbManageContext } from "../../lib/kbManage";
import { useI18n } from "../../lib/i18n";

// Shown only to members holding a KB management capability; the route and API check again.
export function KbManageNavLink({ size = 16 }: { size?: number }) {
  const { locale } = useI18n();
  const ctx = useKbManageContext();
  const active = useRouterState({ select: (s) => s.location.pathname === "/kb/manage" });
  if (!canOpenKbManage(ctx.data)) return null;
  return (
    <Link to="/kb/manage" data-sidebar="menu-button" data-testid="nav-kb-manage" className={`cl-nav-link${active ? " is-active" : ""}`}>
      <BookOpenCheck size={size} aria-hidden />
      <span className="cl-nav-text">{locale === "th" ? "จัดการคลังความรู้" : "Knowledge base"}</span>
    </Link>
  );
}
