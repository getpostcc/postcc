// What the Workspace's plan allows and how much is used. The server answers
// from stored state (apps/server/internal/api/handlers/workspace_allowance.go).
import { client } from '#lib/api/client.ts';
import { planName } from '#lib/instance-user-plan.ts';
import type { components } from '#lib/api/types.js';
import { m } from '#lib/paraglide/messages.js';
import { queryGET } from '#lib/query/transport.ts';

export type AllowanceItem = components['schemas']['WorkspaceAllowanceItem'];

export interface WorkspaceAllowance {
	planId: string;
	subscriptionRequired: boolean;
	/** When the monthly counts start again. */
	renewsAt: string;
	/** Whole posts that can go out in a month. */
	posts: AllowanceItem | undefined;
	/** Every limit with its usage, in display order. */
	items: AllowanceItem[];
	/** Workspaces the plan includes for the organization, and how many it has. */
	workspaces: components['schemas']['WorkspaceAllowanceCount'];
	/** Days a video's file is kept after its post went out; zero when kept for good. */
	publishedVideoDays: number;
	/** The sign-up trial raising the free plan's limits now, if one is running. */
	trial?: { planName: string; endsAt: string };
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
				renewsAt: data.renews_at,
				posts: (data.items ?? []).find((item) => item.key === 'publications_monthly'),
				items: data.items ?? [],
				workspaces: data.workspaces,
				publishedVideoDays: data.published_video_days,
				trial: data.trial
					? {
							planName: planName(data.trial.plan_id),
							endsAt: data.trial.ends_at
						}
					: undefined
			};
		}
	};
}
