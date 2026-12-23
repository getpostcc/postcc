import { describe, expect, it } from 'vitest';
import {
	dayPeriod,
	failureReason,
	failureRecovery,
	localDateKey,
	platformNames,
	goalChoice,
	goalFromChoice,
	allowanceLevel,
	postsLeft,
	upcomingDays
} from './workbench.ts';

// Local times, so the expectations hold in whatever zone the suite runs.
const at = (day: number, hour: number, minute = 0) => new Date(2026, 11, day, hour, minute);

describe('dayPeriod', () => {
	it('greets by the viewer’s clock', () => {
		expect(dayPeriod(at(17, 4, 59))).toBe('evening');
		expect(dayPeriod(at(17, 5))).toBe('morning');
		expect(dayPeriod(at(17, 11, 59))).toBe('morning');
		expect(dayPeriod(at(17, 12))).toBe('afternoon');
		expect(dayPeriod(at(17, 17, 59))).toBe('afternoon');
		expect(dayPeriod(at(17, 18))).toBe('evening');
	});
});

describe('localDateKey', () => {
	it('pads month and day', () => {
		expect(localDateKey(new Date(2027, 0, 5, 23, 30))).toBe('2027-01-05');
	});
});

describe('upcomingDays', () => {
	const post = (id: string, when?: Date) => ({ id, scheduled_at: when?.toISOString() });

	it('lists seven days from today and keeps the empty ones', () => {
		const days = upcomingDays([], at(29, 15));
		expect(days.map((day) => day.key)).toEqual([
			'2026-12-29',
			'2026-12-30',
			'2026-12-31',
			'2027-01-01',
			'2027-01-02',
			'2027-01-03',
			'2027-01-04'
		]);
		expect(days.map((day) => day.offset)).toEqual([0, 1, 2, 3, 4, 5, 6]);
		expect(days.every((day) => day.posts.length === 0)).toBe(true);
	});

	it('puts each post on its local day in time order', () => {
		const days = upcomingDays(
			[
				post('late', at(18, 21)),
				post('today-passed', at(17, 9)),
				post('early', at(18, 8, 30)),
				post('last-day', at(23, 23, 59)),
				post('unscheduled')
			],
			at(17, 15)
		);
		expect(days[0].posts.map((item) => item.id)).toEqual(['today-passed']);
		expect(days[1].posts.map((item) => item.id)).toEqual(['early', 'late']);
		expect(days[6].posts.map((item) => item.id)).toEqual(['last-day']);
	});

	it('leaves out posts before today and after the window', () => {
		const days = upcomingDays(
			[post('yesterday', at(16, 23, 59)), post('next-week', at(24, 0))],
			at(17, 15)
		);
		expect(days.flatMap((day) => day.posts)).toEqual([]);
	});
});

describe('failureRecovery', () => {
	type Destination = NonNullable<Parameters<typeof failureRecovery>[0]['renditions']>[number];
	const failed = (account: string, extra: Partial<Destination> = {}): Destination => ({
		status: 'failed',
		social_account_id: account,
		target_key: `${account}-feed`,
		delivery: { state: 'failed', recovery_action: 'retry' },
		...extra
	});

	it('retries every destination that can be sent again', () => {
		expect(
			failureRecovery({
				renditions: [
					failed('yt'),
					{ status: 'published', social_account_id: 'tt', target_key: 'tt-feed' },
					failed('ig')
				]
			})
		).toEqual({
			kind: 'retry',
			destinations: [
				{ accountId: 'yt', targetKey: 'yt-feed' },
				{ accountId: 'ig', targetKey: 'ig-feed' }
			]
		});
	});

	it('asks for an edit when the post itself was refused', () => {
		expect(
			failureRecovery({ renditions: [failed('yt'), failed('ig', { error_action: 'edit' })] })
		).toEqual({
			kind: 'edit'
		});
		expect(
			failureRecovery({
				renditions: [
					failed('yt', {
						delivery: { state: 'rejected', recovery_action: 'retry', error_kind: 'validation' }
					})
				]
			})
		).toEqual({ kind: 'edit' });
	});

	it('points at the account when only its owner can resolve the failure', () => {
		expect(
			failureRecovery({
				renditions: [
					{
						status: 'failed',
						social_account_id: 'yt',
						target_key: 'yt-feed',
						delivery: { state: 'manual_resolution', recovery_action: 'manual_resolution' }
					}
				]
			})
		).toEqual({ kind: 'account', accountId: 'yt' });
	});

	it('handles a destination that failed before anything was sent', () => {
		const unsent = (error_action: string) => ({
			renditions: [failed('bsky', { delivery: undefined, error_action })]
		});
		expect(failureRecovery(unsent('retry'))).toEqual({
			kind: 'retry',
			destinations: [{ accountId: 'bsky', targetKey: 'bsky-feed' }]
		});
		// Sending again is refused until the account is reconnected.
		expect(failureRecovery(unsent('reconnect'))).toEqual({ kind: 'open' });
		expect(failureRecovery(unsent('open_provider'))).toEqual({ kind: 'open' });
	});

	it('opens the post when nothing specific is known', () => {
		expect(failureRecovery({ renditions: null })).toEqual({ kind: 'open' });
		expect(
			failureRecovery({
				renditions: [{ status: 'failed', social_account_id: 'yt', target_key: 'yt-feed' }]
			})
		).toEqual({ kind: 'open' });
	});

	it('does not retry a destination that already went out', () => {
		expect(
			failureRecovery({
				renditions: [
					{
						status: 'published',
						social_account_id: 'yt',
						target_key: 'yt-feed',
						delivery: { state: 'live', recovery_action: 'retry' }
					}
				]
			})
		).toEqual({ kind: 'open' });
	});
});

