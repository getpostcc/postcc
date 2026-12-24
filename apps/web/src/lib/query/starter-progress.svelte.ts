// The starter tasks as Home and the plan page show them: in the order a new
// team walks them, with those finished ahead of their day already ticked.
import { createQuery } from '@tanstack/svelte-query';
import {
	activityPublicationsQueryOptions,
	workspaceAccountsQueryOptions
} from '@openpost/query-catalog';
import { queryAPI } from '#lib/query/api.ts';
import { workspaceRhythmQuery } from '#lib/query/rhythm.ts';
import { starterTasksQuery } from '#lib/query/starter-tasks.ts';
import {
	finishedStarterTasks,
	orderStarterTasks,
	starterTaskState
} from '#lib/starter-progress.ts';

export function createStarterProgress(
	readWorkspaceId: () => string,
	readEnabled: () => boolean = () => true
) {
	const workspaceId = $derived(readWorkspaceId());
	// Tasks finish on other pages, so every visit asks again.
	const tasksQuery = createQuery(() => ({
		...starterTasksQuery(workspaceId, readEnabled()),
		refetchOnMount: 'always' as const
	}));
	const locked = $derived((tasksQuery.data?.tasks ?? []).filter((task) => task.state === 'locked'));
	// Only a locked task leaves open whether it is finished.
	const asking = $derived(Boolean(workspaceId) && locked.length > 0);
	const rhythmQuery = createQuery(() => ({
		...workspaceRhythmQuery(workspaceId),
		enabled: asking,
		refetchOnMount: 'always' as const
	}));
	const accountsQuery = createQuery(() => ({
		...workspaceAccountsQueryOptions(queryAPI, workspaceId),
		enabled: asking
	}));
	const week = $derived(rhythmQuery.data);
	// The week does not count a post that is being sent at this moment, nor one planned for later
	// weeks, so without one in it the latest posts are looked at too.
	const latestPostsQuery = createQuery(() => ({
		...activityPublicationsQueryOptions(queryAPI, workspaceId, 'all', {
			limit: 5
		}),
		enabled:
			asking &&
			week !== undefined &&
			week.published + week.scheduled === 0 &&
			locked.some((task) => task.key === 'first_post'),
		refetchOnMount: 'always' as const
	}));
	const tasks = $derived.by(() => {
		const finished = finishedStarterTasks({
			week,
			postStatuses: (latestPostsQuery.data?.items ?? []).map((post) => post.status),
			platforms: (accountsQuery.data ?? [])
				.filter((account) => account.is_active)
				.map((account) => account.platform)
		});
		return orderStarterTasks(tasksQuery.data?.tasks ?? []).map((task) => ({
			...task,
			state: starterTaskState(task, finished)
		}));
	});

	return {
		/** The server's answer; its tasks are best read from `tasks`. */
		get data() {
			return tasksQuery.data;
		},
		get tasks() {
			return tasks;
		},
		/** Neither the answer nor what completes it is there yet. */
		get loading() {
			return tasksQuery.isPending || (asking && rhythmQuery.isPending);
		},
		get error() {
			return tasksQuery.error;
		},
		refetch: () => tasksQuery.refetch()
	};
}
