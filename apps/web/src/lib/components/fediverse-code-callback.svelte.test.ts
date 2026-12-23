import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { goto } from '$app/navigation';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';
import { rememberAccountManagementContinuation } from '#lib/account-management-route.ts';
import { client } from '#lib/api/client.ts';
import { auth } from '#lib/stores/auth.ts';
import { userProfileDefaults } from '#lib/test-fixtures/user-profile.ts';
import FediverseCodeCallback from './fediverse-code-callback.svelte';

const incomplete = '/settings?tab=accounts&oauth_status=incomplete';
const navigate = vi.fn<typeof goto>(async () => {});

/** Sends the browser to the server, as pressing Connect does. */
function startAuthorization(state: string) {
	rememberAccountManagementContinuation({
		kind: 'external-oauth',
		url: `https://mastodon.example/oauth/authorize?client_id=app&state=${state}`,
		workspaceID: 'workspace_1',
		fediverse: { provider: 'mastodon', instanceURL: 'https://mastodon.example' }
	});
}

function returnWith(query: string) {
	History.prototype.pushState.call(window.history, {}, '', `/accounts/mastodon/callback${query}`);
	const post = vi.spyOn(client, 'POST').mockImplementation(async () => ({
		data: { account_id: 'lin', account_ids: ['lin'], workspace_id: 'workspace_1' },
		response: new Response()
	}));
	render(FediverseCodeCallback, { provider: 'mastodon', navigate });
	return post;
}

beforeEach(() => {
	localStorage.clear();
	navigate.mockClear();
	auth.setUser({
		...userProfileDefaults,
		id: 'lin',
		email: 'lin@example.com',
		username: 'lin',
		public_profile_enabled: false,
		is_admin: false,
		is_managed: false,
		has_password: true,
		legal_acceptance_required: false,
		email_verified: true,
		created_at: '2026-12-01T10:00:00Z'
	});
});

afterEach(() => {
	vi.restoreAllMocks();
	auth.setUser(null);
	localStorage.clear();
});

it('connects by itself when the server returns the authorization this browser started', async () => {
	startAuthorization('mine');
	const post = returnWith('?code=abc&state=mine');

	await expect.poll(() => navigate.mock.calls.length).toBe(1);
	expect(post).toHaveBeenCalledExactlyOnceWith('/accounts/mastodon/exchange', {
		body: {
			workspace_id: 'workspace_1',
			server_name: '',
			instance_url: 'https://mastodon.example',
			code: 'abc'
		}
	});
	expect(navigate.mock.calls[0][0]).not.toContain('oauth_status');
	// The value works once: the same address opened again connects nothing.
	expect(localStorage.getItem('oauth_fediverse_state')).toBeNull();
});

it.each([
	['another value', '?code=abc&state=someone-else'],
	['no value', '?code=abc'],
	['an empty value', '?code=abc&state=']
])('connects nothing when the return carries %s', async (_name, query) => {
	startAuthorization('mine');
	const post = returnWith(query);

	await expect
		.poll(() => navigate.mock.calls)
		.toEqual([[`${incomplete}&workspace_id=workspace_1`]]);
	expect(post).not.toHaveBeenCalled();
});

it('connects nothing when this browser started no authorization', async () => {
	const post = returnWith('?code=abc&state=');

	await expect.poll(() => navigate.mock.calls).toEqual([[incomplete]]);
	expect(post).not.toHaveBeenCalled();
});

it('connects nothing on a value left by an authorization that asked for a pasted code', async () => {
	startAuthorization('mine');
	rememberAccountManagementContinuation({
		kind: 'fediverse-code',
		href: '/accounts/mastodon/callback',
		workspaceID: 'workspace_1',
		fediverse: { provider: 'mastodon', instanceURL: 'https://mastodon.example' }
	});
	const post = returnWith('?code=abc&state=mine');

	await expect.poll(() => navigate.mock.calls.length).toBe(1);
	expect(post).not.toHaveBeenCalled();
});

it('still lets a person paste a code by hand', async () => {
	startAuthorization('mine');
	const post = returnWith('');

	await expect.element(page.getByRole('textbox')).toBeVisible();
	expect(navigate).not.toHaveBeenCalled();
	expect(post).not.toHaveBeenCalled();
});
