import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { cleanup, render } from 'vitest-browser-svelte';
import { client, type Workspace } from '#lib/api/client.ts';
import { queryClient } from '#lib/query/client.ts';
import { openPostQueryKeys } from '@openpost/query-catalog';
import { auth } from '#lib/stores/auth.ts';
import { userProfileDefaults } from '#lib/test-fixtures/user-profile.ts';
import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
import { interfaceMode } from '#lib/stores/interface-mode.svelte.ts';
import AccountsPage from '../../routes/accounts/+page.svelte';
import AccountManagement from './account-management.svelte';
import '../../routes/layout.css';

// A shallow navigation updates page.shallow while page.url remains the loaded URL.
type AccountRoute = {
	url: URL;
	shallow: { url: URL } | null;
};
const route = vi.hoisted(
	(): AccountRoute => ({
		url: new URL('https://app.example/accounts'),
		shallow: null
	})
);
const navigate = vi.hoisted(() =>
	vi.fn(async (href: string, options?: { shallow?: boolean }) => {
		await Promise.resolve();
		if (options?.shallow) route.shallow = { url: new URL(href, route.url) };
		else route.url = new URL(href, route.url);
	})
);
// oxlint-disable-next-line anti-slop/no-module-mocking
vi.mock('$app/state', () => ({ page: route }));
// oxlint-disable-next-line anti-slop/no-module-mocking
vi.mock('$app/navigation', () => ({ goto: navigate }));

// Most cases cover every network; the simple-mode case sets its own mode.
beforeEach(() => interfaceMode.set('full'));

afterEach(() => {
	cleanup();
	workspaceCtx.currentWorkspace = null;
	route.shallow = null;
	navigate.mockClear();
	vi.restoreAllMocks();
	queryClient.clear();
});

function setupWorkspace(instanceAdmin = false) {
	const workspace = {
		id: 'workspace-google-business',
		name: 'Google Business test',
		avatar_url: '',
		color: '',
		created_at: '2026-09-01T10:00:00Z',
		organization_id: '',
		organization_name: '',
		organization_role: 'owner',
		role: 'admin',
		can_edit: true,
		can_connect: true,
		can_approve: true,
		sso_required: false,
		sso_authenticated: true,
		sso_identity_linked: true,
		review_only_access: false
	} satisfies Workspace;
	auth.setUser({
		...userProfileDefaults,
		id: 'google-business-user',
		email: 'google-business@example.com',
		username: 'google-business',
		public_profile_enabled: false,
		is_admin: instanceAdmin,
		is_managed: false,
		has_password: true,
		legal_acceptance_required: false,
		email_verified: true,
		created_at: workspace.created_at
	});
	return workspace;
}

const links = {
	createWorkspaceHref: '/workspaces',
	billingHref: '/settings?tab=billing',
	mastodonCallbackHref: '/accounts/mastodon/callback',
	pixelfedCallbackHref: '/accounts/pixelfed/callback'
};

it('starts Google Business OAuth in the selected workspace', async () => {
	const workspace = setupWorkspace();
	const url = 'https://accounts.google.com/o/oauth2/v2/auth?state=test-state';
	const get = vi.spyOn(client, 'GET').mockImplementation(async (path) => {
		const response = new Response();
		switch (path) {
			case '/accounts':
				return { data: [], response };
			case '/accounts/providers':
				return {
					data: [
						{
							platform: 'googlebusiness',
							display_name: 'Google Business',
							auth_mode: 'oauth',
							configured: true,
							status: 'available',
							readiness: { state: 'healthy', connectable: true }
						}
					],
					response
				};
			case '/accounts/{platform}/auth-url':
				return { data: { url }, response };
			default:
				throw new Error(`Unexpected account endpoint: ${path}`);
		}
	});
	const onContinue = vi.fn();

	render(AccountManagement, {
		workspace,
		workspaces: [workspace],
		links,
		onContinue,
		onAccountsChanged: vi.fn(),
		connectOnly: true
	});

	await page
		.getByTestId('provider-card-googlebusiness')
		.getByRole('button', { name: 'Connect', exact: true })
		.click();
	const dialog = page.getByRole('dialog', { name: 'Connect Google Business' });
	await expect.element(dialog).toBeVisible();
	await dialog.getByRole('button', { name: 'Continue to Google Business' }).click();

	expect(get).toHaveBeenCalledWith(
		'/accounts/{platform}/auth-url',
		expect.objectContaining({
			params: {
				path: { platform: 'googlebusiness' },
				query: expect.objectContaining({ workspace_id: workspace.id })
			}
		})
	);
	await expect
		.poll(() => onContinue.mock.calls)
		.toEqual([[{ kind: 'external-oauth', url, workspaceID: workspace.id }]]);
});

async function openNetwork({
	platform = 'instagram',
	authMode = 'oauth',
	native = false,
	modes = native ? ['instagram_login', 'oauth'] : [],
	available = true,
	readiness = native ? 'healthy' : 'needs_configuration'
}: {
	platform?: string;
	authMode?: string;
	native?: boolean;
	modes?: string[];
	available?: boolean;
	readiness?: string;
} = {}) {
	const workspace = { ...setupWorkspace(), can_edit: false };
	const onContinue = vi.fn();
	const onConnected = vi.fn();
	vi.spyOn(client, 'GET').mockImplementation(async (path) => {
		const response = new Response();
		if (path === '/accounts') return { data: [], response };
		if (path === '/accounts/{platform}/auth-url') {
			return { data: { url: 'https://native.example/login' }, response };
		}
		if (path !== '/accounts/providers') throw new Error('Unexpected request');
		return {
			response,
			data: [
				{
					platform,
					auth_mode: authMode,
					status: native ? 'available' : readiness,
					configured: native,
					configured_connection_modes: modes,
					readiness: { state: readiness, connectable: native },
					zernio_available: available
				}
			]
		};
	});
	render(AccountManagement, {
		workspace,
		workspaces: [workspace],
		links,
		onContinue,
		onConnected,
		onAccountsChanged: vi.fn(),
		connectOnly: true
	});
	await page
		.getByTestId(`provider-card-${platform}`)
		.getByRole('button', { name: 'Connect', exact: true })
		.click();
	return { workspace, onContinue, onConnected };
}

