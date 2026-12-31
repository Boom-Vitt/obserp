import { useI18n } from "../lib/i18n";
import { expenseStatusLabel } from "../lib/expenseClaim";
import type { MatchingExpense } from "../lib/essExpense";
import { useAccess } from "./AuthGate";

export function ClaimReference({ id, claim_no, link = true }: { id?: unknown; claim_no?: unknown; link?: boolean }) {
  const th = useI18n().locale === "th";
  const access = useAccess();
  const number = typeof claim_no === "string" && claim_no.trim();
  const ref = typeof id === "string" && id.trim();
  const page = ref ? `/expenses/${ref}` : "";
  const opens = link && page && access.canPath(page);
  return <span className="whitespace-normal [overflow-wrap:anywhere]">
    {number && <strong className="select-all">{number}</strong>}
    {!number && ref && !opens && <small>{th ? "รหัสใบเบิก" : "Claim ID"} <span className="select-all">{ref}</span></small>}
    {!number && !ref && "—"}
    {/* canPath accepts only a real claim id here, so a sample row gets no dead link. */}
    {opens && <> <a href={page} className="inline-flex min-h-11 items-center whitespace-nowrap underline">{th ? "เปิดใบเบิก" : "Open claim"}</a></>}
  </span>;
}

/** Compare the employee's own matching bills in place, even without access to the claim detail page. */
export function MatchingClaim({ claim }: { claim: MatchingExpense }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const value = (v?: string | null) => typeof v === "string" && v.trim() || (th ? "ไม่ระบุ" : "Not recorded");
  return <p className="m-0 [overflow-wrap:anywhere]">
    <ClaimReference id={claim.id} claim_no={claim.claim_no} link={false} /> · {expenseStatusLabel(claim.status, locale)}<br />
    {th ? "ผู้ขาย" : "Seller"} {value(claim.vendor)} · {th ? "เลขที่ใบเสร็จ" : "Receipt number"} {value(claim.document_no)}
  </p>;
}
