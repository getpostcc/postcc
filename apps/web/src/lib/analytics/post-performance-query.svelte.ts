// Results per post for lists of published posts, from the last 90 days of the
// analytics overview. It asks only while analytics is on for an account, so a
// list without data shows nothing rather than empty numbers.
import { createInfiniteQuery } from '@tanstack/svelte-query';
import { analyticsOverviewQueryOptions } from '@openpost/query-catalog';
import { publicationPerformance, type PostPerformance } from '#lib/analytics/post-performance.ts';
import { analyticsQueryAPI } from '#lib/query/analytics.ts';
import { createFeatureDestinations } from '#lib/query/feature-destinations.svelte.ts';

export type PostPerformanceLookup = {
	get(publicationId: string): PostPerformance | undefined;
};

export function createPostPerformance(
	workspaceId: () => string,
	wanted: () => boolean
): PostPerformanceLookup {
	const features = createFeatureDestinations();
	const query = createInfiniteQuery(() => ({
		...analyticsOverviewQueryOptions(analyticsQueryAPI, workspaceId(), {
			days: 90,
			sort: 'newest',
			limit: 100
		}),
		enabled: Boolean(workspaceId()) && wanted() && features.current.analytics
	}));
	const byPublication = $derived(
		publicationPerformance((query.data?.pages ?? []).flatMap((page) => page.content ?? []))
	);
	return {
		get(publicationId) {
			return byPublication.get(publicationId);
		}
	};
}