const viaZernio = () =>
	page.getByRole('dialog').getByRole('button', { name: /Continue with Zernio/ });

it('keeps native Instagram sign-in options when Zernio is unavailable', async () => {
	await openNetwork({ native: true, available: false });
	await expect.element(page.getByRole('button', { name: /Continue with Instagram/ })).toBeEnabled();
	await expect.element(page.getByRole('button', { name: /Continue with Facebook/ })).toBeEnabled();
	await expect
		.element(page.getByRole('button', { name: /Continue with Zernio/ }))
		.not.toBeInTheDocument();
});

it('offers only the Instagram sign-in that is set up on the hosted service', async () => {
	const edition = document.createElement('meta');
	edition.name = 'openpost-edition';
	edition.content = 'cloud';
	document.head.append(edition);
	try {
		await openNetwork({ native: true, modes: ['oauth'], available: false });
		await expect
			.element(page.getByRole('button', { name: /Continue with Facebook/ }))
			.toBeEnabled();
		await expect
			.element(page.getByRole('button', { name: /Continue with Instagram/ }))
			.not.toBeInTheDocument();
	} finally {
		edition.remove();
	}
});

it('says on a self-hosted instance which Instagram sign-in is not set up', async () => {
	await openNetwork({ native: true, modes: ['oauth'], available: false });
	await expect
		.element(page.getByRole('button', { name: /Continue with Instagram/ }))
		.toBeDisabled();
});

it('keeps native Instagram sign-in first and all connection choices in view on a small phone', async () => {
	await page.viewport(320, 568);
	try {
		await openNetwork({ native: true });
		const dialog = page.getByRole('dialog', { name: 'Connect Instagram' });
		await expect.element(viaZernio()).toBeVisible();
		await expect
			.element(dialog.getByRole('button', { name: /Continue with Instagram/ }))
			.toHaveFocus();
		await expect
			.element(dialog.getByRole('button', { name: /Continue with Facebook/ }))
			.toBeEnabled();
		const panel = dialog.element();
		expect(panel.scrollHeight).toBeLessThanOrEqual(panel.clientHeight);
		expect(panel.scrollWidth).toBeLessThanOrEqual(panel.clientWidth);
	} finally {
		await page.viewport(1280, 800);
	}
});

it.each([
	{
		platform: 'instagram',
		authMode: 'oauth',
		readiness: 'needs_configuration'
	},
	{ platform: 'linkedin', authMode: 'oauth', readiness: 'disabled' },
	{ platform: 'slack', authMode: 'zernio', readiness: 'healthy' },
	{ platform: 'whatsapp', authMode: 'zernio', readiness: 'healthy' }
])('lets a member sign in to $platform through Zernio without key access', async (network) => {
	const url = 'https://login.example/authorize';
	const post = vi.spyOn(client, 'POST').mockResolvedValue({
		data: { auth_url: url },
		response: new Response()
	});
	const { workspace, onContinue, onConnected } = await openNetwork({
		...network,
		native: network.readiness === 'healthy'
	});
	await expect
		.element(
			page.getByRole('button', {
				name: /Set up Zernio|Manage Zernio|Continue to /
			})
		)
		.not.toBeInTheDocument();
	await viaZernio().click();
	expect(post).toHaveBeenCalledWith(
		'/accounts/zernio/connect',
		expect.objectContaining({
			body: { workspace_id: workspace.id, platform: network.platform }
		})
	);
	await expect
		.poll(() => onContinue.mock.calls)
		.toEqual([
			[
				{
					kind: 'external-oauth',
					url,
					workspaceID: workspace.id
				}
			]
		]);
	expect(onConnected).not.toHaveBeenCalled();
});

it('offers Facebook Login for an Instagram account originally linked that way through Zernio', async () => {
	const { workspace } = await openNetwork();
	const post = vi.spyOn(client, 'POST').mockResolvedValue({
		data: { auth_url: 'https://login.example/' },
		response: new Response()
	});
	await page
		.getByRole('button', { name: 'Use Facebook Login through Zernio' })
		.click({ timeout: 1000 });
	expect(post).toHaveBeenCalledWith(
		'/accounts/zernio/connect',
		expect.objectContaining({
			body: {
				workspace_id: workspace.id,
				platform: 'instagram',
				login_method: 'facebook_login'
			}
		})
	);
});

it.each([
	['linkedin', 'LinkedIn'],
	['tiktok', 'TikTok']
])('offers direct %s sign-in alongside Zernio', async (platform, name) => {
	const { onContinue } = await openNetwork({ platform, native: true });
	await expect.element(viaZernio()).toBeEnabled();
	await page.getByRole('button', { name: 'Continue to ' + name }).click();
	await expect.poll(() => onContinue.mock.calls[0]?.[0].url).toBe('https://native.example/login');
});

it('keeps native Instagram OAuth independent of the Zernio choice', async () => {
	const post = vi.spyOn(client, 'POST').mockRejectedValue(new Error('Unexpected request'));
	const { workspace, onContinue } = await openNetwork({ native: true });
	await page.getByRole('button', { name: /Continue with Instagram/ }).click();
	await expect
		.poll(() => onContinue.mock.calls)
		.toEqual([
			[
				{
					kind: 'external-oauth',
					url: 'https://native.example/login',
					workspaceID: workspace.id
				}
			]
		]);
	expect(client.GET).toHaveBeenCalledWith(
		'/accounts/{platform}/auth-url',
		expect.objectContaining({
			params: {
				path: { platform: 'instagram' },
				query: {
					workspace_id: workspace.id,
					connection_mode: 'instagram_login'
				}
			}
		})
	);
	expect(post).not.toHaveBeenCalled();
});

