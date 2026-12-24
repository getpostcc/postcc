// Where the starter tasks stand for the person looking at them. The server
// answers "locked" until a task's day comes even when the task is finished,
// because the day decides when its reward is paid. A finished task must not
// read as unfinished, so the app fills in what the Workspace's own numbers
// show. The rules are the server's
// (apps/server/internal/services/startertasks/store.go).
import type { StarterTask } from '#lib/query/starter-tasks.ts';

/** `waiting` is finished ahead of its day: nothing is left to do, the reward comes later. */
export type StarterTaskState = StarterTask['state'] | 'waiting';

export function isStarterTaskFinished(state: StarterTaskState): boolean {
	return state === 'done' || state === 'waiting';
}

/** The way to a first published post, in the order it is walked. */
const firstSteps = ['first_account', 'first_draft', 'first_post'];

/** The tasks with the way to a first post in front; the others keep the server's order. */
export function orderStarterTasks<Task extends { key: string }>(tasks: readonly Task[]): Task[] {
	const place = (task: Task) => {
		const step = firstSteps.indexOf(task.key);
		return step === -1 ? firstSteps.length : step;
	};
	return tasks.toSorted((left, right) => place(left) - place(right));
}

export interface WorkspaceRecord {
	/** What the current week counts, and the goal set for each week. */
	week: { published: number; scheduled: number; goal: number } | undefined;
	/** Statuses of the latest posts, one that is being sent included. */
	postStatuses: readonly string[];
	/** The platform of each connected account. */
	platforms: readonly string[];
}

const onItsWay = new Set(['scheduled', 'publishing', 'published']);

/** The tasks the Workspace's own numbers show as finished. */
export function finishedStarterTasks({
	week,
	postStatuses,
	platforms
}: WorkspaceRecord): Set<string> {
	const finished = new Set<string>();
	const outThisWeek = (week?.published ?? 0) + (week?.scheduled ?? 0);
	if (outThisWeek > 0 || postStatuses.some((status) => onItsWay.has(status))) {
		finished.add('first_post');
	}
	if ((week?.goal ?? 0) > 0) finished.add('weekly_goal');
	if (new Set(platforms).size >= 2) finished.add('second_platform');
	if ((week?.published ?? 0) >= 3) finished.add('three_in_week');
	return finished;
}

export function starterTaskState(
	task: Pick<StarterTask, 'key' | 'state'>,
	finished: ReadonlySet<string>
): StarterTaskState {
	return task.state === 'locked' && finished.has(task.key) ? 'waiting' : task.state;
}
