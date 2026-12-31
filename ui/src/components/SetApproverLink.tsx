import { useI18n } from "../lib/i18n";
import { AccessLink } from "./AccessLink";

/** After "no approver is set": the way to set one, for a person who may open the HR page. */
export function SetApproverLink({ error }: { error: unknown }) {
  const th = useI18n().locale === "th";
  const code = (error as { code?: unknown } | null)?.code;
  return code === "no_manager" || code === "approver_not_assigned"
    ? <AccessLink to="/hr" hash="approvers" className="cl-btn">{th ? "ตั้งผู้อนุมัติ" : "Set approvers"}</AccessLink> : null;
}