it('keeps Bluesky on its native app password flow', async () => {
	await openNetwork({
		platform: 'bluesky',
		authMode: 'app_password',
		native: true,
		available: false
	});
	await expect.element(viaZernio()).not.toBeInTheDocument();
	const dialog = page.getByRole('dialog', { name: 'Connect Bluesky' });
	await expect.element(dialog).toBeVisible();
	await expect.element(page.getByLabelText(/App password/i)).toBeVisible();
	// Making the password starts with a press here, not with a search through Bluesky's settings.
	const open = dialog.getByRole('link', { name: 'Open the app password page' });
	await expect.element(open).toHaveAttribute('href', 'https://bsky.app/settings/app-passwords');
	await expect.element(open).toHaveAttribute('target', '_blank');
	// The prominent button is the one to press next: that page first, Connect once both are typed.
	const connect = dialog.getByRole('button', { name: 'Connect', exact: true });
	await expect.element(open).toHaveAttribute('data-action-intent', 'primary');
	await expect.element(connect).toHaveAttribute('data-action-intent', 'ordinary');
	await dialog.getByLabelText(/Handle/i).fill('someone.bsky.social');
	await dialog.getByLabelText(/App password/i).fill('aaaa-bbbb-cccc-dddd');
	await expect.element(open).toHaveAttribute('data-action-intent', 'ordinary');
	await expect.element(connect).toHaveAttribute('data-action-intent', 'primary');
});

it('stops a Bluesky sign-in password before it is sent and says what is needed', async () => {
	const { workspace } = await openNetwork({
		platform: 'bluesky',
		authMode: 'app_password',
		native: true,
		available: false
	});
	const post = vi.spyOn(client, 'POST').mockResolvedValue({
		data: { id: 'saved' },
		response: new Response()
	});
	const dialog = page.getByRole('dialog', { name: 'Connect Bluesky' });
	const connect = dialog.getByRole('button', { name: 'Connect', exact: true });
	await dialog.getByLabelText(/Handle/i).fill('@someone.bsky.social');
	await dialog.getByLabelText(/App password/i).fill('MyLoginPassword1');
	await connect.click();
	await expect
		.element(dialog)
		.toHaveTextContent('This looks like a sign-in password. PostCC needs an app password');
	expect(post).not.toHaveBeenCalled();
	// The message speaks of the button above, so that is the prominent one now.
	const open = dialog.getByRole('link', { name: 'Open the app password page' });
	await expect.element(open).toHaveAttribute('data-action-intent', 'primary');
	await expect.element(connect).toHaveAttribute('data-action-intent', 'ordinary');

	await dialog.getByLabelText(/App password/i).fill(' aaaa-bbbb-cccc-dddd ');
	await connect.click();
	expect(post).toHaveBeenCalledWith('/accounts/bluesky/login', {
		body: {
			workspace_id: workspace.id,
			handle: 'someone.bsky.social',
			app_password: 'aaaa-bbbb-cccc-dddd'
		}
	});
});

it.each([
	['mastodon', 'Connect Mastodon'],
	['pixelfed', 'Connect Pixelfed']
])(
	'asks for the %s server first and says that its sign-in page follows',
	async (platform, name) => {
		await openNetwork({ platform, authMode: 'instance_oauth', native: true, available: false });
		const dialog = page.getByRole('dialog', { name });
		await expect.element(dialog.getByLabelText('Server address')).toBeVisible();
		await expect.element(dialog).toHaveTextContent('Connect opens its sign-in page');
	}
);

it('offers the Discord bot before the webhook when the instance has one', async () => {
	const { workspace, onContinue } = await openNetwork({
		platform: 'discord',
		authMode: 'webhook',
		native: true,
		modes: ['webhook', 'bot'],
		available: false
	});
	const dialog = page.getByRole('dialog', { name: 'Connect Discord', exact: true });
	await expect.element(dialog).toHaveTextContent('Add the PostCC bot to a server you manage.');
	await expect.element(dialog.getByLabelText('Webhook URL')).toBeVisible();
	await dialog.getByRole('button', { name: 'Add the bot to a server' }).click();
	await expect
		.poll(() => onContinue.mock.calls)
		.toEqual([
			[{ kind: 'external-oauth', url: 'https://native.example/login', workspaceID: workspace.id }]
		]);
});

it('says whether Bluesky refused the sign-in or did not answer', async () => {
	await openNetwork({
		platform: 'bluesky',
		authMode: 'app_password',
		native: true,
		available: false
	});
	const dialog = page.getByRole('dialog', { name: 'Connect Bluesky' });
	const answer = (status: number, detail: string) =>
		vi.spyOn(client, 'POST').mockResolvedValue({
			error: { status, detail },
			response: new Response(null, { status })
		});
	await dialog.getByLabelText(/Handle/i).fill('someone.bsky.social');
	await dialog.getByLabelText(/App password/i).fill('aaaa-bbbb-cccc-dddd');

	answer(400, 'Bluesky did not accept this handle and app password.');
	await dialog.getByRole('button', { name: 'Connect', exact: true }).click();
	await expect.element(dialog).toHaveTextContent(/did not accept this handle/);

	answer(502, 'the platform did not answer');
	await dialog.getByRole('button', { name: 'Connect', exact: true }).click();
	await expect
		.element(dialog)
		.toHaveTextContent('Bluesky did not answer. Try again in a few minutes.');
	expect(dialog.element().textContent).not.toContain('PostCC ran into');
});

it('rejects unsafe authorization URLs without reflecting provider data', async () => {
	const { onContinue } = await openNetwork();
	vi.spyOn(client, 'POST').mockResolvedValue({
		data: { auth_url: 'javascript:alert("secret")' },
		response: new Response()
	});
	await viaZernio().click();
	await expect
		.element(page.getByTestId('provider-connection-error'))
		.toHaveTextContent(/Couldn’t connect through Zernio/);
	expect(document.body.textContent).not.toContain('secret');
	expect(onContinue).not.toHaveBeenCalled();
});