describe('failureReason', () => {
	it('gives the first reason any destination reported', () => {
		expect(
			failureReason({
				renditions: [
					{ status: 'published', social_account_id: 'tt', target_key: 'tt-feed' },
					{
						status: 'failed',
						social_account_id: 'yt',
						target_key: 'yt-feed',
						error_message: 'Title is required'
					}
				]
			})
		).toBe('Title is required');
		expect(failureReason({})).toBe('');
	});
});

describe('platformNames', () => {
	it('names each platform once', () => {
		expect(
			platformNames({
				renditions: [{ platform: 'youtube' }, { platform: 'tiktok' }, { platform: 'youtube' }]
			})
		).toBe('YouTube · TikTok');
		expect(platformNames({ renditions: null })).toBe('');
	});
});

describe('postsLeft', () => {
	it('counts posts that went out and posts already waiting', () => {
		expect(postsLeft({ unlimited: false, limit: 10, used: 2, queued: 3 })).toBe(5);
	});

	it('never goes below zero when a plan shrank under its usage', () => {
		expect(postsLeft({ unlimited: false, limit: 10, used: 9, queued: 4 })).toBe(0);
	});

	it('has no count on an unlimited plan', () => {
		expect(postsLeft({ unlimited: true, limit: 0, used: 40, queued: 2 })).toBeUndefined();
	});
});

describe('allowanceLevel', () => {
	const item = (limit: number, used: number, queued = 0) => ({
		unlimited: false,
		limit,
		used,
		queued
	});

	it('is low in the last fifth of the month and used up at the end', () => {
		expect(allowanceLevel(item(10, 7))).toBe('fine');
		expect(allowanceLevel(item(10, 7, 1))).toBe('low');
		expect(allowanceLevel(item(10, 9, 1))).toBe('used_up');
		expect(allowanceLevel(item(30, 23))).toBe('fine');
		expect(allowanceLevel(item(30, 24))).toBe('low');
	});

	it('warns before the last post of a small limit', () => {
		expect(allowanceLevel(item(3, 1))).toBe('fine');
		expect(allowanceLevel(item(3, 2))).toBe('low');
	});

	it('never warns on an unlimited plan', () => {
		expect(allowanceLevel({ unlimited: true, limit: 0, used: 500, queued: 0 })).toBe('fine');
	});
});

describe('weekly goal dialog', () => {
	it('opens on the stored goal, or on three a week when there is none', () => {
		expect(goalChoice(0)).toEqual({ choice: '3', custom: '' });
		expect(goalChoice(5)).toEqual({ choice: '5', custom: '' });
		expect(goalChoice(7)).toEqual({ choice: 'custom', custom: '7' });
	});

	it('reads a preset or a typed whole number from 1 to 50', () => {
		expect(goalFromChoice('1', '')).toBe(1);
		expect(goalFromChoice('custom', ' 12 ')).toBe(12);
		expect(goalFromChoice('custom', '50')).toBe(50);
	});

	it('has no goal while the typed number is not usable', () => {
		for (const typed of ['', '0', '51', '2.5', '-3', 'seven', '007']) {
			expect(goalFromChoice('custom', typed), typed).toBeUndefined();
		}
	});
});
