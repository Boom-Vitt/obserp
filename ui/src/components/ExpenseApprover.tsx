import { useQuery } from "@tanstack/react-query";
import { fetchExpenseApprover } from "../lib/expenseClaim";
import { useI18n } from "../lib/i18n";
import { useAuthSession } from "./AuthGate";

/** Shown before a claim is sent: who will decide it. The server still checks when it is sent, so an unknown answer says nothing. */
export function ExpenseApprover() {
  const th = useI18n().locale === "th";
  const { ready, session } = useAuthSession();
  const { data } = useQuery({
    queryKey: ["expense-approver", session?.org_id, session?.user_id, session?.session_id],
    queryFn: ({ signal }) => fetchExpenseApprover(signal),
    enabled: ready, retry: false, staleTime: 60_000,
  });
  if (!data) return null;
  const ask = data.ask?.join(th ? " หรือ " : " or ");
  return (
    <p className="m-0 [overflow-wrap:anywhere]" role="status" data-testid="expense-approver">
      {!data.assigned && ask ? (th ? `ยังไม่มีผู้อนุมัติของคุณ ให้ ${ask} ตั้งให้ก่อนส่ง` : `No approver is set for you yet. Ask ${ask} to set one before you send.`)
        : !data.assigned ? (th ? "ยังไม่มีผู้อนุมัติของคุณ แจ้งฝ่ายบุคคลก่อนส่ง" : "No approver is set for you yet. Tell HR before you send.")
        : data.name ? (th ? `ผู้ตัดสินใบเบิกนี้คือ ${data.name}` : `${data.name} will decide this claim.`)
        : th ? "หัวหน้าของคุณจะตัดสินใบเบิกนี้" : "Your manager will decide this claim."}
    </p>
  );
}
