import { useQuery } from "@tanstack/react-query";
import { useAuthSession } from "../../components/AuthGate";
import { fetchWaitingExpenses } from "../../lib/expenseClaim";
import { useI18n } from "../../lib/i18n";
import { costCategoryLabel } from "../../lib/labels";

/** How long ago, in one whole unit: under an hour in minutes, under two days in hours, then days. */
export function waitedFor(since: string, th: boolean, now = Date.now()): string {
  const minutes = Math.max(0, Math.floor((now - Date.parse(since)) / 60_000));
  const [n, unit, one] = minutes < 60 ? [minutes, "นาที", "minute"] : minutes < 2880 ? [Math.floor(minutes / 60), "ชั่วโมง", "hour"] : [Math.floor(minutes / 1440), "วัน", "day"];
  return th ? `${n} ${unit}` : `${n} ${one}${n === 1 ? "" : "s"}`;
}

/** The claims this person may see that wait for a decision: how long and with whom, oldest first. */
export function ExpensesWaiting() {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready, session } = useAuthSession();
  const { data } = useQuery({
    queryKey: ["module", "/api/v2/finance/expenses", "waiting", session?.org_id, session?.user_id, session?.session_id, session?.operating_site],
    queryFn: ({ signal }) => fetchWaitingExpenses(signal), enabled: ready, retry: false, staleTime: 0,
  });
  if (!data?.items.length) return null;
  return (
    <section className="cl-card mt-3" aria-labelledby="expenses-waiting" data-testid="expenses-waiting">
      <h2 id="expenses-waiting" className="m-0 text-base font-bold">{th ? "รออนุมัติ นานที่สุดก่อน" : "Waiting for a decision, longest first"}{" "}
        <span className="cl-badge tabular-nums">{data.items.length}{data.more ? "+" : ""}</span></h2>
      <ul className="m-0 max-h-[50dvh] list-none overflow-y-auto p-0">
        {data.items.map((c) => (
          <li key={c.id} className="border-t border-[var(--border)]">
            <a href={`/expenses/${c.id}`} className="block min-h-11 py-2 [overflow-wrap:anywhere]">
              <strong className="tabular-nums">{th ? `รอ ${waitedFor(c.submitted_at, th)}` : `${waitedFor(c.submitted_at, th)} waiting`}</strong>
              {" · "}{c.approver ? (th ? `อยู่กับ ${c.approver}` : `with ${c.approver}`) : (th ? "ยังไม่มีผู้อนุมัติ" : "no approver")}<br />
              <span className="underline">{c.claim_no}</span> · {c.claimant}{c.category && ` · ${costCategoryLabel(c.category, locale)}`}
            </a>
          </li>
        ))}
      </ul>
    </section>
  );
}