function renderZernioReturn(query: string) {
	const workspace = setupWorkspace();
	workspaceCtx.currentWorkspace = workspace;
	route.url = new URL(`https://app.example/accounts?${query}`);
	vi.spyOn(client, 'GET').mockResolvedValue({
		data: [],
		response: new Response()
	});
	const post = vi.spyOn(client, 'POST').mockRejectedValue(new Error('Unexpected request'));
	return { post, workspace, renderPage: () => render(AccountsPage) };
}

it('clears provider data before completing and opens the composer only with server IDs', async () => {
	const { post, workspace, renderPage } = renderZernioReturn(
		'zernio_state=opaque&connected=true&connectionId=remote&account_id=fake&account_ids=fake&workspace_id=other&username=private#profile'
	);
	const accountURLs: string[] = [];
	post.mockImplementation(async () => {
		accountURLs.push((route.shallow?.url ?? route.url).href);
		return {
			data: {
				workspace_id: workspace.id,
				account_ids: ['saved'],
				open_fresh_composer: true
			},
			response: new Response()
		};
	});
	renderPage();
	await expect.poll(() => navigate.mock.calls.length).toBe(2);
	expect(accountURLs).toEqual(['https://app.example/accounts']);
	expect(navigate).toHaveBeenNthCalledWith(1, '/accounts', {
		shallow: true,
		replace: true
	});
	expect(post).toHaveBeenCalledWith(
		'/accounts/zernio/complete',
		expect.objectContaining({ body: { state: 'opaque' } })
	);
	expect(route.url.searchParams.get('workspace_id')).toBe(workspace.id);
	expect(route.url.searchParams.get('account_ids')).toBe('saved');
});

it.each([
	['zernio_state=opaque&error=access_denied&error_description=private', /Nothing was connected/],
	['connected=true&connectionId=private&account_id=fake', /Couldn’t connect through Zernio/],
	['zernio_state=&connected=true&connectionId=private', /Couldn’t connect through Zernio/],
	['zernio_state=opaque&zernio_state=private', /Couldn’t connect through Zernio/]
] as const)(
	'discards failed and ambiguous callbacks without posting %s',
	async (query, message) => {
		const { post, renderPage } = renderZernioReturn(query);
		renderPage();
		await expect.element(page.getByText(message)).toBeVisible();
		expect(document.body.textContent).not.toContain('private');
		expect((route.shallow?.url ?? route.url).href).toBe('https://app.example/accounts');
		expect(post).not.toHaveBeenCalled();
	}
);

it('retries a pending connection and ignores the callback’s request for a new composer', async () => {
	const { post, workspace, renderPage } = renderZernioReturn(
		'zernio_state=opaque&open_fresh_composer=true'
	);
	post
		.mockResolvedValueOnce({
			error: { code: 'zernio_pending' },
			response: new Response(null, { status: 409 })
		})
		.mockResolvedValueOnce({
			data: {
				workspace_id: workspace.id,
				account_ids: ['saved'],
				open_fresh_composer: false
			},
			response: new Response()
		});
	renderPage();
	await expect.element(page.getByText('Account connected through Zernio.')).toBeVisible();
	expect(post).toHaveBeenCalledTimes(2);
	expect((route.shallow?.url ?? route.url).href).toBe('https://app.example/accounts');
});

it('rechecks the original pending connection without opening another login', async () => {
	const { post, workspace, renderPage } = renderZernioReturn('zernio_state=opaque');
	post.mockResolvedValue({
		error: { code: 'zernio_pending' },
		response: new Response(null, { status: 409 })
	});
	renderPage();
	const retry = page.getByRole('button', { name: 'Try again' });
	await expect.element(retry, { timeout: 4500 }).toBeVisible();
	post.mockResolvedValueOnce({
		data: { workspace_id: workspace.id, account_ids: ['saved'] },
		response: new Response()
	});
	await retry.click();
	await expect.element(page.getByText('Account connected through Zernio.')).toBeVisible();
	expect(post).toHaveBeenCalledTimes(4);
	expect(post).toHaveBeenLastCalledWith(
		'/accounts/zernio/complete',
		expect.objectContaining({ body: { state: 'opaque' } })
	);
}, 8000);

it('discards the callback when the signed-in session expires during URL cleanup', async () => {
	const { post, renderPage } = renderZernioReturn('zernio_state=opaque');
	navigate.mockImplementationOnce(async (href) => {
		auth.expireSession();
		route.url = new URL(href, route.url);
	});
	try {
		await renderPage();
		expect((route.shallow?.url ?? route.url).href).toBe('https://app.example/accounts');
		expect(post).not.toHaveBeenCalled();
	} finally {
		auth.setUser(null);
	}
});

it('does not retry a rejected connection or display provider details', async () => {
	const { post, renderPage } = renderZernioReturn('zernio_state=opaque&connected=true');
	post.mockResolvedValueOnce({
		error: { code: 'conflict', detail: 'private' },
		response: new Response(null, { status: 409 })
	});
	renderPage();
	await expect.element(page.getByText(/Couldn’t connect through Zernio/)).toBeVisible();
	expect(post).toHaveBeenCalledTimes(1);
	expect(document.body.textContent).not.toContain('private');
});

async function renderZernioAccount(
	instanceAdmin: boolean,
	platform = 'instagram',
	verified = true
) {
	const workspace = setupWorkspace(instanceAdmin);
	const account = {
		id: 'local',
		slug: 'orchard',
		platform,
		account_username: 'orchard',
		publishing_backend: 'zernio',
		capability_checked_at: verified ? '2026-12-10T12:00:00Z' : undefined,
		is_active: true,
		grant_destination_count: 1
	};
	const get = vi.spyOn(client, 'GET').mockImplementation(async (path) => ({
		response: new Response(),
		data:
			path === '/accounts/zernio'
				? {
						configured: true,
						platforms: [platform],
						enabled_platforms: [platform]
					}
				: path === '/accounts'
					? [account]
					: path === '/account-features'
						? [
								{
									feature: 'analytics',
									social_account_id: account.id,
									supported: true,
									availability: 'available',
									stored_exists: false,
									effective_enabled: false
								}
							]
						: [
								{
									platform,
									display_name: platform,
									auth_mode: 'oauth',
									status: 'available',
									configured: true,
									zernio_configured: instanceAdmin,
									zernio_available: true,
									zernio_manage: instanceAdmin
								}
							]
	}));
	const remove = vi.spyOn(client, 'DELETE').mockResolvedValue({
		response: new Response(null, { status: 204 }),
		data: undefined
	});
	render(AccountManagement, {
		workspace,
		workspaces: [workspace],
		links,
		onContinue: vi.fn(),
		onAccountsChanged: vi.fn()
	});
	const card = page.getByTestId('account-card-local');
	await expect
		.element(card)
		.toHaveTextContent(platform === 'x' ? 'X via Zernio' : 'Instagram via Zernio');
	const actions = card.getByRole('button', { name: /Actions for/ });
	return { get, remove, actions, card };
}

