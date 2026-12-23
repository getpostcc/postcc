import type { components } from "@openpost/api-contract";
import type { QueryFunctionContext } from "@tanstack/query-core";
import { openPostWorkspaceKey } from "./keys";
import { openPostQueryPolicy } from "./policies";

export type RecommendedTimes = components["schemas"]["RecommendedTimes"];

export interface RecommendedTimesQueryAPI {
  getRecommendedTimes(
    workspaceId: string,
    accountIds: readonly string[],
    signal: AbortSignal,
  ): Promise<RecommendedTimes>;
}

export const recommendedTimesQueryKeys = {
  times: (workspaceId: string, accountIds: readonly string[]) =>
    openPostWorkspaceKey(
      workspaceId,
      "analytics",
      "recommended-times",
      normalizeAccountIds(accountIds),
    ),
};

// The times move on as the hour passes, so a read is reused for five minutes at most.
export function recommendedTimesQueryOptions(
  api: RecommendedTimesQueryAPI,
  workspaceId: string,
  accountIds: readonly string[],
) {
  const normalized = normalizeAccountIds(accountIds);
  const queryKey = recommendedTimesQueryKeys.times(workspaceId, normalized);
  return {
    ...openPostQueryPolicy(5 * 60_000),
    queryKey,
    enabled: Boolean(workspaceId) && normalized.length > 0,
    queryFn: ({ signal }: QueryFunctionContext<typeof queryKey>) =>
      api.getRecommendedTimes(workspaceId, normalized, signal),
  };
}

function normalizeAccountIds(accountIds: readonly string[]): string[] {
  return [...new Set(accountIds)].sort();
}
