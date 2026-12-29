const URL_PATTERN = /https?:\/\/[^\s<>"']+/giu;
// The link card's address stops where Chinese, Japanese, Korean or Thai text
// follows it without a space. Keep in step with Go linkURLPattern in
// link_cards.go, which picks the address the network is given.
const CARD_URL_PATTERN =
	/https?:\/\/[!#-&(-;=?-\\^-~\p{M}\p{Script=Latin}\p{Script=Cyrillic}\p{Script=Greek}\p{Script=Arabic}\p{Script=Hebrew}\p{Script=Devanagari}]+/giu;
// ASCII, Arabic (، ؛ ؟ ۔) and CJK full-width sentence punctuation. Keep in step
// with mobile tracked-links.ts and Go publicationsource completeURL.
const TRAILING_PUNCTUATION = '.,;:!?]}،؛؟۔。、，．！？；：';
function trimTrailingPunctuation(value: string): string {
	while (value) {
		const last = value.at(-1)!;
		if (
			TRAILING_PUNCTUATION.includes(last) ||
			(last === ')' && value.split(')').length > value.split('(').length)
		) {
			value = value.slice(0, -1);
		} else break;
	}
	return value;
}

export interface ComposerURL {
	url: string;
	/** Half-open string offsets in the text, with trailing punctuation left out. */
	start: number;
	end: number;
}

/** Every visible HTTP(S) address in the text, in order. */
export function composerURLs(value: string, pattern = URL_PATTERN): ComposerURL[] {
	const found: ComposerURL[] = [];
	for (const match of value.matchAll(pattern)) {
		const url = trimTrailingPunctuation(match[0]);
		if (!URL.canParse(url) || !new URL(url).hostname) continue;
		found.push({ url, start: match.index, end: match.index + url.length });
	}
	return found;
}

/** The address the link card shows. */
export function firstComposerURL(value: string): string {
	return composerURLs(value, CARD_URL_PATTERN)[0]?.url ?? '';
}
