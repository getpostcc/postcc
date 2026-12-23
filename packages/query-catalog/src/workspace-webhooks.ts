import type { components } from "@openpost/api-contract";
import { openPostWorkspaceKey } from "./keys";
import { openPostQueryPolicy, queryStaleTime } from "./policies";

/** An address a Workspace sends its post events to. */
export type WorkspaceWebhook = Omit<
  components["schemas"]["WorkspaceWebhookResponse"],
  "event_types"
> & {
  event_types: string[];
};
/** One request sent to a Workspace webhook, or waiting to be. */
export type WorkspaceWebhookDelivery = components["schemas"]["WorkspaceWebhookDeliveryResponse"];
export interface WorkspaceWebhookLibrary {
  webhooks: WorkspaceWebhook[];
  /** The events a webhook can ask for. */
  eventTypes: string[];
  /** How many webhooks the Workspace can keep. */
  limit: number;
}
export interface WorkspaceWebhookQueryAPI {
  listWorkspaceWebhooks(workspaceId: string, signal: AbortSignal): Promise<WorkspaceWebhookLibrary>;
  listWorkspaceWebhookDeliveries(
    workspaceId: string,
    signal: AbortSignal,
  ): Promise<WorkspaceWebhookDelivery[]>;
}

export const workspaceWebhookQueryKeys = {
  list: (workspaceId: string) => openPostWorkspaceKey(workspaceId, "webhooks", "list"),
  deliveries: (workspaceId: string) => openPostWorkspaceKey(workspaceId, "webhooks", "deliveries"),
};

export function workspaceWebhooksQueryOptions(api: WorkspaceWebhookQueryAPI, workspaceId: string) {
  return {
    ...openPostQueryPolicy(queryStaleTime),
    queryKey: workspaceWebhookQueryKeys.list(workspaceId),
    enabled: Boolean(workspaceId),
    queryFn: ({ signal }: { signal: AbortSignal }) =>
      api.listWorkspaceWebhooks(workspaceId, signal),
  };
}

export function workspaceWebhookDeliveriesQueryOptions(
  api: WorkspaceWebhookQueryAPI,
  workspaceId: string,
) {
  return {
    ...openPostQueryPolicy(queryStaleTime),
    queryKey: workspaceWebhookQueryKeys.deliveries(workspaceId),
    enabled: Boolean(workspaceId),
    queryFn: ({ signal }: { signal: AbortSignal }) =>
      api.listWorkspaceWebhookDeliveries(workspaceId, signal),
  };
}
