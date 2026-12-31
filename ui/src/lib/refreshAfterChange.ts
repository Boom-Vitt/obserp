import type { QueryClient, QueryKey } from "@tanstack/react-query";

/**
 * Refetch the queries under `queryKey` after the server's data changed. invalidateQueries alone joins a
 * request still running for a query with no data yet, so its answer from before the change is kept as fresh.
 */
export async function refreshAfterChange(qc: QueryClient, queryKey: QueryKey): Promise<void> {
  await qc.cancelQueries({ queryKey });
  await qc.invalidateQueries({ queryKey });
}
