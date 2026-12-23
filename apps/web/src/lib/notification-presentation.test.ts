import { afterEach, describe, expect, it } from 'vitest';
import type { components } from '#lib/api/types.js';
import { setLocale } from '#lib/paraglide/runtime.js';
import { presentNotification } from './notification-presentation.ts';
import { loadServerText } from './server-text.svelte.ts';

type Notification = components['schemas']['UserNotification'];

afterEach(async () => {
	setLocale('en', { reload: false });
	await loadServerText();
});

function stored(overrides: Partial<Notification>): Notification {
	return {
		id: 'notification-1',
		user_id: 'user-1',
		workspace_id: 'workspace-1',
		type: 'allowance_low',
		title: '',
		body: '',
		href: '/home',
		payload_json: '{}',
		created_at: '2026-12-18T00:00:00Z',
		...overrides
	};
}

describe('presentNotification', () => {
	it('shows what the server wrote in English in the reader’s language', async () => {
		setLocale('zh', { reload: false });
		await loadServerText();

		const low = presentNotification(
			stored({
				title: "This month's posts are running low",
				body: '2 of 10 posts are left this month.',
				actions: [{ label: 'See this month', href: '/home', kind: 'primary' }]
			})
		);
		expect(low.title).toBe('本月的条数快用完了');
		expect(low.body).toBe('本月还能发 2 条（共 10 条）。');
		expect(low.actions.map((action) => action.label)).toEqual(['看看本月用量']);

		const week = presentNotification(
			stored({
				type: 'week_unplanned',
				title: 'Nothing is planned for this week yet',
				body: 'Schedule a post to keep your 4-week streak going.'
			})
		);
		expect(week.title).toBe('这周还没有排作品');
		expect(week.body).toBe('排上一条，把连续 4 周的记录接下去。');

		const failed = presentNotification(
			stored({
				type: 'publish_failed',
				title: 'Post needs attention',
				body: 'Some accounts could not publish this post.'
			})
		);
		expect(failed.title).toBe('作品没有全部发出去');
		expect(failed.body).toBe('有账号没发成功，点开看原因。');
	});

	it('keeps the stored text where the language has no translation', () => {
		const shown = presentNotification(
			stored({ title: "This month's posts are used up", body: 'A sentence nobody translated.' })
		);
		expect(shown.title).toBe("This month's posts are used up");
		expect(shown.body).toBe('A sentence nobody translated.');
	});
});
