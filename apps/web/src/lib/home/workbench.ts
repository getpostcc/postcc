// What the simple Home shows, worked out from stored posts: the coming days
// with their scheduled posts, and the one next step a failed post offers.
import { deliveryRecoveryAction, type DeliveryPresentation } from '#lib/delivery-presentation.ts';
import { getPlatformName } from '#lib/utils.ts';

export type DayPeriod = 'morning' | 'afternoon' | 'evening';

export function dayPeriod(now: Date): DayPeriod {
	const hour = now.getHours();
	if (hour >= 5 && hour < 12) return 'morning';
	if (hour >= 12 && hour < 18) return 'afternoon';
	return 'evening';
}

/** The calendar day of a moment where the viewer is, as the composer's `date` parameter reads it. */
export function localDateKey(date: Date): string {
	const month = String(date.getMonth() + 1).padStart(2, '0');
	const day = String(date.getDate()).padStart(2, '0');
	return `${date.getFullYear()}-${month}-${day}`;
}

export interface UpcomingDay<Post> {
	key: string;
	date: Date;
	/** 0 is today. */
	offset: number;
	posts: Post[];
}

/**
 * Today and the days after it, each with the posts scheduled on it in time
 * order. A day without posts stays in the list: it is the open slot the page
 * offers.
 */
export function upcomingDays<Post extends { scheduled_at?: string }>(
	publications: Post[],
	now: Date,
	count = 7
): UpcomingDay<Post>[] {
	const days: UpcomingDay<Post>[] = [];
	for (let offset = 0; offset < count; offset++) {
		const date = new Date(now.getFullYear(), now.getMonth(), now.getDate() + offset);
		days.push({ key: localDateKey(date), date, offset, posts: [] });
	}
	const byKey = new Map(days.map((day) => [day.key, day]));
	const scheduled = publications
		.map((publication) => ({ publication, at: publication.scheduled_at ?? '' }))
		.filter((item) => item.at)
		.toSorted((left, right) => new Date(left.at).getTime() - new Date(right.at).getTime());
	for (const { publication, at } of scheduled) {
		// A post whose time passed earlier today still belongs to today until it goes out.
		byKey.get(localDateKey(new Date(at)))?.posts.push(publication);
	}
	return days;
}

/** The platforms a post goes to, each named once in the order the post lists them. */
export function platformNames(publication: { renditions?: { platform: string }[] | null }): string {
	return [
		...new Set(
			(publication.renditions ?? []).map((rendition) => getPlatformName(rendition.platform))
		)
	].join(' · ');
}

interface FailedDestination {
	status: string;
	social_account_id: string;
	target_key: string;
	delivery?: DeliveryPresentation & { error_kind?: string };
	error_action?: string;
	error_message?: string;
}

interface FailedPost {
	renditions?: FailedDestination[] | null;
}

export type FailureRecovery =
	/** Sending again can work as it is. */
	| { kind: 'retry'; destinations: { accountId: string; targetKey: string }[] }
	/** The post itself has to change first. */
	| { kind: 'edit' }
	/** The account needs its owner, for example to reconnect it. */
	| { kind: 'account'; accountId: string }
	/** Nothing specific is known; the post's page has the details. */
	| { kind: 'open' };

/** The one next step a failed post offers on Home. The Posts page keeps the full recovery controls. */
export function failureRecovery(publication: FailedPost): FailureRecovery {
	const destinations = (publication.renditions ?? []).map((rendition) => ({
		rendition,
		action: deliveryRecoveryAction(rendition.delivery, rendition.status, rendition.error_action)
	}));
	const retryable = destinations.filter((item) => item.action === 'retry');
	// A post that has to change gets edited once, whatever its other destinations need.
	const needsEdit = retryable.some(
		({ rendition }) =>
			rendition.error_action === 'edit' || rendition.delivery?.error_kind === 'validation'
	);
	if (needsEdit) return { kind: 'edit' };
	// Sending again would be refused the same way until the account is reconnected.
	// Home lists the account itself; the post's page has both steps side by side.
	if (retryable.some(({ rendition }) => rendition.error_action === 'reconnect')) {
		return { kind: 'open' };
	}
	if (retryable.length > 0) {
		return {
			kind: 'retry',
			destinations: retryable.map(({ rendition }) => ({
				accountId: rendition.social_account_id,
				targetKey: rendition.target_key
			}))
		};
	}
	const manual = destinations.find((item) => item.action === 'manual_resolution');
	if (manual) return { kind: 'account', accountId: manual.rendition.social_account_id };
	return { kind: 'open' };
}

/** The first reason a failed post gives, in the server's words. */
export function failureReason(publication: FailedPost): string {
	return (
		(publication.renditions ?? []).find((rendition) => rendition.error_message)?.error_message ?? ''
	);
}

/**
 * How many more posts fit this month. Posts that went out and posts already
 * waiting both take a place; an unlimited plan has no count to show.
 */
export function postsLeft(item: {
	unlimited: boolean;
	limit: number;
	used: number;
	queued: number;
}): number | undefined {
	if (item.unlimited) return undefined;
	return Math.max(0, item.limit - item.used - item.queued);
}

/**
 * How close a month's posts are to running out, by the server's rule
 * (notifications.AllowanceLevelFor): low is the last fifth of the limit, and at
 * least the last post.
 */
export function allowanceLevel(item: {
	unlimited: boolean;
	limit: number;
	used: number;
	queued: number;
}): 'fine' | 'low' | 'used_up' {
	const left = postsLeft(item);
	if (left === undefined) return 'fine';
	if (left <= 0) return 'used_up';
	return left <= Math.max(1, Math.floor(item.limit / 5)) ? 'low' : 'fine';
}

/** Weekly goals offered as one tap; anything else is typed in. */
export const GOAL_PRESETS = [1, 3, 5] as const;
/** The largest weekly goal the server accepts. */
const MAX_WEEKLY_GOAL = 50;

/** The goal dialog's selection: a preset or `custom`, with the typed number. */
interface GoalChoice {
	choice: string;
	custom: string;
}

/** Which option of the goal dialog a stored goal selects. No goal starts on three a week. */
export function goalChoice(goal: number): GoalChoice {
	if (goal <= 0) return { choice: '3', custom: '' };
	if (GOAL_PRESETS.some((preset) => preset === goal)) return { choice: String(goal), custom: '' };
	return { choice: 'custom', custom: String(goal) };
}

/** The goal the dialog's selection stands for, or nothing while the typed number is not usable. */
export function goalFromChoice(choice: string, custom: string): number | undefined {
	const text = choice === 'custom' ? custom.trim() : choice;
	if (!/^\d{1,2}$/.test(text)) return undefined;
	const posts = Number(text);
	return posts >= 1 && posts <= MAX_WEEKLY_GOAL ? posts : undefined;
}
