import { useCallback, useSyncExternalStore } from "react";
import { useQuery, useQueryClient, type MutationFilters, type QueryClient } from "@tanstack/react-query";
import { useAuthSession } from "../components/AuthGate";
import { fetchJSON, HttpError, UNAUTHORIZED_EVENT } from "./api";

export type RequestResult = { id: string; status: string; claim_no?: string };
export type MatchingExpense = RequestResult & { vendor?: string | null; document_no?: string | null };
export interface ExpenseSummary {
  requests: (MatchingExpense & { kind: string; date: string; amount_satang?: number })[];
  expense_reviews?: { date: string; amount_satang: number; reviewed: string }[];
  approver?: { assigned: boolean; name: string | null };
}

// Receipt comparisons are component state, outside the statement query cache.
const statementReaders = new WeakMap<QueryClient, Set<() => void>>();
export function onStatementDenied(client: QueryClient, clear: () => void) {
  const readers = statementReaders.get(client) ?? new Set<() => void>();
  statementReaders.set(client, readers);
  readers.add(clear);
  return () => { readers.delete(clear); };
}

export async function fetchStatement<T extends ExpenseSummary = ExpenseSummary>(client: QueryClient, signal: AbortSignal) {
  try {
    return await fetchJSON<T>("/api/v2/erp/ess/me", { signal, cache: "no-store" });
  } catch (error) {
    if (!signal.aborted && error instanceof HttpError && (error.status === 403 || error.status === 401)) {
      // A denied statement invalidates both views and older reads, without clearing pending expense locks.
      const statements = { queryKey: ["ess", "me"] };
      void client.cancelQueries(statements);
      client.setQueriesData(statements, null);
      statementReaders.get(client)?.forEach(clear => clear());
    }
    throw error;
  }
}

const validToken = (value: unknown) => typeof value === "string" && /^[0-9a-f]{64}$/i.test(value);

const active = (r: RequestResult) => ["PENDING", "APPROVED", "PAID"].includes(r.status);

export function expenseMatches(me: ExpenseSummary | undefined, date: string, amount: number | null, includeEditable = false) {
  const matches = (me?.requests ?? []).filter(r =>
    r.kind === "expense" && r.date === date && r.amount_satang === amount &&
    (active(r) || (includeEditable && ["DRAFT", "REJECTED"].includes(r.status))))
    .map(({ id, status, claim_no, vendor, document_no }) => ({ id, status, claim_no, vendor, document_no }));
  const reviews = me?.expense_reviews?.filter(r => r.date === date && r.amount_satang === amount);
  const token = reviews?.length === 1 ? reviews[0].reviewed : undefined;
  // Only submitted, approved and paid rows are part of the server's review token.
  const needsToken = matches.some(active);
  return { matches, needsToken, token: needsToken && validToken(token) ? token : undefined };
}

// An incomplete statement is never evidence that an interrupted submission did not arrive.
export function checkedExpenseReview(me: ExpenseSummary, date: string, amount: number, includeEditable = false) {
  const validBill = (row: { date: string; amount_satang?: number }) =>
    typeof row?.date === "string" && /^\d{4}-\d\d-\d\d$/.test(row.date)
    && new Date(row.date + "T00:00:00Z").toJSON()?.slice(0, 10) === row.date && Number.isSafeInteger(row.amount_satang);
  if (!Array.isArray(me?.requests) || !Array.isArray(me.expense_reviews)
    || me.expense_reviews.some(r => !validBill(r) || !validToken(r.reviewed))
    || me.requests.some(r => !r || !["expense", "leave", "ot"].includes(r.kind) ||
      (r.kind === "expense" && (!validBill(r)
        || !["PENDING", "APPROVED", "PAID", "DRAFT", "REJECTED"].includes(r.status))))) return;
  const { matches, token, needsToken } = expenseMatches(me, date, amount, includeEditable);
  if (matches.some(r => typeof r.id !== "string" || !r.id.trim() ||
    [r.claim_no, r.vendor, r.document_no].some(value => value != null && typeof value !== "string"))) return;
  if (needsToken ? !token : me.expense_reviews.some(r => r.date === date && r.amount_satang === amount)) return;
  return { matches, token };
}

export function retryExpenseConfirmation(th: boolean) {
  return th ? "ตรวจสอบแล้วว่าครั้งแรกไม่ได้บันทึก หรือครั้งนี้เป็นใบเสร็จคนละใบ"
    : "I verified that the first claim was not saved or this is a different receipt.";
}

export function recheckNotice(matched: boolean, th: boolean) {
  if (matched) return th ? "อาจส่งสำเร็จแล้ว หากเป็นใบเดิม ให้แก้ไขจากคำขอของฉัน อย่าสร้างใบเบิกใหม่"
    : "Your request may already be listed. If it is the same bill, correct the original in My requests instead of creating a new claim.";
  return th ? "ยังไม่พบใบเบิกที่รออนุมัติ อนุมัติแล้ว หรือจ่ายแล้ว ตรวจข้อมูลก่อนส่งอีกครั้ง"
    : "No pending, approved or paid match found. Check before sending again.";
}

export function expenseDetails(bill: { vendor: string; document_no: string; category: string } | undefined, reviewed: string) {
  const vendor = bill?.vendor.trim(), document_no = bill?.document_no.trim(), category = bill?.category.trim();
  if (!vendor && !document_no && !category && !reviewed) return {};
  return { expense: { ...(vendor && { vendor }), ...(document_no && { document_no }), ...(category && { category }),
    ...(reviewed && { reviewed }) } };
}

