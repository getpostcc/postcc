import { describe, expect, it } from 'vitest';
import { publicationListTitle } from './publication-title.ts';

describe('publicationListTitle', () => {
	it('names a post by its text', () => {
		expect(
			publicationListTitle({
				source_text: ' Out now ',
				title: 'Post',
				renditions: [{ settings: { title: 'Launch trailer' } }]
			})
		).toBe('Out now');
	});

	it('names a video without text by the title its platform will show', () => {
		// The post's own title is then only the composer's placeholder.
		expect(
			publicationListTitle({
				source_text: '',
				title: 'Post',
				segments: [{ body: '  ' }],
				renditions: [
					{ settings: { privacy: 'private' } },
					{ settings: { video_title: ' Launch trailer ' } }
				]
			})
		).toBe('Launch trailer');
	});

	it('falls back to the post title, then to a generic name', () => {
		expect(publicationListTitle({ source_text: '', title: 'Imported post' })).toBe('Imported post');
		expect(publicationListTitle({ source_text: '', title: '' })).toBe('Untitled post');
	});
});
