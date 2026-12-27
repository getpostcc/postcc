import { describe, expect, it } from 'vitest';
import {
	changeFromPrevious,
	contentPerformance,
	hasPerformance,
	newFollowers,
	postsChange,
	previousPeriod,
	recentPosts,
	publicationPerformance
} from './post-performance.ts';

type Item = Parameters<typeof publicationPerformance>[0][number];

function item(publication: string, metrics: Record<string, number>, views?: number): Item {
	return {
		account_id: 'account',
		content_profile: 'post',
		engagement: 0,
		excerpt: '',
		measurements: {},
		metric_availability: 'available',
		metric_metadata: {},
		metrics,
		platform: 'tiktok',
		published_at: '2026-12-19T10:00:00Z',
		reference: { publication_id: publication, rendition_id: '', type: 'publication' },
		stale: false,
		status: 'published',
		title: '',
		username: 'account',
		visibility:
			views === undefined ? undefined : { value: views, metric: 'views', basis: 'video_views' }
	};
}

describe('post performance', () => {
	it('keeps an unreported number apart from a reported zero', () => {
		expect(contentPerformance(item('p', { comments: 0 }))).toEqual({
			views: undefined,
			likes: undefined,
			comments: 0
		});
		expect(contentPerformance(item('p', { reactions: 4 }, 10)).likes).toBe(4);
	});

	it('adds a post’s destinations together', () => {
		const totals = publicationPerformance([
			item('a', { likes: 2 }, 100),
			item('a', { likes: 3, comments: 1 }, 50),
			item('b', {})
		]);
		expect(totals.get('a')).toEqual({ views: 150, likes: 5, comments: 1 });
		expect(hasPerformance(totals.get('b'))).toBe(false);
	});

	it('never adds or compares numbers a platform only lets us show', () => {
		const video = {
			...item('a', { likes: 3, comments: 1 }, 40),
			platform: 'youtube',
			reported_only: true
		};
		const post = item('a', { likes: 2 }, 100);
		expect(publicationPerformance([video]).get('a')).toEqual({ views: 40, likes: 3, comments: 1 });
		expect(publicationPerformance([video, post]).get('a')).toEqual({
			views: 100,
			likes: 2,
			comments: undefined,
			without: ['youtube']
		});
		// Two channels may have two owners.
		expect(publicationPerformance([video, video]).get('a')).toEqual({ without: ['youtube'] });
		expect(recentPosts([post, video], 3)[0]).toMatchObject({
			platforms: ['tiktok', 'youtube'],
			performance: { views: 100, without: ['youtube'] }
		});
		expect(
			changeFromPrevious(
				{ value: 30, measured: 2, reported_only: true },
				{ value: 20, measured: 1, reported_only: true }
			)
		).toBeUndefined();
	});

	it('compares with the same number of days before the range', () => {
		const now = new Date('2026-12-19T10:00:00Z');
		expect(previousPeriod(7, now, 'UTC')).toEqual({ from: '2026-12-05', to: '2026-12-11' });
		expect(changeFromPrevious({ value: 30, measured: 2 }, { value: 50, measured: 1 })).toBe(-20);
		expect(changeFromPrevious({ value: 30, measured: 2 }, { value: 0, measured: 0 })).toBe(
			undefined
		);
	});

	it('compares new followers only when both periods counted them', () => {
		expect(newFollowers({ delta: 40 }, { delta: 25 })).toEqual({ value: 40, change: 15 });
		expect(newFollowers({ delta: 40 }, {})).toEqual({ value: 40, change: undefined });
		// Without this period's count there is no number to show, and so no change.
		expect(newFollowers({}, { delta: 25 })).toEqual({ value: undefined, change: undefined });
	});

	it('compares posts sent only when either period sent some', () => {
		expect(postsChange(3, 5)).toBe(-2);
		expect(postsChange(2, 0)).toBe(2);
		expect(postsChange(0, 0)).toBeUndefined();
		expect(postsChange(2, undefined)).toBeUndefined();
	});

	it('lists a post sent to several platforms once, with its results added up', () => {
		const tiktok = { ...item('a', { likes: 5 }, 100), platform: 'tiktok', title: 'Trailer' };
		const facebook = { ...item('a', { likes: 3, comments: 1 }, 40), platform: 'facebook' };
		const other = { ...item('b', {}, 7), platform: 'tiktok', title: 'Teaser' };
		const third = { ...item('c', {}, 1), platform: 'tiktok' };
		const posts = recentPosts([tiktok, facebook, other, third], 2);
		expect(posts).toHaveLength(2);
		expect(posts[0]).toMatchObject({
			publicationId: 'a',
			title: 'Trailer',
			platforms: ['tiktok', 'facebook'],
			performance: { views: 140, likes: 8, comments: 1 }
		});
		expect(posts[1]).toMatchObject({ publicationId: 'b', performance: { views: 7 } });
	});
});
