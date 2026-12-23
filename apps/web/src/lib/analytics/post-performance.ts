// The short version of a post's results, read from the analytics overview:
// views (or impressions), likes and comments. A number the platform did not
// report stays undefined so the page shows a dash rather than a zero.
import type { components } from '#lib/api/types.js';

type Content = components['schemas']['ContentOverview'];
type MetricSummary = components['schemas']['MetricSummary'];

export type PostPerformance = { views?: number; likes?: number; comments?: number };

/** New followers over a period, and the change from the period before. */
export type FollowerChange = { value: number | undefined; change: number | undefined };

const likeKeys = ['likes', 'reactions'] as const;

export function contentPerformance(item: Pick<Content, 'metrics' | 'visibility'>): PostPerformance {
	const like = likeKeys.find((key) => key in item.metrics);
	return {
		views: item.visibility?.value,
		likes: like ? item.metrics[like] : undefined,
		comments: 'comments' in item.metrics ? item.metrics.comments : undefined
	};
}

function add(total: number | undefined, value: number | undefined) {
	return value === undefined ? total : (total ?? 0) + value;
}

/** Adds up each post's destinations, keyed by Publication. */
export function publicationPerformance(items: readonly Content[]): Map<string, PostPerformance> {
	const totals = new Map<string, PostPerformance>();
	for (const item of items) {
		const id = item.reference?.publication_id || item.publication_id;
		if (!id) continue;
		const own = contentPerformance(item);
		const total = totals.get(id) ?? {};
		totals.set(id, {
			views: add(total.views, own.views),
			likes: add(total.likes, own.likes),
			comments: add(total.comments, own.comments)
		});
	}
	return totals;
}

export type RecentPost = {
	key: string;
	publicationId: string;
	title: string;
	platforms: string[];
	performance: PostPerformance;
};

/**
 * The newest posts with their results added up over every account they went
 * to, in the order the items come in. A post sent to three platforms is one
 * post, not three.
 */
export function recentPosts(items: readonly Content[], limit: number): RecentPost[] {
	const posts = new Map<string, RecentPost>();
	for (const item of items) {
		const publicationId = item.reference?.publication_id || item.publication_id || '';
		const key = publicationId || item.reference?.rendition_id || '';
		if (!key) continue;
		const known = posts.get(key);
		if (!known && posts.size >= limit) continue;
		const own = contentPerformance(item);
		const post = known ?? {
			key,
			publicationId,
			title: item.title || item.excerpt || '',
			platforms: [],
			performance: {}
		};
		if (!post.platforms.includes(item.platform)) post.platforms.push(item.platform);
		post.performance = {
			views: add(post.performance.views, own.views),
			likes: add(post.performance.likes, own.likes),
			comments: add(post.performance.comments, own.comments)
		};
		posts.set(key, post);
	}
	return [...posts.values()];
}

export function hasPerformance(performance: PostPerformance | undefined): boolean {
	return (
		performance !== undefined &&
		(performance.views !== undefined ||
			performance.likes !== undefined ||
			performance.comments !== undefined)
	);
}

function dateIn(at: Date, timeZone: string) {
	// en-CA writes dates as YYYY-MM-DD.
	return new Intl.DateTimeFormat('en-CA', {
		timeZone,
		year: 'numeric',
		month: '2-digit',
		day: '2-digit'
	}).format(at);
}

/** The same number of days just before a "last N days" range, as calendar dates. */
export function previousPeriod(days: number, now: Date, timeZone: string) {
	const day = 24 * 60 * 60 * 1000;
	return {
		from: dateIn(new Date(now.getTime() - 2 * days * day), timeZone),
		to: dateIn(new Date(now.getTime() - (days + 1) * day), timeZone)
	};
}

/** How much a total moved from the previous period, when both periods measured it. */
export function changeFromPrevious(
	current: MetricSummary | undefined,
	previous: MetricSummary | undefined
): number | undefined {
	if (!current || !previous || current.measured === 0 || previous.measured === 0) return undefined;
	return current.value - previous.value;
}

/**
 * The change in posts sent from the period before. With none in either period
 * there is nothing to compare, so no change is shown.
 */
export function postsChange(
	current: number | undefined,
	previous: number | undefined
): number | undefined {
	if (current === undefined || previous === undefined) return undefined;
	if (current === 0 && previous === 0) return undefined;
	return current - previous;
}

/**
 * New followers over the period and their change from the period before. The
 * server reads both from the daily follower counts, so they exist even before
 * a current follower total was read; without one there is nothing to compare.
 */
export function newFollowers(
	current: Pick<MetricSummary, 'delta'>,
	previous: Pick<MetricSummary, 'delta'> | undefined
): FollowerChange {
	const value = current.delta ?? undefined;
	const before = previous?.delta ?? undefined;
	return {
		value,
		change: value !== undefined && before !== undefined ? value - before : undefined
	};
}

/** A short count (1.8K), or a dash for a number the platform did not report. */
export function formatCount(value: number | undefined, locale: string): string {
	if (value === undefined) return '—';
	return new Intl.NumberFormat(locale, { notation: 'compact', maximumFractionDigits: 1 }).format(
		value
	);
}