export const refusedForSure = (error: unknown) => error instanceof HttpError && (error.status < 500 ? error.status !== 408 : error.code === "not_saved");

type ExpenseLocks = Record<string, { state: "pending" | "unknown" | "review" }>;
type Finish = (outcome: "sent" | "refused" | "unknown") => void;

// A focus refresh can replace the entire site QueryClient while a POST is in flight.
// Share only a pending marker or a request to compare fresh local rows, never site data.
const tabAttempts = new WeakMap<Window, Map<string, ExpenseLocks[string]>>();
const observers = new Set<(scope: string, origin?: QueryClient) => void>();

/** Across forms and rooms, retain only unresolved dates and amounts in this signed-in workspace. */
export function useExpenseLock(date: string, amount: number | null) {
  const { session } = useAuthSession();
  const client = useQueryClient();
  const key = ["ess", "expense-locks", session?.org_id, session?.user_id, session?.session_id, session?.operating_site];
  const slot = date + "/" + amount;
  const { data } = useQuery<ExpenseLocks>({
    queryKey: key, initialData: {}, enabled: false, gcTime: Infinity,
    queryFn: () => client.getQueryData<ExpenseLocks>(key) ?? {},
  });
  const lock = data[slot];
  const scope = session?.authenticated && session.org_id && session.user_id && session.session_id
    ? JSON.stringify([session.org_id, session.user_id, session.session_id]) : "";
  const tab = typeof window === "undefined" ? undefined : window;
  const sharedKey = scope + "/" + slot;
  const currentAttempt = () => tab && tabAttempts.get(tab)?.get(sharedKey);
  const subscribe = useCallback((notify: () => void) => {
    const observe = (changed: string, origin?: QueryClient) => {
      if (scope !== changed) return;
      if (origin && origin !== client) void client.invalidateQueries({ queryKey: ["ess", "me"] });
      notify();
    };
    observers.add(observe);
    return () => { observers.delete(observe); };
  }, [client, scope]);
  const shared = useSyncExternalStore(subscribe, currentAttempt, () => undefined);
  function publish(next?: ExpenseLocks[string], origin?: QueryClient) {
    if (!scope || !tab) return;
    let attempts = tabAttempts.get(tab);
    if (!attempts) {
      attempts = new Map();
      tabAttempts.set(tab, attempts);
      tab.addEventListener(UNAUTHORIZED_EVENT, () => tabAttempts.delete(tab), { once: true });
    }
    if (next) attempts.set(sharedKey, next);
    else attempts.delete(sharedKey);
    for (const observe of observers) observe(scope, origin);
  }
  function replace(expected?: ExpenseLocks[string], next?: ExpenseLocks[string]) {
    const current = client.getQueryData<ExpenseLocks>(key);
    // A late completion must neither recreate a cleared session nor unlock a newer request.
    if (!current || current[slot] !== expected) return false;
    const updated = { ...current };
    if (next) updated[slot] = next;
    else delete updated[slot];
    client.setQueryData(key, updated);
    return true;
  }
  function reserve(): Finish | undefined {
    if (shared?.state === "pending" || currentAttempt() !== shared) return;
    const pending = { state: "pending" } as const;
    const review = lock?.state === "review" ? lock : undefined;
    if (!replace(review, pending)) return;
    publish(pending);
    return outcome => {
      if (currentAttempt() === pending) publish(outcome === "unknown" ? { state: "review" }
        : outcome === "refused" ? shared : undefined, client);
      const next = outcome === "unknown" ? { state: "unknown" } as const : outcome === "refused" ? review : undefined;
      if (replace(pending, next) && outcome === "sent")
        void client.invalidateQueries({ queryKey: ["ess", "me"] });
    };
  }
  // An empty read may precede a late commit. Require a new-claim acknowledgement even then.
  function finishCheck() {
    const next = { state: "review" } as const;
    if (lock?.state !== "unknown" || currentAttempt() !== shared || shared?.state === "pending" || !replace(lock, next)) return false;
    if (shared) publish(next);
    return true;
  }
  return { pending: lock?.state === "pending" || shared?.state === "pending", unknown: lock?.state === "unknown",
    review: lock?.state === "review" || shared?.state === "review", reserve, finishCheck };
}

export const requestMutation = {
  mutationKey: ["ess", "submit"],
  retry: false,
  gcTime: 0,
  mutationFn: async ({ body, kind, finish }: { key: string; kind: "leave" | "ot" | "expense"; body: string; finish?: Finish }) => {
    try {
      const sent = await fetchJSON<RequestResult & { kind?: string }>("/api/v2/erp/ess/requests", { method: "POST", body });
      if (typeof sent?.id !== "string" || !sent.id.trim() || sent.status !== "PENDING" || ("kind" in sent && sent.kind !== kind)
        || (kind === "expense" && (typeof sent.claim_no !== "string" || !sent.claim_no.trim()))) throw Error("Unconfirmed submission");
      finish?.("sent");
      return sent;
    } catch (error) {
      finish?.(refusedForSure(error) ? "refused" : "unknown");
      throw error;
    }
  },
};
export const requestFilter = (key: string): MutationFilters => ({
  mutationKey: requestMutation.mutationKey,
  predicate: m => (m.state.variables as { key?: string } | undefined)?.key === key,
});
