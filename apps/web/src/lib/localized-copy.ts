// Other-language versions of one destination's title, description and link.
// The server owns the stored shape and the provider limits
// (apps/server/internal/localizedcopy); this module reads and writes that
// shape for the composer.
import { countPlatformText, YOUTUBE_DESCRIPTION_MAX_BYTES } from '@openpost/platform-text';
import { z } from 'zod';

export interface LocalizedCopyEntry {
	language: string;
	title?: string;
	description?: string;
	link?: string;
}

export const LOCALIZED_TITLE_MAX = 100;
export const TIKTOK_CAPTION_MAX = 2200;
export const LOCALIZED_COPY_MAX_ENTRIES = 20;

const entriesSchema = z.array(
	z.object({
		language: z.string(),
		title: z.string().optional(),
		description: z.string().optional(),
		link: z.string().optional()
	})
);

/** Returns the stored versions, or null when the value cannot be read. */
export function parseLocalizedCopy(value: string): LocalizedCopyEntry[] | null {
	if (!value.trim()) return [];
	try {
		const parsed = entriesSchema.safeParse(JSON.parse(value));
		return parsed.success ? parsed.data : null;
	} catch {
		return null;
	}
}

/** Serializes versions for the setting; no versions clears the setting. */
export function serializeLocalizedCopy(entries: LocalizedCopyEntry[]): string {
	if (entries.length === 0) return '';
	return JSON.stringify(
		entries.map((entry) => {
			const clean: LocalizedCopyEntry = { language: entry.language };
			if (entry.title) clean.title = entry.title;
			if (entry.description) clean.description = entry.description;
			if (entry.link) clean.link = entry.link;
			return clean;
		})
	);
}

/** The text a provider receives when a link follows the description. */
export function withCopyLink(text: string, link: string): string {
	const body = text.trim();
	const url = link.trim();
	if (!url || body.includes(url)) return body;
	return body ? `${body}\n\n${url}` : url;
}

export function languageLabel(tag: string, locale: string): string {
	try {
		const label = new Intl.DisplayNames([locale], { type: 'language' }).of(tag);
		if (label && label !== tag) return `${label} (${tag})`;
	} catch {
		// An unknown tag keeps its code as the label.
	}
	return tag;
}

export interface LocalizedCopyUsage {
	count: number;
	limit: number;
	over: boolean;
}

/** Description or caption usage with the link counted, as the provider counts it. */
export function localizedDescriptionUsage(
	provider: string,
	entry: LocalizedCopyEntry
): LocalizedCopyUsage {
	const text = withCopyLink(entry.description ?? '', entry.link ?? '');
	const limit = provider === 'tiktok' ? TIKTOK_CAPTION_MAX : YOUTUBE_DESCRIPTION_MAX_BYTES;
	const count = countPlatformText(provider === 'tiktok' ? 'tiktok' : 'youtube', text);
	return { count, limit, over: count > limit };
}

export function isWebLink(link: string): boolean {
	const value = link.trim();
	if (!value) return true;
	if (/\s/.test(value)) return false;
	try {
		const url = new URL(value);
		return (url.protocol === 'http:' || url.protocol === 'https:') && Boolean(url.host);
	} catch {
		return false;
	}
}
