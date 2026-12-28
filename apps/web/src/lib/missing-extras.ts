// What a published post is missing because its platform did not take it: the
// cover, the captions or the playlist. The server sends codes (see
// deliveryfailure/extras.go); the words are here, in every language.
import type { components } from '#lib/api/types.js';
import { getLocaleTag } from '#lib/i18n.ts';
import { m } from '#lib/paraglide/messages.js';
import { formatWaitUntil } from '#lib/reconnect-wait.ts';

type MissingExtra = components['schemas']['MissingExtraResponse'];

/** Where a YouTube channel verifies its phone number. */
export const YOUTUBE_VERIFY_URL = 'https://www.youtube.com/verify';

export function missingExtraLabel(extra: MissingExtra['extra']): string {
	switch (extra) {
		case 'thumbnail':
			return m.missing_extras_thumbnail();
		case 'caption':
			return m.missing_extras_caption();
		case 'playlist':
			return m.missing_extras_playlist();
	}
}

/** Why it is missing and what to do about it. */
export function missingExtraReason(item: MissingExtra, platform: string): string {
	if (item.waits_until)
		return m.missing_extras_waits({ platform, time: formatWaitUntil(item.waits_until) });
	if (item.adding) return m.missing_extras_adding();
	switch (item.reason) {
		case 'busy':
			return m.missing_extras_busy();
		case 'verify_phone':
			return m.missing_extras_verify_phone({ platform });
		case 'reconnect':
			return m.missing_extras_reconnect();
		case 'permission':
			return m.missing_extras_permission({ platform });
		case 'daily_quota':
			return m.missing_extras_daily_quota({ platform });
		case 'not_found':
			return m.missing_extras_not_found({ platform });
		case 'refused':
			return m.missing_extras_refused({ platform });
	}
}

export function missingExtraNeedsReconnect(item: MissingExtra): boolean {
	return !item.adding && (item.reason === 'reconnect' || item.reason === 'permission');
}

/** Everything that is missing is being added, so nobody has to do anything. */
export function missingExtraIsAdding(missing: MissingExtra[]): boolean {
	return missing.length > 0 && missing.every((item) => item.adding);
}

/** Names what waits for a person, for a list of posts. Empty when nothing does. */
export function missingExtraNames(
	renditions: { missing_extras?: MissingExtra[] | null }[] | null | undefined
): string {
	const names = new Set(
		(renditions ?? [])
			.flatMap((rendition) => rendition.missing_extras ?? [])
			.filter((item) => !item.adding)
			.map((item) => missingExtraLabel(item.extra))
	);
	return new Intl.ListFormat(getLocaleTag(), { type: 'conjunction' }).format(names);
}

/** Whether a read a little later may show less missing than now. */
export function publicationIsAddingExtras(
	renditions: { missing_extras?: MissingExtra[] | null }[] | null | undefined
): boolean {
	return (renditions ?? []).some((rendition) =>
		(rendition.missing_extras ?? []).some((item) => item.adding && !item.waits_until)
	);
}
