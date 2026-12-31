import { createContext } from "react";
import { useQuery } from "@tanstack/react-query";
import type { SessionInfo } from "../../components/AuthGate";
import type { WorkItem } from "../../lib/workflow";

export const MY_WORK_KEY = ["workflow", "my-work"];
/** Another person, branch or role never sees this list: every part of the sign-in is in its key. */
export const workScope = (s: SessionInfo) => JSON.stringify([s.org_id, s.user_id, s.session_id, s.operating_site, s.role, s.roles, s.permissions]);

/** One list for the My work page and the number on its menu entry. The fetcher loads on demand: the menu is on every page. */
export const useMyWork = (scope: string, enabled = true) => useQuery({
  queryKey: [...MY_WORK_KEY, scope],
  queryFn: async ({ signal }) => (await import("../../lib/workflow")).fetchMyWork(signal),
  enabled,
  // "always": offline must fail at once, so the list is marked old instead of waiting quietly.
  networkMode: "always", retry: false, staleTime: 0,
  refetchInterval: 5_000, refetchOnWindowFocus: "always", refetchOnReconnect: "always",
});

/** Work this person can take, finish or decide now. A late item shown only for follow-up does not count. */
export const actionable = (i: WorkItem, site?: string | null) =>
  (!site || !i.site_code || i.site_code === site) && (i.can_take || i.can_finish || (i.mine && !!i.link));

// A one-use selection. No case reference, task ID or session details in URLs or navigation history.
export type WorkTarget = Pick<WorkItem, "id" | "attempt">;
export const InboxWork = createContext<(WorkTarget & { scope: string; consume: () => void }) | null>(null);

const rank = (i: WorkItem, lateFirst: boolean, takenHere: boolean) =>
  i.cancelled || i.moved ? -1 : i.undo_until ? 5 : lateFirst && i.late ? 0 : lateFirst && (i.triage || i.problem_reason) ? 1 : i.mine && !takenHere ? 2 : i.mine || i.can_take ? 3 : 4;
const due = (i: WorkItem) => (i.due_at ? Date.parse(i.due_at) : Infinity);
/** Cancelled or passed on work the person has not confirmed, held work, then work to take, then work only to follow; nearest deadline first. A head sees late and stuck work before all that.
 *  What was taken on this visit keeps its place, so Done is on the card just tapped. */
export const inOrder = (items: WorkItem[], lateFirst: boolean, takenHere: ReadonlySet<string>) => [...items].sort((a, b) =>
  rank(a, lateFirst, takenHere.has(a.id)) - rank(b, lateFirst, takenHere.has(b.id)) || (due(a) < due(b) ? -1 : due(a) > due(b) ? 1 : 0));
