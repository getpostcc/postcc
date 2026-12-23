import type { components } from '#lib/api/types.js';
import { m } from '#lib/paraglide/messages.js';

type Publication = components['schemas']['PublicationResponse'];
type Segment = NonNullable<Publication['segments']>[number];
type Rendition = NonNullable<Publication['renditions']>[number];

/** The part of a post its list name is read from. */
export interface ListedPublication {
	source_text: string;
	title: string;
	segments?: readonly Pick<Segment, 'body'>[] | null;
	renditions?: readonly Pick<Rendition, 'settings'>[] | null;
}

/** The settings a platform shows as the post's title. */
export const platformTitleKeys = ['title', 'video_title', 'pin_title', 'event_title'];

/**
 * What a list calls a post: its text, else the title one of its platforms will
 * show, else its own title. A video post often has no text at all, and its own
 * title is then only a placeholder.
 */
export function publicationListTitle(publication: ListedPublication): string {
	const text =
		publication.source_text.trim() ||
		(publication.segments ?? []).find((segment) => segment.body.trim())?.body.trim();
	if (text) return text;
	for (const rendition of publication.renditions ?? []) {
		for (const key of platformTitleKeys) {
			const value = String(rendition.settings[key] ?? '').trim();
			if (value) return value;
		}
	}
	return publication.title.trim() || m.common_untitled_post();
}
