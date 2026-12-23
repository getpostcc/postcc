// Where on the simple publish page a problem belongs, so the page can say it
// beside the control that fixes it. `compose-text-post.svelte` decides which
// settings each account shows; this only sorts a problem into a place.
import type { ComposerIssue } from './validation';

export type SimpleIssuePlace =
	| { kind: 'media'; accountId?: string }
	| { kind: 'text'; accountId?: string }
	| { kind: 'title'; accountId: string }
	/** `onPage` is false when the setting is edited in the account's settings dialog. */
	| { kind: 'setting'; accountId: string; key: string; onPage: boolean }
	| { kind: 'account'; accountId: string };

export interface SimpleIssueContext {
	/** Accounts the post goes to. */
	accountIds: readonly string[];
	/** Keys of the settings an account's current format offers. */
	settingKeys: (accountId: string) => readonly string[];
	/** Setting keys that hold a platform's title. */
	titleKeys: readonly string[];
	/** Keys of the settings an account shows on the page itself. */
	onPageKeys: (accountId: string) => readonly string[];
}

const textFields = ['body', 'description', 'source_text', 'text'];

export function simpleIssuePlace(
	issue: ComposerIssue,
	context: SimpleIssueContext
): SimpleIssuePlace {
	const accountId =
		issue.accountId && context.accountIds.includes(issue.accountId) ? issue.accountId : undefined;
	if (accountId && issue.field && context.settingKeys(accountId).includes(issue.field)) {
		if (context.titleKeys.includes(issue.field)) return { kind: 'title', accountId };
		return {
			kind: 'setting',
			accountId,
			key: issue.field,
			onPage: context.onPageKeys(accountId).includes(issue.field)
		};
	}
	if (issue.mediaId || issue.field === 'media' || issue.code === 'media_required')
		return accountId ? { kind: 'media', accountId } : { kind: 'media' };
	if (accountId && !textFields.includes(issue.field ?? '')) return { kind: 'account', accountId };
	return accountId ? { kind: 'text', accountId } : { kind: 'text' };
}

export interface PlacedSimpleIssue {
	issue: ComposerIssue;
	place: SimpleIssuePlace;
}

/**
 * The problems a part of the page shows. `tabAccountId` is the platform tab
 * that is open, or null on All; a platform tab leaves out the other accounts.
 */
export function issuesAt(
	placed: readonly PlacedSimpleIssue[],
	kind: SimpleIssuePlace['kind'],
	tabAccountId: string | null,
	accountId?: string
): ComposerIssue[] {
	return placed
		.filter(({ place }) => {
			if (place.kind !== kind) return false;
			if (accountId !== undefined) return place.accountId === accountId;
			return tabAccountId === null || !place.accountId || place.accountId === tabAccountId;
		})
		.map(({ issue }) => issue);
}
