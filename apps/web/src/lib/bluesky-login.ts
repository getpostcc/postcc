/** Where a signed-in person makes and removes app passwords. */
export const BLUESKY_APP_PASSWORDS_URL = 'https://bsky.app/settings/app-passwords';

const APP_PASSWORD = /^[a-z0-9]{4}(?:-[a-z0-9]{4}){3}$/i;

/**
 * Bluesky gives app passwords one shape, four groups of four. Anything else is
 * most likely the password somebody signs in with, which must not be sent.
 */
export function isBlueskyAppPassword(typed: string): boolean {
	return APP_PASSWORD.test(typed.trim());
}

/** The account name to sign in with, from what somebody typed or pasted for it. */
export function blueskyIdentifier(typed: string): string {
	const value = typed
		// Bluesky wraps the handles on its pages in invisible direction marks, which a copy keeps.
		.replace(/[\s\u200B-\u200F\u202A-\u202E\u2060-\u2069\uFEFF]/g, '')
		.replace(/^https?:\/\/bsky\.app\/profile\//i, '')
		.replace(/^@/, '');
	// A bare name is the start of the address everyone gets when they sign up.
	return value === '' || /[.@:]/.test(value) ? value : `${value}.bsky.social`;
}
