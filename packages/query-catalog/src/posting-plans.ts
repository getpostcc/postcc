import type { components } from "@openpost/api-contract";
import type { QueryFunctionContext } from "@tanstack/query-core";
import { openPostWorkspaceKey } from "./keys";
import { openPostQueryPolicy, queryStaleTime } from "./policies";

export type PostingPlans = components["schemas"]["PostingPlansOutputBody"];
export type PostingPlan = components["schemas"]["Plan"];
export type PostingPlanTime = components["schemas"]["Time"];
export type PostingPlanPlacement = components["schemas"]["PlacePostingPlanOutputBody"];

export interface PostingPlanPlacementInput {
  readonly planId: string;
  readonly accountIds: readonly string[];
  readonly excludePostId?: string;
}

// Kept apart from SchedulingQueryAPI so clients that do not show plans need
// not implement it.
export interface PostingPlanQueryAPI {
  listPostingPlans(workspaceId: string, signal: AbortSignal): Promise<PostingPlans>;
  placeInPostingPlan(
    workspaceId: string,
    input: NormalizedPostingPlanPlacementInput,
    signal: AbortSignal,
  ): Promise<PostingPlanPlacement>;
}

// Plans live under the posting-schedules key, so a schedule change refreshes them.
export const postingPlanQueryKeys = {
  all: (workspaceId: string) => openPostWorkspaceKey(workspaceId, "posting-schedules", "plans"),
  list: (workspaceId: string) =>
    openPostWorkspaceKey(workspaceId, "posting-schedules", "plans", "list"),
  placements: (workspaceId: string) =>
    openPostWorkspaceKey(workspaceId, "posting-schedules", "plans", "placement"),
  placement: (workspaceId: string, input: PostingPlanPlacementInput) =>
    openPostWorkspaceKey(
      workspaceId,
      "posting-schedules",
      "plans",
      "placement",
      normalizePostingPlanPlacementInput(input),
    ),
};

export function postingPlansQueryOptions(
  api: Pick<PostingPlanQueryAPI, "listPostingPlans">,
  workspaceId: string,
) {
  const queryKey = postingPlanQueryKeys.list(workspaceId);
  return {
    ...openPostQueryPolicy(queryStaleTime),
    queryKey,
    enabled: Boolean(workspaceId),
    queryFn: ({ signal }: QueryFunctionContext<typeof queryKey>) =>
      api.listPostingPlans(workspaceId, signal),
  };
}

// The next free time depends on every scheduled post, so it is never reused stale.
export function postingPlanPlacementQueryOptions(
  api: Pick<PostingPlanQueryAPI, "placeInPostingPlan">,
  workspaceId: string,
  input: PostingPlanPlacementInput,
) {
  const normalized = normalizePostingPlanPlacementInput(input);
  const queryKey = postingPlanQueryKeys.placement(workspaceId, normalized);
  return {
    ...openPostQueryPolicy(0),
    queryKey,
    enabled: Boolean(workspaceId && normalized.planId && normalized.accountIds.length > 0),
    queryFn: ({ signal }: QueryFunctionContext<typeof queryKey>) =>
      api.placeInPostingPlan(workspaceId, normalized, signal),
  };
}

export type NormalizedPostingPlanPlacementInput = ReturnType<
  typeof normalizePostingPlanPlacementInput
>;

export function normalizePostingPlanPlacementInput(input: PostingPlanPlacementInput) {
  return {
    planId: input.planId,
    accountIds: [...new Set(input.accountIds)].sort(),
    excludePostId: input.excludePostId ?? "",
  } as const;
}
