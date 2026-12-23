// A Workspace's weekly goal, this week's progress and its publishing streak.
// The server counts them from stored posts
// (apps/server/internal/api/handlers/workspace_rhythm.go).
import { schedulingQueryKeys } from '@openpost/query-catalog';
import { client } from '#lib/api/client.ts';
import type { components } from '#lib/api/types.js';
import { apiProblem, UserFacingError } from '#lib/errors.ts';
import { m } from '#lib/paraglide/messages.js';
import { queryClient } from '#lib/query/client.ts';
import { queryGET } from '#lib/query/transport.ts';

export type WorkspaceRhythm = components['schemas']['WorkspaceRhythmResponse'];

/** The longest a streak can wait in a row, in weeks. */
export const MAX_PAUSE_WEEKS = 4;
const workspaceRhythmKey = (workspaceId: string) => ['workspace-rhythm', workspaceId] as const;

export function workspaceRhythmQuery(workspaceId: string) {
	return {
		queryKey: workspaceRhythmKey(workspaceId),
		enabled: Boolean(workspaceId),
		staleTime: 30_000,
		queryFn: async ({ signal }: { signal: AbortSignal }): Promise<WorkspaceRhythm> => {
			const { data } = await queryGET({
				signal,
				fallback: m.workspace_load_failed(),
				request: (requestSignal) =>
					client.GET('/workspaces/{id}/rhythm', {
						params: { path: { id: workspaceId } },
						signal: requestSignal
					})
			});
			return data;
		}
	};
}

/**
 * Saves the weekly goal; zero removes it. A Workspace without posting times
 * gets ones that fit the goal, so its queue has somewhere to put posts.
 */
export async function saveWeeklyGoal(workspaceId: string, posts: number): Promise<void> {
	const result = await client.PUT('/workspaces/{id}/weekly-goal', {
		params: { path: { id: workspaceId } },
		body: { posts, plan_times: posts > 0 }
	});
	if (result.error || !result.data) throw apiProblem(result);
	queryClient.setQueryData(workspaceRhythmKey(workspaceId), result.data);
	if (posts > 0) {
		void queryClient.invalidateQueries({
			queryKey: schedulingQueryKeys.postingSchedules(workspaceId)
		});
	}
}

/** Makes the streak wait for the given weeks from this one; zero resumes it. */
export async function saveStreakPause(workspaceId: string, weeks: number): Promise<void> {
	const result = await client.PUT('/workspaces/{id}/streak-pause', {
		params: { path: { id: workspaceId } },
		body: { weeks }
	});
	if (result.response.status === 409) throw new UserFacingError(m.home_streak_pause_too_long());
	if (result.error || !result.data) throw apiProblem(result);
	queryClient.setQueryData(workspaceRhythmKey(workspaceId), result.data);
}
