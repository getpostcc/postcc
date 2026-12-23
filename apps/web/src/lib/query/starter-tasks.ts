// The organization's first-week tasks. The server reads from stored state
// which are finished and, on the free plan, pays their rewards
// (apps/server/internal/api/handlers/workspace_starter_tasks.go).
import { client } from '#lib/api/client.ts';
import type { components } from '#lib/api/types.js';
import { apiProblem } from '#lib/errors.ts';
import { m } from '#lib/paraglide/messages.js';
import { workspaceAllowanceKey } from '#lib/query/allowance.ts';
import { queryClient } from '#lib/query/client.ts';
import { queryGET } from '#lib/query/transport.ts';

export type StarterTasks = components['schemas']['StarterTasksResponse'];
export type StarterTask = components['schemas']['StarterTask'];

const starterTasksKey = (workspaceId: string) => ['starter-tasks', workspaceId] as const;

export function starterTasksQuery(workspaceId: string, enabled: boolean) {
	return {
		queryKey: starterTasksKey(workspaceId),
		enabled: enabled && Boolean(workspaceId),
		staleTime: 30_000,
		queryFn: async ({ signal }: { signal: AbortSignal }): Promise<StarterTasks> => {
			const { data } = await queryGET({
				signal,
				fallback: m.getting_started_load_failed(),
				request: (requestSignal) =>
					client.GET('/workspaces/{id}/starter-tasks', {
						params: { path: { id: workspaceId } },
						signal: requestSignal
					})
			});
			return data;
		}
	};
}

/** Pays the rewards of finished tasks and returns the tasks it paid for. */
export async function claimStarterRewards(workspaceId: string): Promise<StarterTask[]> {
	const result = await client.POST('/workspaces/{id}/starter-tasks/rewards', {
		params: { path: { id: workspaceId } }
	});
	if (result.error || !result.data) throw apiProblem(result);
	const data = result.data;
	queryClient.setQueryData(starterTasksKey(workspaceId), data);
	const paid = (data.tasks ?? []).filter((task) => (data.paid ?? []).includes(task.key));
	// A paid reward raised a limit the allowance shows.
	if (paid.length > 0) {
		void queryClient.invalidateQueries({ queryKey: workspaceAllowanceKey(workspaceId) });
	}
	return paid;
}

/** Skips a task for the whole organization, or puts it back. */
export async function skipStarterTask(
	workspaceId: string,
	taskKey: string,
	skipped: boolean
): Promise<void> {
	const result = await client.PUT('/workspaces/{id}/starter-tasks/{task_key}/skip', {
		params: { path: { id: workspaceId, task_key: taskKey } },
		body: { skipped }
	});
	if (result.error || !result.data) throw apiProblem(result);
	queryClient.setQueryData(starterTasksKey(workspaceId), result.data);
}

/** Answers the sign-up questions; empty answers record that they were skipped. */
export async function saveStarterProfile(
	workspaceId: string,
	answers: Pick<StarterTasks['profile'], 'content_kind' | 'team_use'>
): Promise<void> {
	const result = await client.PUT('/workspaces/{id}/starter-profile', {
		params: { path: { id: workspaceId } },
		body: answers
	});
	if (result.error || !result.data) throw apiProblem(result);
	queryClient.setQueryData(starterTasksKey(workspaceId), result.data);
	// A team's seat raises a limit the allowance shows.
	if (answers.team_use === 'team') {
		void queryClient.invalidateQueries({ queryKey: workspaceAllowanceKey(workspaceId) });
	}
}
