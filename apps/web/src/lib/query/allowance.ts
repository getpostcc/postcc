// What the Workspace's plan allows, how much is used, and where the plan
// stands. The server answers from stored state
// (apps/server/internal/api/handlers/workspace_allowance.go).
import { client } from '#lib/api/client.ts';
import type { components } from '#lib/api/types.js';
import { m } from '#lib/paraglide/messages.js';
import { queryGET } from '#lib/query/transport.ts';

export type AllowanceItem = components['schemas']['WorkspaceAllowanceItem'];
export type PlanStanding = components['schemas']['WorkspacePlanStanding'];

export interface WorkspaceAllowance {
	planId: string;
	subscriptionRequired: boolean;
	/** Where the organization stands with its plan. */
	standing: PlanStanding;
	/** Whether posts, replies and messages can go out now. */
	canPublish: boolean;
	/** When the monthly counts start again. */
	renewsAt: string;
	/** Every limit with its usage, in display order. */
	items: AllowanceItem[];
	/** Workspaces the plan includes for the organization, and how many it has. */
	workspaces: components['schemas']['WorkspaceAllowanceCount'];
}

export const workspaceAllowanceKey = (workspaceId: string) =>
	['workspace-allowance', workspaceId] as const;

export function workspaceAllowanceQuery(workspaceId: string, enabled = true) {
	return {
		queryKey: workspaceAllowanceKey(workspaceId),
		enabled: enabled && Boolean(workspaceId),
		staleTime: 30_000,
		queryFn: async ({ signal }: { signal: AbortSignal }): Promise<WorkspaceAllowance> => {
			const { data } = await queryGET({
				signal,
				fallback: m.workspace_load_failed(),
				request: (requestSignal) =>
					client.GET('/workspaces/{id}/allowance', {
						params: { path: { id: workspaceId } },
						signal: requestSignal
					})
			});
			return {
				planId: data.plan_id,
				subscriptionRequired: data.subscription_required,
				standing: data.standing,
				canPublish: data.standing.can_publish,
				renewsAt: data.renews_at,
				items: data.items ?? [],
				workspaces: data.workspaces
			};
		}
	};
}
