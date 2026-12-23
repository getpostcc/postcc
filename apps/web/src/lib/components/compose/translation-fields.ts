/** Languages a post can be translated into, as the server accepts them. */
export const TRANSLATION_LANGUAGES = [
	'en',
	'zh-Hans',
	'zh-Hant',
	'ja',
	'ko',
	'es',
	'pt',
	'fr',
	'de',
	'it',
	'ru',
	'ar',
	'hi',
	'id',
	'th',
	'vi',
	'tr'
] as const;

/** The server translates this many fields in one request. */
const TRANSLATION_BATCH = 8;

/** One place in the draft that holds copy, with the text it holds now. */
export interface TranslationPiece<T> {
	target: T;
	text: string;
	/** Characters the translation must fit; leave out when there is no limit. */
	maxCharacters?: number;
}

export interface TranslationField {
	key: string;
	text: string;
	max_characters?: number;
}

export interface TranslationPlan<T> {
	/** Requests to send, in order. */
	batches: TranslationField[][];
	/** Every place a field's translation goes, by field key. */
	targets: Map<string, T[]>;
}

/**
 * Turns the copy of a draft into translation requests. Places with the same
 * text share one field, so a title used by three accounts is translated once
 * and stays the same on all three; the tightest of their limits applies.
 */
export function planTranslation<T>(pieces: TranslationPiece<T>[]): TranslationPlan<T> {
	const fields: TranslationField[] = [];
	const targets = new Map<string, T[]>();
	const keyByText = new Map<string, string>();
	for (const piece of pieces) {
		if (!piece.text.trim()) continue;
		const known = keyByText.get(piece.text);
		if (known) {
			targets.get(known)?.push(piece.target);
			const field = fields.find((candidate) => candidate.key === known);
			if (field && piece.maxCharacters)
				field.max_characters = Math.min(
					field.max_characters ?? piece.maxCharacters,
					piece.maxCharacters
				);
			continue;
		}
		const key = `f${fields.length}`;
		keyByText.set(piece.text, key);
		targets.set(key, [piece.target]);
		fields.push(
			piece.maxCharacters
				? { key, text: piece.text, max_characters: piece.maxCharacters }
				: { key, text: piece.text }
		);
	}
	const batches: TranslationField[][] = [];
	for (let start = 0; start < fields.length; start += TRANSLATION_BATCH)
		batches.push(fields.slice(start, start + TRANSLATION_BATCH));
	return { batches, targets };
}

/** A language's name in the reader's language, for example 日语 or Japanese. */
export function translationLanguageName(tag: string, locale: string): string {
	try {
		return new Intl.DisplayNames([locale], { type: 'language' }).of(tag) ?? tag;
	} catch {
		// An unknown tag keeps its code as the name.
		return tag;
	}
}
