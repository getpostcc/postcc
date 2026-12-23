import { describe, expect, it } from 'vitest';
import { issuesAt, simpleIssuePlace, type SimpleIssueContext } from './simple-issues';
import type { ComposerIssue } from './validation';

const context: SimpleIssueContext = {
	accountIds: ['yt', 'tt'],
	settingKeys: (accountId) =>
		accountId === 'yt' ? ['title', 'privacy', 'tags'] : ['privacy_level', 'comment'],
	titleKeys: ['title'],
	// Required settings sit on the page; the others are in the settings dialog.
	onPageKeys: (accountId) => (accountId === 'yt' ? ['privacy'] : ['privacy_level'])
};

const issue = (fields: Partial<ComposerIssue>): ComposerIssue => ({
	id: JSON.stringify(fields),
	message: 'Something is wrong',
	severity: 'error',
	...fields
});

describe('simpleIssuePlace', () => {
	it('puts a problem beside the control that fixes it', () => {
		const place = (fields: Partial<ComposerIssue>) => simpleIssuePlace(issue(fields), context);

		expect(place({ accountId: 'yt', field: 'title' })).toEqual({ kind: 'title', accountId: 'yt' });
		expect(place({ accountId: 'yt', field: 'privacy' })).toEqual({
			kind: 'setting',
			accountId: 'yt',
			key: 'privacy',
			onPage: true
		});
		// A setting the page does not show is fixed in the account's settings dialog.
		expect(place({ accountId: 'yt', field: 'tags' })).toEqual({
			kind: 'setting',
			accountId: 'yt',
			key: 'tags',
			onPage: false
		});
		expect(place({ code: 'media_required' })).toEqual({ kind: 'media' });
		expect(place({ accountId: 'tt', mediaId: 'm1' })).toEqual({ kind: 'media', accountId: 'tt' });
		expect(place({ accountId: 'tt', field: 'body' })).toEqual({ kind: 'text', accountId: 'tt' });
		expect(place({})).toEqual({ kind: 'text' });
		// Anything else about an account belongs to the account itself.
		expect(place({ accountId: 'tt', code: 'posting_cap' })).toEqual({
			kind: 'account',
			accountId: 'tt'
		});
		// A field another account's format offers is not this account's setting.
		expect(place({ accountId: 'tt', field: 'privacy' })).toEqual({
			kind: 'account',
			accountId: 'tt'
		});
		// An account the post no longer goes to has no place of its own.
		expect(place({ accountId: 'gone', field: 'privacy' })).toEqual({ kind: 'text' });
	});
});

describe('issuesAt', () => {
	const placed = [
		issue({ accountId: 'yt', field: 'body' }),
		issue({ accountId: 'tt', field: 'body' }),
		issue({ field: 'body' }),
		issue({ accountId: 'tt', field: 'privacy_level' })
	].map((item) => ({ issue: item, place: simpleIssuePlace(item, context) }));
	const accounts = (list: ComposerIssue[]) => list.map((item) => item.accountId ?? 'shared');

	it('shows every account on All and one account on its tab', () => {
		expect(accounts(issuesAt(placed, 'text', null))).toEqual(['yt', 'tt', 'shared']);
		// A problem with the shared text also holds on a platform's tab.
		expect(accounts(issuesAt(placed, 'text', 'tt'))).toEqual(['tt', 'shared']);
		expect(accounts(issuesAt(placed, 'setting', 'yt'))).toEqual([]);
		expect(accounts(issuesAt(placed, 'setting', null, 'tt'))).toEqual(['tt']);
	});
});