it('offers a connection repair only to the instance admin after a Zernio rejection', async () => {
	const { card } = await renderZernioAccount(true, 'instagram', false);
	await expect
		.element(card.getByRole('link', { name: 'Reconnect account' }))
		.toHaveAttribute('href', '/settings?tab=configuration&section=provider-apps');
	await expect
		.element(page.getByRole('button', { name: /Set up Zernio|Manage Zernio/ }))
		.not.toBeInTheDocument();
});

it('tells workspace admins who can restore a rejected connection without exposing key actions', async () => {
	const { card } = await renderZernioAccount(false, 'instagram', false);
	await expect.element(card).toHaveTextContent(/Ask an instance admin to reconnect/);
	await expect
		.element(card.getByRole('link', { name: 'Reconnect account' }))
		.not.toBeInTheDocument();
});

it('lets a workspace admin inspect a Zernio account without disconnecting it', async () => {
	const { actions } = await renderZernioAccount(false);
	await actions.click();
	await expect
		.element(page.getByRole('button', { name: /Set up Zernio|Manage Zernio/ }))
		.not.toBeInTheDocument();
	await expect.element(page.getByRole('menuitem', { name: 'Account details' })).toBeVisible();
	await expect
		.element(page.getByRole('menuitem', { name: /Disconnect|Remove/ }))
		.not.toBeInTheDocument();
});

it('keeps individual Zernio disconnect separate from key removal and native settings', async () => {
	const { get, remove, actions } = await renderZernioAccount(true, 'x');
	await actions.click();
	await expect
		.element(page.getByRole('menuitem', { name: 'Manage X messaging' }))
		.not.toBeInTheDocument();
	await page.getByRole('menuitem', { name: 'Account details' }).click();
	const drawer = page.getByTestId('account-settings-drawer');
	await expect.element(drawer).toBeVisible();
	await expect
		.element(drawer.getByRole('button', { name: /Refresh profile/ }))
		.not.toBeInTheDocument();
	await expect.element(drawer.getByText('Optional features')).toBeVisible();
	await expect.element(drawer.getByText('Analytics', { exact: true })).toBeVisible();
	expect(get).toHaveBeenCalledWith(
		'/account-features',
		expect.objectContaining({
			params: {
				query: {
					workspace_id: 'workspace-google-business',
					account_ids: 'local'
				}
			}
		})
	);
	await drawer.getByRole('button', { name: 'Cancel' }).click();
	await actions.click();
	await page.getByRole('menuitem', { name: 'Disconnect this destination' }).click();
	const confirmation = page.getByRole('dialog', { name: /Disconnect/ });
	await expect.element(confirmation).toHaveTextContent(/keeps its Zernio key/);
	await confirmation.getByRole('button', { name: 'Disconnect this destination' }).click();
	expect(remove).toHaveBeenCalledWith('/accounts/{account_id}', {
		params: { path: { account_id: 'local' } }
	});
});

// A removal deletes what was read from the account on every platform. YouTube's
// also goes with its video links and is revoked at Google. The confirmation
// says which.
it('says what removing an account deletes, and removes nothing until the platform answers', async () => {
	const workspace = setupWorkspace();
	const accounts = [
		{ id: 'channel', platform: 'youtube', account_username: 'Orchard TV' },
		{ id: 'profile', platform: 'linkedin', account_username: 'orchard' }
	].map((account) => ({
		...account,
		slug: account.id,
		capability_checked_at: '2026-12-10T12:00:00Z',
		is_active: true,
		grant_destination_count: 1
	}));
	vi.spyOn(client, 'GET').mockImplementation(async (path) => ({
		response: new Response(),
		data:
			path === '/accounts'
				? accounts
				: path === '/account-features'
					? []
					: accounts.map((account) => ({
							platform: account.platform,
							display_name: account.platform,
							auth_mode: 'oauth',
							status: 'available',
							configured: true
						}))
	}));
	const remove = vi
		.spyOn(client, 'DELETE')
		.mockResolvedValueOnce({
			response: new Response(null, { status: 502 }),
			error: { status: 502, detail: 'failed to revoke provider authorization' }
		})
		.mockResolvedValue({ response: new Response(null, { status: 204 }), data: undefined });
	render(AccountManagement, {
		workspace,
		workspaces: [workspace],
		links,
		onContinue: vi.fn(),
		onAccountsChanged: vi.fn()
	});
	const openRemoval = async (id: string) => {
		await page
			.getByTestId(`account-card-${id}`)
			.getByRole('button', { name: /Actions for/ })
			.click();
		await page.getByRole('menuitem', { name: 'Remove connection' }).click();
		return page.getByRole('dialog', { name: /Remove/ });
	};

	const profile = await openRemoval('profile');
	await expect
		.element(profile)
		.toHaveTextContent(
			'PostCC also deletes what it read from LinkedIn: statistics, comments, messages, imported posts and the account photo.'
		);
	await expect.element(profile).toHaveTextContent('Your posts and their publishing history stay.');
	await expect
		.element(profile)
		.toHaveTextContent(
			'If LinkedIn still lists PostCC as an authorized app, remove it in your LinkedIn settings.'
		);
	await expect.element(profile).not.toHaveTextContent('Google');
	await profile.getByRole('button', { name: 'Cancel' }).click();

	const channel = await openRemoval('channel');
	await expect
		.element(channel)
		.toHaveTextContent(
			'It also revokes the authorization at Google, unless the same Google account is still connected elsewhere in PostCC, and deletes what it read from YouTube'
		);
	await expect.element(channel).toHaveTextContent('Your posts and their publishing history stay.');
	await expect
		.element(channel)
		.toHaveTextContent('Posts scheduled for a disconnected account fail when they are due.');
	await expect.element(channel).not.toHaveTextContent('account photo');
	await expect.element(channel).not.toHaveTextContent('authorized app');

	const confirm = channel.getByRole('button', { name: 'Remove connection' });
	await confirm.click();
	await expect
		.element(channel)
		.toHaveTextContent(
			'YouTube did not answer, so nothing was removed. Try again in a few minutes.'
		);
	await confirm.click();
	await expect.element(channel).not.toBeInTheDocument();
	expect(remove.mock.calls).toEqual([
		['/accounts/{account_id}/grant', { params: { path: { account_id: 'channel' } } }],
		['/accounts/{account_id}/grant', { params: { path: { account_id: 'channel' } } }]
	]);
});

