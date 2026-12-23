import type { components } from "@openpost/api-contract";
import { openPostWorkspaceKey } from "./keys";
import { openPostQueryPolicy, queryStaleTime } from "./policies";

/** An answer a Workspace gives often, kept to put into a reply box. */
export type SavedReply = components["schemas"]["SavedReplyResponse"];
export interface SavedReplyQueryAPI {
  listSavedReplies(workspaceId: string, signal: AbortSignal): Promise<SavedReply[]>;
}
export const savedReplyQueryKey = (workspaceId: string) =>
  openPostWorkspaceKey(workspaceId, "saved-replies");

export function savedRepliesQueryOptions(api: SavedReplyQueryAPI, workspaceId: string) {
  return {
    ...openPostQueryPolicy(queryStaleTime),
    queryKey: savedReplyQueryKey(workspaceId),
    enabled: Boolean(workspaceId),
    queryFn: ({ signal }: { signal: AbortSignal }) => api.listSavedReplies(workspaceId, signal),
  };
}
