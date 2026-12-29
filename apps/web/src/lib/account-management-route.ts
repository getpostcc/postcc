import type { components } from '#lib/api/types.js';
import type {
	AccountManagementContinuation,
	AccountManagementFeedback
} from '#lib/account-management.ts';
import { isHostedEdition } from '#lib/hosted-edition.ts';
import { m } from '#lib/paraglide/messages.js';

export type AccountManagementURLFeedback = {
	kind:
		| 'oauth_cancelled'
		| 'oauth_failed'
		| 'oauth_incomplete'
		| 'zernio_failed'
		| 'facebook_no_pages'
		| 'instagram_no_page_linked_account'
		| 'youtube_no_channel'
		| 'dribbble_cannot_upload'
		| 'token_exchange_failed'
		| 'profile_fetch_failed'
		| 'account_selection_failed'
		| 'account_save_failed';
	diagnostic?: string;
};

// Mirrors the server's typed HTTP diagnostic grammar. Callback URLs are
// user-editable, so never display arbitrary provider text from a query string.
const oauthDiagnostic =
	/^HTTP [45]\d{2}(?:; code=[A-Za-z0-9_.:-]{1,96})?(?:; subcode=[A-Za-z0-9_.:-]{1,96})?(?:; trace=[A-Za-z0-9_.:-]{1,96})?(?:; step=[a-z_]{1,40})?$/;

const profileDiagnostics = new Set([
	'profile=invalid_response',
	'profile=invalid_user_id',
	'profile=professional_account_required'
]);

export interface AccountManagementURLState {
	feedback: AccountManagementURLFeedback | null;
	workspaceID: string;
	cleanHref: string;
	zernioState?: string;
}

export function isZernioCallback(params: Pick<URLSearchParams, 'has'>): boolean {
	return params.has('zernio_state') || params.has('connectionId') || params.has('connected');
}

export function interpretAccountManagementURL(url: URL): AccountManagementURLState {
	const params = new URLSearchParams(url.searchParams);
	// A Zernio return may contain profile data and arbitrary provider fields.
	// Only the opaque OpenPost state participates in completing the connection.
	if (isZernioCallback(params)) {
		const states = params.getAll('zernio_state');
		const state = states.length === 1 ? states[0] : '';
		const cancelled = ['access_denied', 'cancelled', 'canceled'].includes(
			params.get('error') ?? ''
		);
		const failed = !state.trim() || params.has('error') || params.get('connected') === 'false';
		return {
			feedback: failed ? { kind: cancelled ? 'oauth_cancelled' : 'zernio_failed' } : null,
			workspaceID: '',
			cleanHref: url.pathname,
			zernioState: failed ? '' : state
		};
	}
	const oauthStatus = params.get('oauth_status');
	const oauthReason = params.get('oauth_reason');
	const hasLegacyError = params.has('error');
	const workspaceID = params.get('workspace_id') ?? '';
	let feedback: AccountManagementURLFeedback | null = null;

	if (oauthStatus === 'failed' && oauthReason === 'facebook_no_pages') {
		feedback = { kind: 'facebook_no_pages' };
	} else if (oauthStatus === 'failed' && oauthReason === 'instagram_no_page_linked_account') {
		feedback = { kind: 'instagram_no_page_linked_account' };
	} else if (oauthStatus === 'failed' && oauthReason === 'youtube_no_channel') {
		feedback = { kind: 'youtube_no_channel' };
	} else if (oauthStatus === 'failed' && oauthReason === 'dribbble_cannot_upload') {
		feedback = { kind: 'dribbble_cannot_upload' };
	} else if (
		oauthStatus === 'failed' &&
		(oauthReason === 'token_exchange_failed' ||
			oauthReason === 'profile_fetch_failed' ||
			oauthReason === 'account_selection_failed' ||
			oauthReason === 'account_save_failed')
	) {
		feedback = { kind: oauthReason };
	} else if (oauthStatus === 'cancelled') feedback = { kind: 'oauth_cancelled' };
	else if (oauthStatus === 'incomplete') feedback = { kind: 'oauth_incomplete' };
	else if (oauthStatus) feedback = { kind: 'oauth_failed' };
	else if (hasLegacyError) feedback = { kind: 'oauth_failed' };

	if (feedback) {
		const diagnostic = params.get('oauth_diagnostic');
		if (
			oauthStatus === 'failed' &&
			diagnostic &&
			(oauthDiagnostic.test(diagnostic) || profileDiagnostics.has(diagnostic))
		) {
			feedback.diagnostic = diagnostic;
		}
		params.delete('oauth_status');
		params.delete('oauth_reason');
		params.delete('oauth_diagnostic');
		params.delete('workspace_id');
		params.delete('error');
	}

	const search = params.toString();
	return {
		feedback,
		workspaceID: feedback ? workspaceID : '',
		cleanHref: `${url.pathname}${search ? `?${search}` : ''}${url.hash}`
	};
}