it('connects one Slack channel without reflecting errors containing a bot token', async () => {
	const workspace = setupWorkspace(true);
	const onConnected = vi.fn();
	vi.spyOn(client, 'GET').mockImplementation(async (path) => {
		const response = new Response();
		if (path === '/accounts') return { data: [], response };
		if (path !== '/accounts/providers') throw new Error('Unexpected request');
		return {
			data: [
				{
					platform: 'slack',
					display_name: 'Slack',
					auth_mode: 'bot',
					status: 'available',
					configured: true,
					readiness: { state: 'healthy', connectable: true }
				}
			],
			response
		};
	});
	const post = vi
		.spyOn(client, 'POST')
		.mockRejectedValueOnce(new Error('xoxb-fake'))
		.mockResolvedValueOnce({
			data: {
				account_ids: ['channel-1'],
				workspace_id: workspace.id,
				open_fresh_composer: true
			},
			response: new Response()
		});
	render(AccountManagement, {
		workspace,
		workspaces: [workspace],
		links,
		onContinue: vi.fn(),
		onAccountsChanged: vi.fn(),
		onConnected,
		connectOnly: true
	});
	await page
		.getByTestId('provider-card-slack')
		.getByRole('button', { name: 'Connect', exact: true })
		.click();
	await page.getByLabelText('Channel ID').fill('C0123456789');
	const token = page.getByLabelText('Slack bot token');
	await expect.element(token).toHaveAttribute('type', 'password');
	await token.fill('xoxb-fake');
	const submit = page.getByRole('dialog').getByRole('button', { name: 'Connect', exact: true });
	await submit.click();
	await expect.element(page.getByText(/Check the bot token/)).toBeVisible();
	await expect.element(page.getByText('xoxb-fake')).not.toBeInTheDocument();
	await submit.click();
	expect(post).toHaveBeenLastCalledWith(
		'/accounts/slack/channel',
		expect.objectContaining({
			body: {
				channel_id: 'C0123456789',
				bot_token: 'xoxb-fake',
				workspace_id: workspace.id
			},
			cache: 'no-store'
		})
	);
	await vi.waitFor(() => expect(onConnected).toHaveBeenCalledWith(['channel-1']));
});

it.each([true, false])('gates provider setup by instance role (%s)', async (instanceAdmin) => {
	const workspace = setupWorkspace(instanceAdmin);
	workspaceCtx.currentWorkspace = workspace;
	route.url = new URL('https://app.example/accounts');
	vi.spyOn(client, 'GET').mockImplementation(async (path) => ({
		response: new Response(),
		data:
			path === '/accounts/providers'
				? [
						{
							platform: 'youtube',
							display_name: 'YouTube',
							auth_mode: 'oauth',
							configured: false,
							status: 'needs_setup',
							readiness: {
								state: 'needs_configuration',
								connectable: false,
								action: 'configure'
							}
						}
					]
				: []
	}));

	render(AccountManagement, {
		workspace,
		workspaces: [workspace],
		links,
		onContinue: vi.fn(),
		onAccountsChanged: vi.fn()
	});
	await page.getByText(/Admin setup required/).click();
	const card = page.getByTestId('provider-card-youtube');
	if (instanceAdmin) {
		const setup = card.getByRole('button', { name: 'Set up', exact: true });
		await expect.element(setup).toBeEnabled();
		await setup.click();
		expect(navigate).toHaveBeenCalledWith('/settings?tab=configuration');
	} else {
		await expect.element(card.getByRole('button', { name: 'Ask admin' })).toBeDisabled();
		expect(navigate).not.toHaveBeenCalled();
	}
});

