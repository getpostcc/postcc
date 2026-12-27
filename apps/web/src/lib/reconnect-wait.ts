// A planned post whose account needs reconnecting waits up to seven days and
// goes out by itself once the account works again. If that is more than a day
// after the planned time, its author is asked instead (services/reconnectwait
// on the server).
import type { components } from '#lib/api/types.js';
import { getLocaleTag } from '#lib/i18n.ts';
import { m } from '#lib/paraglide/messages.js';
import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';

type Rendition = Pick<
	components['schemas']['RenditionResponse'],
	'social_account_id' | 'reconnect_wait_until' | 'late_answer_until' | 'status'
>;

/** In the workspace's timezone, like the time the post is planned for. */
export function formatWaitUntil(until: string): string {
	return new Intl.DateTimeFormat(getLocaleTag(), {
		dateStyle: 'medium',
		timeStyle: 'short',
		timeZone: workspaceCtx.settings.timezone || 'UTC'
	}).format(new Date(until));
}

const DAY_MS = 86_400_000;

/**
 * Says what reconnecting the account does for a post that waits until the given time. The wait
 * begins at the planned time and lasts seven days, so its end tells how late the post is.
 */
export function reconnectWaitHint(until: string): string {
	const late = Date.parse(until) - Date.now() < 6 * DAY_MS;
	const date = formatWaitUntil(until);
	return late ? m.reconnect_wait_hint_late({ date }) : m.reconnect_wait_hint({ date });
}

/** Says for a list of posts which accounts one waits for. Empty when it does not wait. */
export function reconnectWaitSummary<T extends Rendition>(
	renditions: T[] | null | undefined,
	accountName: (rendition: T) => string
): string {
	const waiting = (renditions ?? []).filter((rendition) => rendition.reconnect_wait_until);
	if (waiting.length === 0) return '';
	return m.reconnect_wait_row({
		accounts: accountList(waiting, accountName),
		date: formatWaitUntil(firstEnd(waiting.map((rendition) => rendition.reconnect_wait_until)))
	});
}

export interface LatePost<T> {
	/** The destinations the post would still go to. */
	renditions: T[];
	accounts: string;
	/** When the post counts as not sent. */
	until: string;
	/** Nothing else of the post is still planned, so it can be cancelled as a whole. */
	onlyThese: boolean;
}

/** The question whether a post should still go out, or undefined when nobody has to decide. */
export function latePost<T extends Rendition>(
	renditions: T[] | null | undefined,
	accountName: (rendition: T) => string
): LatePost<T> | undefined {
	const late = (renditions ?? []).filter((rendition) => rendition.late_answer_until);
	if (late.length === 0) return undefined;
	return {
		renditions: late,
		accounts: accountList(late, accountName),
		until: firstEnd(late.map((rendition) => rendition.late_answer_until)),
		onlyThese: (renditions ?? []).every(
			(rendition) => rendition.late_answer_until || rendition.status !== 'scheduled'
		)
	};
}

/** The accounts these posts wait for, each with the time its first post stops waiting. */
export function reconnectWaitsByAccount(
	publications: { renditions?: Rendition[] | null }[]
): Map<string, string> {
	const waits = new Map<string, string>();
	for (const rendition of publications.flatMap((publication) => publication.renditions ?? [])) {
		const until = rendition.reconnect_wait_until;
		if (!until) continue;
		const known = waits.get(rendition.social_account_id);
		if (!known || Date.parse(until) < Date.parse(known))
			waits.set(rendition.social_account_id, until);
	}
	return waits;
}

function accountList<T>(renditions: T[], accountName: (rendition: T) => string): string {
	const names = new Set(renditions.map(accountName));
	return new Intl.ListFormat(getLocaleTag(), { type: 'conjunction' }).format(names);
}

function firstEnd(ends: (string | undefined)[]): string {
	return ends
		.filter((end) => end !== undefined)
		.reduce((first, until) => (Date.parse(until) < Date.parse(first) ? until : first));
}
