import { Sparkles, PlusCircle } from "lucide-react";
import { Link } from "@tanstack/react-router";
import { useI18n } from "../lib/i18n";

export function EmptyActionCard({
  title,
  description,
  actionLabel,
  onAction,
  aiHref = "/ai",
}: {
  title: string;
  description?: string;
  actionLabel?: string;
  onAction?: () => void;
  aiHref?: string;
}) {
  const { locale, t } = useI18n();
  const th = locale === "th";

  return (
    <div className="cl-empty-rich" data-testid="empty-action-card">
      <div className="space-y-1">
        <strong className="text-base">{title}</strong>
        <p className="cl-page-sub">{description ?? t("emptyActionHint")}</p>
      </div>
      <div className="cl-row">
        {actionLabel && onAction ? (
          <button type="button" className="cl-btn cl-btn-primary" onClick={onAction}>
            <PlusCircle size={15} />
            {actionLabel}
          </button>
        ) : null}
        <Link to={aiHref as never} className="cl-btn">
          <Sparkles size={14} />
          {th ? "ปรึกษา AI ในเครื่อง" : "Ask Local AI"}
        </Link>
      </div>
    </div>
  );
}