it.each([true, false])(
	'lists common networks first in simple mode and folds the rest (admin %s)',
	async (instanceAdmin) => {
		interfaceMode.set('simple');
		const workspace = setupWorkspace(instanceAdmin);
		workspaceCtx.currentWorkspace = workspace;
		route.url = new URL('https://app.example/accounts');
		const ready = (platform: string) => ({
			platform,
			auth_mode: 'oauth',
			status: 'available',
			configured: true,
			readiness: { state: 'healthy', connectable: true }
		});
		vi.spyOn(client, 'GET').mockImplementation(async (path) => ({
			response: new Response(),
			data:
				path === '/accounts/providers'
					? [
							ready('bluesky'),
							ready('devnull'),
							ready('tiktok'),
							{ ...ready('threads'), status: 'planned' },
							{
								platform: 'youtube',
								auth_mode: 'oauth',
								configured: false,
								status: 'needs_setup',
								readiness: {
									state: 'needs_configuration',
									connectable: false,
									action: 'configure'
								}
							}
						]
					: []
		}));

		render(AccountManagement, {
			workspace,
			workspaces: [workspace],
			links,
			onContinue: vi.fn(),
			onAccountsChanged: vi.fn()
		});
		const common = page.getByTestId('provider-list');
		await expect.element(common.getByTestId('provider-card-tiktok')).toBeVisible();
		const commonCards = common.getByRole('listitem').elements();
		expect(commonCards.map((card) => card.dataset.testid)).toEqual(
			instanceAdmin ? ['provider-card-youtube', 'provider-card-tiktok'] : ['provider-card-tiktok']
		);
		await expect
			.element(common.getByTestId('provider-card-tiktok'))
			.toHaveTextContent("Opens TikTok's sign-in page. Sign in with the account you post from.");
		const unavailable = page.getByTestId('unavailable-provider-list');
		if (instanceAdmin) {
			await expect
				.element(common.getByRole('button', { name: 'Set up', exact: true }))
				.toBeEnabled();
			await expect.element(unavailable).not.toBeInTheDocument();
		} else {
			// A member cannot act on it, so the row gives the reason and no button.
			const youtube = unavailable.getByTestId('provider-card-youtube');
			await expect.element(youtube).toHaveTextContent('Setup required');
			await expect
				.element(youtube)
				.toHaveTextContent('Your instance administrator needs to enable this platform.');
			expect(unavailable.getByRole('button').elements()).toHaveLength(0);
		}
		await page.getByText(/More platforms/).click();
		const more = page.getByTestId('more-provider-list');
		await expect.element(more.getByTestId('provider-card-bluesky')).toBeVisible();
		expect(more.getByRole('listitem').elements()).toHaveLength(1);
		await expect.element(page.getByTestId('provider-card-devnull')).not.toBeInTheDocument();
		await expect.element(page.getByTestId('provider-card-threads')).not.toBeInTheDocument();
		await expect.element(page.getByText(/Admin setup required/)).not.toBeInTheDocument();
	}
);

// On the hosted service a member cannot turn a platform on, so each one that
// cannot be connected says what the service is waiting for.
it('tells a hosted member which platforms are in review and which are not open', async () => {
	const edition = document.createElement('meta');
	edition.name = 'openpost-edition';
	edition.content = 'cloud';
	document.head.append(edition);
	try {
		interfaceMode.set('simple');
		const workspace = setupWorkspace(false);
		workspaceCtx.currentWorkspace = workspace;
		route.url = new URL('https://app.example/accounts');
		const open = (platform: string) => ({
			platform,
			auth_mode: 'token',
			status: 'available',
			configured: true,
			readiness: { state: 'healthy', connectable: true }
		});
		const waiting = (platform: string, state: string, auth_mode = 'oauth') => ({
			platform,
			auth_mode,
			status: 'needs_setup',
			configured: state !== 'needs_configuration',
			readiness: { state, connectable: false }
		});
		vi.spyOn(client, 'GET').mockImplementation(async (path) => ({
			response: new Response(),
			data:
				path === '/accounts/providers'
					? [
							{
								platform: 'youtube',
								auth_mode: 'oauth',
								status: 'available',
								configured: true,
								readiness: { state: 'healthy', connectable: true }
							},
							waiting('tiktok', 'approval_required'),
							waiting('pinterest', 'trial_only'),
							waiting('x', 'needs_configuration'),
							waiting('lemmy', 'needs_configuration'),
							open('pixelfed'),
							open('mastodon'),
							open('bluesky'),
							open('discord'),
							// A bot is not reviewed by its network: what it waits for is the service.
							waiting('telegram', 'approval_required', 'bot')
						]
					: []
		}));

		render(AccountManagement, {
			workspace,
			workspaces: [workspace],
			links,
			onContinue: vi.fn(),
			onAccountsChanged: vi.fn()
		});
		await expect
			.element(page.getByTestId('provider-list').getByTestId('provider-card-youtube'))
			.toHaveTextContent(
				"Opens Google's sign-in page. Use the Google account that has your YouTube channel."
			);
		// Google's warning page is announced before anybody presses Connect.
		await expect
			.element(page.getByTestId('google-review-note'))
			.toHaveTextContent('choose Advanced, then Go to getpostcc.com');
		// The networks that need no review are offered beside YouTube, not folded away.
		const firstList = page.getByTestId('provider-list').getByRole('listitem').elements();
		expect(firstList.map((row) => row.dataset.testid)).toEqual([
			'provider-card-youtube',
			'provider-card-discord',
			'provider-card-bluesky',
			'provider-card-mastodon'
		]);
		const unavailable = page.getByTestId('unavailable-provider-list');
		const pinterest = unavailable.getByTestId('provider-card-pinterest');
		await expect.element(pinterest).toHaveTextContent('In review');
		await expect
			.element(pinterest)
			.toHaveTextContent(
				'Pinterest is still reviewing PostCC. You can connect here once it approves.'
			);
		const x = unavailable.getByTestId('provider-card-x');
		await expect.element(x).toHaveTextContent('Coming later');
		await expect.element(x).not.toHaveTextContent('admin');
		const telegram = unavailable.getByTestId('provider-card-telegram');
		await expect.element(telegram).toHaveTextContent('Coming later');
		await expect.element(telegram).not.toHaveTextContent('review');
		const rows = unavailable.getByRole('listitem').elements();
		// TikTok is not supported there, so nothing says that it will open.
		expect(rows.map((row) => row.dataset.testid)).toEqual([
			'provider-card-x',
			'provider-card-pinterest',
			'provider-card-telegram'
		]);
		expect(unavailable.getByRole('button').elements()).toHaveLength(0);
		await page.getByText(/More platforms/).click();
		// Networks nobody has posted through yet are named there, and cannot be connected.
		const moreList = page.getByTestId('more-provider-list');
		const more = moreList.getByRole('listitem').elements();
		expect(more.map((row) => row.dataset.testid)).toEqual([
			'provider-card-lemmy',
			'provider-card-pixelfed'
		]);
		await expect
			.element(moreList.getByTestId('provider-card-pixelfed'))
			.toHaveTextContent('Coming later');
		expect(moreList.getByRole('button').elements()).toHaveLength(0);

		// Connecting a Mastodon server asks for its address and nothing else:
		// the paste-a-code route is for instances that cannot be sent back to.
		await page
			.getByTestId('provider-list')
			.getByTestId('provider-card-mastodon')
			.getByRole('button', { name: 'Connect' })
			.click();
		const dialog = page.getByRole('dialog');
		await expect.element(dialog).toBeVisible();
		const next = dialog.getByRole('button', { name: /Continue to Mastodon/ });
		if (next.elements().length > 0) await next.click();
		await expect.element(dialog.getByLabelText('Server address')).toBeVisible();
		expect(dialog.getByRole('button', { name: 'Code', exact: true }).elements()).toHaveLength(0);
	} finally {
		edition.remove();
	}
});

