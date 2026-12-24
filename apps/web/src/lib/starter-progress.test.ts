import { describe, expect, it } from 'vitest';
import {
	finishedStarterTasks,
	orderStarterTasks,
	starterTaskState,
	type WorkspaceRecord
} from './starter-progress.ts';

const finished = (record: Partial<WorkspaceRecord>) => [
	...finishedStarterTasks({
		week: undefined,
		postStatuses: [],
		platforms: [],
		...record
	})
];
const week = (numbers: Partial<NonNullable<WorkspaceRecord['week']>>) => ({
	week: { published: 0, scheduled: 0, goal: 0, ...numbers }
});

describe('orderStarterTasks', () => {
	it('leads with the account, the draft and the first post', () => {
		const server = [
			'first_draft',
			'first_account',
			'invite_colleague',
			'first_post',
			'weekly_goal'
		];
		expect(orderStarterTasks(server.map((key) => ({ key }))).map((task) => task.key)).toEqual([
			'first_account',
			'first_draft',
			'first_post',
			'invite_colleague',
			'weekly_goal'
		]);
	});
});

describe('finishedStarterTasks', () => {
	it('finds nothing in a new workspace or one that only has drafts', () => {
		expect(finished({})).toEqual([]);
		expect(finished(week({}))).toEqual([]);
		expect(finished({ postStatuses: ['draft', 'ready', 'failed'] })).toEqual([]);
	});

	it.each(['scheduled', 'publishing', 'published'])(
		'counts a %s post as the first one',
		(status) => {
			expect(finished({ postStatuses: ['draft', status] })).toEqual(['first_post']);
		}
	);

	it('counts what the week holds, a goal and a second platform', () => {
		expect(finished(week({ published: 1 }))).toEqual(['first_post']);
		expect(finished(week({ scheduled: 1 }))).toEqual(['first_post']);
		expect(finished(week({ published: 3 }))).toEqual(['first_post', 'three_in_week']);
		expect(finished(week({ goal: 2 }))).toEqual(['weekly_goal']);
		expect(finished({ platforms: ['bluesky', 'bluesky'] })).toEqual([]);
		expect(finished({ platforms: ['bluesky', 'mastodon'] })).toEqual(['second_platform']);
	});
});

describe('starterTaskState', () => {
	const done = new Set(['first_post']);

	it('shows a finished task as waiting until its day', () => {
		expect(starterTaskState({ key: 'first_post', state: 'locked' }, done)).toBe('waiting');
		expect(starterTaskState({ key: 'weekly_goal', state: 'locked' }, done)).toBe('locked');
	});

	it('leaves every other answer of the server as it is', () => {
		for (const state of ['open', 'done', 'skipped'] as const) {
			expect(starterTaskState({ key: 'first_post', state }, done)).toBe(state);
		}
	});
});
