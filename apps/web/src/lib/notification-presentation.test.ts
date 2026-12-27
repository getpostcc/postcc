import { afterEach, describe, expect, it } from 'vitest';
import type { components } from '#lib/api/types.js';
import { locales, setLocale } from '#lib/paraglide/runtime.js';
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
	it('says in every language that a published post is missing something', () => {
		const notification = stored({
			type: 'publish_failed',
			title: 'Post published, but something is missing',
			payload_json: JSON.stringify({
				kind: 'post_missing_extras',
				destination: 'YouTube @studio'
			}),
			actions: [{ label: 'View results', href: '/publications/post-1', kind: 'primary' }]
		});
		const titles = new Set<string>();
		for (const locale of locales) {
			setLocale(locale, { reload: false });
			const { title, body, actions } = presentNotification(notification);
			titles.add(title);
			expect(body, locale).toContain('YouTube @studio');
			expect(actions[0].href).toBe('/publications/post-1');
		}
		expect(titles.size, 'no language falls back to English').toBe(locales.length);
	});

	it('says in every language until when posts wait for an account', () => {
		const titles = new Set<string>();
		for (const stage of ['started', 'still', 'last_day']) {
			for (const locale of locales) {
				setLocale(locale, { reload: false });
				const { title, body, actions } = presentNotification(
					stored({
						type: 'account_needs_attention',
						payload_json: JSON.stringify({
							kind: 'reconnect_wait',
							account_label: 'X @studio',
							wait_stage: stage,
							wait_until: '2027-01-11T12:00:00Z'
						}),
						actions: [
							{ label: 'Reconnect account', href: '/settings?tab=accounts', kind: 'primary' }
						]
					})
				);
				titles.add(title);
				expect(title, locale).toContain('X @studio');
				expect(body, locale).toMatch(/11|١١/);
				expect(actions[0].href).toBe('/settings?tab=accounts');
			}
		}
		expect(titles.size, 'every stage in every language').toBe(3 * locales.length);
	});

	it('asks in every language whether late posts should still go out', () => {
		const titles = new Set<string>();
		for (const several of [false, true]) {
			for (const locale of locales) {
				setLocale(locale, { reload: false });
				const { title, body, actions } = presentNotification(
					stored({
						type: 'publish_failed',
						payload_json: JSON.stringify({
							kind: 'late_posts',
							account_label: 'X @studio',
							several
						}),
						actions: [{ label: 'Decide', href: '/publications/post-1', kind: 'primary' }]
					})
				);
				titles.add(title);
				expect(title, locale).toContain('X @studio');
				expect(body, locale).toContain('24');
				expect(actions[0].href).toBe('/publications/post-1');
			}
		}
		expect(titles.size, 'one and several in every language').toBe(2 * locales.length);
	});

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
