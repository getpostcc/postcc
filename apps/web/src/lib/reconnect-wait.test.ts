import { afterEach, describe, expect, it } from 'vitest';
import { setLocale } from '#lib/paraglide/runtime.js';
import { latePost, reconnectWaitsByAccount, reconnectWaitSummary } from './reconnect-wait.ts';

const until = (day: number) => `2027-01-${day}T12:00:00Z`;
const waiting = (account: string, day?: number) => ({
	social_account_id: account,
	status: 'scheduled',
	reconnect_wait_until: day ? until(day) : undefined
});
const late = (account: string, day: number) => ({
	social_account_id: account,
	status: 'scheduled',
	late_answer_until: until(day)
});
const name = (rendition: { social_account_id: string }) => rendition.social_account_id;

afterEach(() => setLocale('en', { reload: false }));

describe('posts that wait for their account', () => {
	it('names every account once and the first time one gives up', () => {
		expect(reconnectWaitSummary([waiting('a')], name)).toBe('');
		expect(reconnectWaitSummary(undefined, name)).toBe('');
		const summary = reconnectWaitSummary(
			[waiting('Studio', 14), waiting('Harbour', 12), waiting('Out')],
			name
		);
		expect(summary).toMatch(/^Waits for Studio and Harbour to be reconnected, until Jan 12, 2027/);
		setLocale('zh', { reload: false });
		expect(reconnectWaitSummary([waiting('渡口影像', 12)], name)).toMatch(
			/^等待重新连接 渡口影像，保留到 2027年1月12日/
		);
	});

	it('asks once about all the accounts a late post did not go out on', () => {
		expect(latePost([waiting('a', 12)], name)).toBeUndefined();
		expect(latePost(undefined, name)).toBeUndefined();
		const out = { social_account_id: 'Out', status: 'published' };
		const question = latePost([late('Studio', 14), out, late('Harbour', 12)], name);
		expect(question).toMatchObject({
			accounts: 'Studio and Harbour',
			until: until(12),
			onlyThese: true
		});
		expect(question?.renditions).toHaveLength(2);
		expect(latePost([late('Studio', 14), waiting('Later')], name)?.onlyThese).toBe(false);
	});

	it('tells an account when the first of its posts gives up', () => {
		const waits = reconnectWaitsByAccount([
			{ renditions: [waiting('a', 14), waiting('b')] },
			{ renditions: [waiting('a', 12)] },
			{ renditions: null }
		]);
		expect([...waits]).toEqual([['a', until(12)]]);
	});
});