export function presentAccountManagementFeedback(
	value: AccountManagementURLFeedback | null
): AccountManagementFeedback | null {
	if (!value) return null;
	if (value.kind === 'oauth_cancelled') {
		return { tone: 'info', message: m.accounts_oauth_cancelled() };
	}
	// Whoever runs their own instance can check the platform app; a customer cannot.
	const setupMessages = isHostedEdition()
		? {
				token_exchange_failed: m.accounts_oauth_failed,
				profile_fetch_failed: m.accounts_oauth_failed,
				account_selection_failed: m.accounts_oauth_failed
			}
		: {
				token_exchange_failed: m.accounts_oauth_token_exchange_failed,
				profile_fetch_failed: m.accounts_oauth_profile_fetch_failed,
				account_selection_failed: m.accounts_oauth_account_selection_failed
			};
	const messages = {
		...setupMessages,
		oauth_failed: m.accounts_oauth_failed,
		oauth_incomplete: m.accounts_oauth_incomplete,
		zernio_failed: m.accounts_zernio_connect_failed,
		facebook_no_pages: m.accounts_oauth_facebook_no_pages,
		instagram_no_page_linked_account: m.accounts_oauth_instagram_no_page_linked_account,
		youtube_no_channel: m.accounts_oauth_youtube_no_channel,
		dribbble_cannot_upload: m.accounts_oauth_dribbble_cannot_upload,
		account_save_failed: m.accounts_oauth_account_save_failed
	};
	const message = messages[value.kind]();
	return { tone: 'error', message: value.diagnostic ? `${message} ${value.diagnostic}.` : message };
}

/** The one-time value the server put in an authorization address. */
function authorizationState(continuation: AccountManagementContinuation): string {
	if (continuation.kind !== 'external-oauth' || !continuation.fediverse) return '';
	try {
		return new URL(continuation.url).searchParams.get('state') ?? '';
	} catch {
		return '';
	}
}

export function rememberAccountManagementContinuation(continuation: AccountManagementContinuation) {
	if (!('localStorage' in globalThis)) return;
	try {
		// Forgotten first, so a value left by an earlier attempt never vouches for this one.
		globalThis.localStorage.removeItem('oauth_fediverse_state');
		const state = authorizationState(continuation);
		if (state) globalThis.localStorage.setItem('oauth_fediverse_state', state);
		globalThis.localStorage.setItem('oauth_workspace_id', continuation.workspaceID);
		const fediverse = continuation.fediverse;
		if (fediverse?.instanceURL) {
			globalThis.localStorage.setItem('oauth_fediverse_provider', fediverse.provider);
			globalThis.localStorage.setItem('oauth_fediverse_instance_url', fediverse.instanceURL);
			globalThis.localStorage.removeItem('oauth_fediverse_server');
		} else if (fediverse?.serverName) {
			globalThis.localStorage.setItem('oauth_fediverse_provider', fediverse.provider);
			globalThis.localStorage.setItem('oauth_fediverse_server', fediverse.serverName);
			globalThis.localStorage.removeItem('oauth_fediverse_instance_url');
		}
		// Legacy Mastodon-only keys are left in place for callbacks already in flight.
	} catch {
		// Storage may be unavailable in hardened browser contexts; continuation is best-effort.
	}
}

export function accountManagementReturnHref(
	feedback?: 'failed' | 'cancelled' | 'incomplete',
	workspaceID = ''
): string {
	const params = new URLSearchParams();
	params.set('tab', 'accounts');
	if (feedback) params.set('oauth_status', feedback);
	if (workspaceID) params.set('workspace_id', workspaceID);
	const query = params.toString();
	return `/settings${query ? `?${query}` : ''}`;
}

export function clearAccountManagementContinuation() {
	if (!('localStorage' in globalThis)) return;
	try {
		globalThis.localStorage.removeItem('oauth_workspace_id');
		globalThis.localStorage.removeItem('oauth_mastodon_server');
		globalThis.localStorage.removeItem('oauth_mastodon_instance_url');
		globalThis.localStorage.removeItem('oauth_fediverse_provider');
		globalThis.localStorage.removeItem('oauth_fediverse_server');
		globalThis.localStorage.removeItem('oauth_fediverse_instance_url');
		globalThis.localStorage.removeItem('oauth_fediverse_state');
	} catch {
		// Storage may be unavailable in hardened browser contexts; clearing is best-effort.
	}
}

export type FediverseCodeContinuation = {
	provider: 'mastodon' | 'pixelfed';
	serverName: string;
	instanceURL: string;
	/** Set only while this browser waits for the authorization it started. */
	state: string;
};

export function readFediverseCodeContinuation():
	| (FediverseCodeContinuation & {
			workspaceID: string;
	  })
	| null {
	if (!('localStorage' in globalThis)) return null;
	try {
		const workspaceID = globalThis.localStorage.getItem('oauth_workspace_id') ?? '';
		const provider =
			globalThis.localStorage.getItem('oauth_fediverse_provider') ??
			(globalThis.localStorage.getItem('oauth_mastodon_server') ||
			globalThis.localStorage.getItem('oauth_mastodon_instance_url')
				? 'mastodon'
				: '');
		const serverName =
			globalThis.localStorage.getItem('oauth_fediverse_server') ??
			globalThis.localStorage.getItem('oauth_mastodon_server') ??
			'';
		const instanceURL =
			globalThis.localStorage.getItem('oauth_fediverse_instance_url') ??
			globalThis.localStorage.getItem('oauth_mastodon_instance_url') ??
			'';
		const state = globalThis.localStorage.getItem('oauth_fediverse_state') ?? '';
		if (provider !== 'mastodon' && provider !== 'pixelfed') return null;
		return { provider, workspaceID, serverName, instanceURL, state };
	} catch {
		return null;
	}
}

export function accountConnectionHref(
	connection: components['schemas']['AccountConnectionResponse']
): string {
	if (!connection.open_fresh_composer) return accountManagementReturnHref();
	const params = new URLSearchParams({
		workspace_id: connection.workspace_id,
		account_ids: (connection.account_ids ?? []).join(',')
	});
	return `/?${params}`;
}
