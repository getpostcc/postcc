import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { writable } from 'svelte/store';
import { client } from '#lib/api/client.ts';
import { setLocale } from '#lib/paraglide/runtime.js';
import { keepServerLanguage } from './language-report.ts';

interface Session {
	user: { id: string } | null;
	isAuthenticated: boolean;
}
const signedOut: Session = { user: null, isAuthenticated: false };
const mira: Session = { user: { id: 'mira' }, isAuthenticated: true };
const sent = { data: undefined, response: new Response(null, { status: 204 }) };

beforeEach(() => {
	const stored = new Map<string, string>();
	vi.stubGlobal('localStorage', {
		getItem: (key: string) => stored.get(key) ?? null,
		setItem: (key: string, value: string) => void stored.set(key, value)
	});
	setLocale('zh', { reload: false });
});

afterEach(() => {
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	setLocale('en', { reload: false });
});

it("tells the server a signed-in person's language once, and again when it changes", async () => {
	const put = vi.spyOn(client, 'PUT').mockResolvedValue(sent);
	const session = writable(signedOut);
	const stop = keepServerLanguage(session);
	expect(put).not.toHaveBeenCalled();

	session.set(mira);
	await vi.waitFor(() => expect(put).toHaveBeenCalledTimes(1));
	expect(put).toHaveBeenCalledWith('/auth/language', { body: { language: 'zh' } });

	// The session store changes often; an unchanged language is not sent again.
	session.set({ ...mira });
	stop();
	const again = keepServerLanguage(session);
	await Promise.resolve();
	expect(put).toHaveBeenCalledTimes(1);

	// Another person in the same browser is told to the server too.
	session.set({ user: { id: 'noor' }, isAuthenticated: true });
	await vi.waitFor(() => expect(put).toHaveBeenCalledTimes(2));
	again();
});

it('reports again later when the server could not be told', async () => {
	const put = vi
		.spyOn(client, 'PUT')
		.mockResolvedValueOnce({
			error: { status: 500 },
			response: new Response(null, { status: 500 })
		})
		.mockResolvedValue(sent);
	const session = writable(mira);
	keepServerLanguage(session)();
	await vi.waitFor(() => expect(put).toHaveBeenCalledTimes(1));
	await Promise.resolve();

	keepServerLanguage(session)();
	await vi.waitFor(() => expect(put).toHaveBeenCalledTimes(2));
});
