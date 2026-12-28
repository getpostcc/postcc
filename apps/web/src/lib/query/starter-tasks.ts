// The organization's first tasks. The server reads from stored state which are
// finished (apps/server/internal/api/handlers/workspace_starter_tasks.go).
import { client } from '#lib/api/client.ts';
import type { components } from '#lib/api/types.js';
import { apiProblem } from '#lib/errors.ts';
import { m } from '#lib/paraglide/messages.js';
import { queryClient } from '#lib/query/client.ts';
import { queryGET } from '#lib/query/transport.ts';

export type StarterTasks = components['schemas']['StarterTasksResponse'];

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
}