it('reconnects a Mastodon account with its server address filled in', async () => {
	const workspace = setupWorkspace();
	workspaceCtx.currentWorkspace = workspace;
	route.url = new URL('https://app.example/accounts');
	const reconnect = { state: 'reconnect_required', publishable: false };
	vi.spyOn(client, 'GET').mockImplementation(async (path) => {
		const response = new Response();
		if (path === '/accounts') {
			return {
				data: [
					{
						id: 'lin',
						slug: 'lin',
						platform: 'mastodon',
						account_username: 'lin',
						instance_url: 'https://mastodon.example',
						is_active: true,
						grant_destination_count: 1
					}
				],
				response
			};
		}
		if (path === '/accounts/providers') {
			return {
				data: [
					{
						platform: 'mastodon',
						display_name: 'Mastodon',
						auth_mode: 'oauth',
						status: 'available',
						configured: true,
						readiness: { state: 'healthy', connectable: true }
					}
				],
				response
			};
		}
		if (path === '/provider-readiness') {
			return {
				data: {
					providers: [
						{
							profiles: [{ social_account_id: 'lin', immediate: reconnect, scheduled: reconnect }]
						}
					]
				},
				response
			};
		}
		return { data: [], response };
	});

	render(AccountManagement, {
		workspace,
		workspaces: [workspace],
		links,
		onContinue: vi.fn(),
		onAccountsChanged: vi.fn()
	});

	await page.getByRole('button', { name: 'Reconnect account' }).click();
	const dialog = page.getByRole('dialog');
	await expect.element(dialog.getByLabelText('Server address')).toHaveValue('mastodon.example');
});

// PostCC: a team that has connected every account its plan includes is told
// before it tries, and cannot start adding one. Room for another reopens the list.
it('says when the plan has no room for another account and stops new connections', async () => {
	const workspace = setupWorkspace();
	workspaceCtx.currentWorkspace = workspace;
	route.url = new URL('https://app.example/accounts');
	const accounts = ['channel', 'profile'].map((id) => ({
		id,
		slug: id,
		platform: id === 'channel' ? 'youtube' : 'linkedin',
		account_username: id,
		capability_checked_at: '2026-12-10T12:00:00Z',
		is_active: true,
		grant_destination_count: 1,
		paused_by_plan: false
	}));
	let limit = 2;
	vi.spyOn(client, 'GET').mockImplementation(async (path) => {
		const response = new Response();
		if (path === '/accounts') return { data: [...accounts], response };
		if (path === '/accounts/providers') {
			return {
				data: [
					{
						platform: 'bluesky',
						display_name: 'Bluesky',
						auth_mode: 'app_password',
						status: 'available',
						configured: true,
						readiness: { state: 'healthy', connectable: true }
					}
				],
				response
			};
		}
		if (path === '/workspaces/{id}/allowance') {
			return {
				data: {
					plan_id: 'free',
					subscription_required: false,
					renews_at: '2027-01-01T00:00:00Z',
					published_video_days: 30,
					items: [
						{ key: 'social_accounts', unlimited: false, limit, granted: 1, used: 2, queued: 0 }
					]
				},
				response
			};
		}
		if (path === '/workspaces/{id}/starter-tasks') {
			return {
				data: {
					rewards: true,
					day: 3,
					tasks: [
						{
							key: 'second_platform',
							state: 'open',
							unlock_day: 5,
							rewarded: false,
							reward_pending: false,
							reward: { limit_key: 'social_accounts', amount: 1 }
						}
					]
				},
				response
			};
		}
		return { data: [], response };
	});

	render(AccountManagement, {
		workspace,
		workspaces: [workspace],
		links,
		onContinue: vi.fn(),
		onAccountsChanged: vi.fn()
	});

	const notice = page.getByTestId('account-limit-notice');
	await expect
		.element(notice)
		.toHaveTextContent(
			/This team has 2 accounts connected; its plan includes 2\.\s*Finish the starter tasks on Home to connect more, or remove an account you no longer use\.\s*An account that stopped working can still be reconnected\./
		);
	await expect.element(notice.getByRole('link', { name: 'See the tasks' })).toBeVisible();
	const connect = page
		.getByTestId('provider-card-bluesky')
		.getByRole('button', { name: 'Connect', exact: true });
	await expect.element(connect).toBeDisabled();

	// A reward or a removed account makes room: the notice goes and the list opens.
	limit = 3;
	await queryClient.invalidateQueries({ queryKey: ['workspace-allowance', workspace.id] });
	await expect.element(notice).not.toBeInTheDocument();
	await expect.element(connect).toBeEnabled();

	// A smaller plan pauses the account connected last, and the page says which.
	limit = 1;
	accounts[1] = { ...accounts[1], paused_by_plan: true };
	await queryClient.invalidateQueries({ queryKey: ['workspace-allowance', workspace.id] });
	await queryClient.invalidateQueries({ queryKey: openPostQueryKeys.accounts(workspace.id) });
	await expect
		.element(page.getByTestId('account-limit-paused'))
		.toHaveTextContent('Paused accounts: 1, the ones connected last.');
	await expect
		.element(page.getByTestId('account-card-profile').getByTestId('account-paused-by-plan'))
		.toHaveTextContent('Paused');
	expect(
		page.getByTestId('account-card-channel').getByTestId('account-paused-by-plan').elements()
	).toHaveLength(0);
});
