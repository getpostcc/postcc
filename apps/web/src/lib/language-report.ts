// PostCC: the server writes email in the language a person uses the app in.
// The app keeps its language in the browser, so it tells the server: when a
// session starts in a language the server has not been told, and when the
// language is changed.
import type { Readable } from 'svelte/store';
import { client } from '#lib/api/client.ts';
import { getCurrentLocale, onLocaleChange } from '#lib/i18n.ts';

interface SessionState {
	user: { id: string } | null;
	isAuthenticated: boolean;
}

// What was last reported from this browser, as "<user>:<language>", so an
// unchanged language is not sent again on every visit.
const storageKey = 'postcc_language_reported';

function reported(): string {
	try {
		return localStorage.getItem(storageKey) ?? '';
	} catch {
		return '';
	}
}

function remember(mark: string) {
	try {
		localStorage.setItem(storageKey, mark);
	} catch {
		// Without storage the language is simply reported again next time.
	}
}

/**
 * Keeps the server's copy of the signed-in person's language current. Returns
 * a function that stops it.
 */
export function keepServerLanguage(session: Readable<SessionState>): () => void {
	let userID = '';
	let sending = '';

	async function report(language: string) {
		const mark = `${userID}:${language}`;
		if (!userID || mark === sending || mark === reported()) return;
		sending = mark;
		try {
			const { error } = await client.PUT('/auth/language', { body: { language } });
			if (!error) remember(mark);
		} catch {
			// Offline or interrupted: the next visit reports it.
		} finally {
			if (sending === mark) sending = '';
		}
	}

	const stopSession = session.subscribe((state) => {
		userID = state.isAuthenticated && state.user ? state.user.id : '';
		void report(getCurrentLocale());
	});
	const stopLocale = onLocaleChange((locale) => void report(locale));
	return () => {
		stopSession();
		stopLocale();
	};
}
