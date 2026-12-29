import type { ProviderInfo, SocialAccount } from '#lib/api/client.ts';
import { isHostedEdition } from '#lib/hosted-edition.ts';
import { m } from '#lib/paraglide/messages.js';
import {
	presentProviderReadiness,
	type ProviderReadinessPresentation
} from '#lib/provider-readiness.ts';
import {
	formatAccountPlatformLabel,
	formatSocialAccountName,
	getPlatformName
} from '#lib/utils.ts';

export type ProviderEntry = ProviderInfo;

export function isConnectorProvider(provider: ProviderEntry): boolean {
	return provider.auth_mode === 'preconfigured' && Boolean(provider.installation_id);
}

export function accountDisplayName(account: SocialAccount): string {
	const displayName = formatSocialAccountName(
		account.account_username,
		account.platform,
		account.alias
	);
	if (displayName) return displayName;
	if (account.instance_url) return account.instance_url.replace('https://', '');
	return account.account_id || account.platform;
}

export function accountSoftwareName(account: SocialAccount): string {
	const software = account.fediverse_software?.trim() ?? '';
	if (!software || software === account.platform) return '';
	return getPlatformName(software);
}

export function destinationPlatformName(
	account: Pick<SocialAccount, 'platform' | 'publishing_backend'>
): string {
	const platform = getPlatformName(account.platform);
	return account.publishing_backend === 'zernio'
		? m.accounts_zernio_platform({ platform })
		: platform;
}

export function destinationAccountLabel(
	account: Pick<
		SocialAccount,
		'account_username' | 'platform' | 'slug' | 'account_id' | 'publishing_backend'
	>
): string {
	return formatAccountPlatformLabel(
		formatSocialAccountName(account.account_username, account.platform) ||
			account.slug ||
			account.account_id ||
			'',
		destinationPlatformName(account)
	);
}

export function accountPlatformName(account: SocialAccount, entries: ProviderEntry[]): string {
	if (account.publishing_backend === 'zernio') return destinationPlatformName(account);
	const softwareName = accountSoftwareName(account);
	if (softwareName) return softwareName;
	const provider = entries.find(
		(entry) =>
			(entry.installation_id && entry.installation_id === account.provider_installation_id) ||
			(!entry.installation_id && entry.platform === account.platform)
	);
	return provider ? providerTitle(provider) : getPlatformName(account.platform);
}

export function accountContextLabel(account: SocialAccount, entries: ProviderEntry[]): string {
	return formatAccountPlatformLabel(
		accountDisplayName(account),
		accountPlatformName(account, entries)
	);
}

export function accountSlug(account: SocialAccount): string {
	return account.slug || account.account_username || account.account_id || account.platform;
}

export const INSTANCE_PLATFORMS = new Set(['mastodon', 'pixelfed', 'peertube', 'lemmy', 'piefed']);

export function accountServer(account: SocialAccount): string {
	if (!INSTANCE_PLATFORMS.has(account.platform) || !account.instance_url) return '';
	try {
		return new URL(account.instance_url).host;
	} catch {
		return account.instance_url.replace(/^https?:\/\//, '').replace(/\/$/, '');
	}
}

export function accountKindLabel(account: SocialAccount): string {
	const label = account.account_kind?.replaceAll('_', ' ').trim() ?? '';
	return label ? label[0].toUpperCase() + label.slice(1) : '';
}

export function providerTitle(provider: ProviderEntry): string {
	return provider.display_name || getPlatformName(provider.platform);
}

export function providerDescription(provider: ProviderEntry): string {
	switch (provider.platform) {
		case 'mastodon':
			return m.accounts_provider_custom_mastodon();
		case 'pixelfed':
			return m.accounts_provider_custom_pixelfed();
		case 'x':
			return m.accounts_provider_x();
		case 'threads':
			return m.accounts_provider_threads();
		case 'bluesky':
			return m.accounts_provider_bluesky();
		case 'slack':
			return m.accounts_provider_slack();
		case 'discord':
			return m.accounts_provider_discord();
		case 'linkedin':
			return m.accounts_provider_linkedin();
		case 'instagram':
			return m.accounts_provider_instagram();
		case 'facebook':
			return m.accounts_provider_facebook();
		case 'youtube':
			return m.accounts_provider_youtube();
		case 'peertube':
			return m.accounts_provider_peertube();
		case 'lemmy':
			return m.accounts_provider_lemmy();
		case 'piefed':
			return m.accounts_provider_piefed();
		case 'devnull':
			return m.accounts_provider_devnull();
		case 'tiktok':
			return m.accounts_provider_tiktok();
		default:
			return provider.description || m.common_connect_an_account();
	}
}

/**
 * How a platform is connected and what that needs, in one line. Each says its own
 * way: some open their sign-in page, others are filled in here.
 */
export function providerConnectHint(provider: ProviderEntry): string {
	switch (provider.platform) {
		case 'youtube':
			return m.accounts_connects_youtube();
		case 'instagram':
			return m.accounts_connects_instagram();
		case 'facebook':
			return m.accounts_connects_facebook();
		case 'bluesky':
			return m.accounts_connects_bluesky();
		case 'telegram':
			return m.accounts_hint_telegram();
		case 'discord':
			return provider.configured_connection_modes?.includes('bot')
				? m.accounts_connects_discord()
				: m.accounts_connects_discord_webhook();
		case 'mastodon':
		case 'pixelfed':
			return m.accounts_connects_instance();
		case 'peertube':
		case 'lemmy':
		case 'piefed':
			return m.accounts_connects_server_login();
		case 'dribbble':
			return m.accounts_connects_dribbble();
		case 'kick':
		case 'twitch':
			return m.accounts_connects_live_chat({ platform: providerTitle(provider) });
		case 'tumblr':
			return m.accounts_connects_tumblr();
		case 'whop':
			return m.accounts_connects_whop();
		default:
			return provider.auth_mode === 'oauth'
				? m.accounts_connects_sign_in({ platform: providerTitle(provider) })
				: '';
	}
}

// The platforms the hosted service lets customers connect once their setup is
// complete. Every other one stays closed there, however its readiness reads.
// One that no real post has gone out through yet is also named in
// hostedUnsupported below and in OPENPOST_LIMITED_PROVIDERS, which keep it to
// the accounts that try it out.
const hostedPlatforms = new Set([
	'bluesky',
	'discord',
	'dribbble',
	'facebook',
	'instagram',
	'kick',
	'linkedin',
	'mastodon',
	'pinterest',
	'telegram',
	'threads',
	'tiktok',
	'tumblr',
	'twitch',
	'whop',
	'x',
	'youtube'
]);

/** The networks most people publish to, in the order every list shows them. */
export const COMMON_PLATFORMS = ['youtube', 'tiktok', 'instagram', 'facebook', 'x'];
/** Networks the hosted service names while they are not open yet. */
export const HOSTED_NAMED_PLATFORMS = [
	...COMMON_PLATFORMS,
	'threads',
	'linkedin',
	'pinterest',
	'telegram'
];
/**
 * The hosted service opens a fixed set of networks. The ones that need no review
 * (Telegram, Discord, Bluesky, Mastodon) work from the first day, so they belong
 * in the first list instead of folded under More platforms.
 */
export const HOSTED_FIRST_PLATFORMS = [...HOSTED_NAMED_PLATFORMS, 'discord', 'bluesky', 'mastodon'];

export function providerIsClosed(provider: ProviderEntry, hosted: boolean): boolean {
	return providerNeedsAdminSetup(provider) || (hosted && !hostedPlatforms.has(provider.platform));
}

// Platforms the hosted service does not support now: the website does not list
// them (CHANNELS in apps/site/src/content.mjs), and the MCP catalogue leaves the
// same ones out (hostedUnsupported in mcp_workspace_tools.go). Naming one as
// closed would promise that waiting helps. Take a name out once a real post has
// gone out through it and the platform is open to everybody.
const hostedUnsupported = new Set(['dribbble', 'kick', 'tiktok', 'tumblr', 'twitch', 'whop']);

/** Whether the hosted service does not support this platform now. */
export function platformIsUnsupported(platform: string, hosted: boolean): boolean {
	return hosted && hostedUnsupported.has(platform);
}

/**
 * Whether a list of platforms leaves this one out. Somebody it is open to, such
 * as the platform's own reviewer, still finds it among those to connect.
 */
export function providerIsLeftOut(provider: ProviderEntry, hosted: boolean): boolean {
	return platformIsUnsupported(provider.platform, hosted) && providerIsClosed(provider, hosted);
}

export type ProviderUnavailability = { label: string; note: string };

// What the hosted service itself has to settle before a platform can be
// connected or published to. A customer cannot act on any of it, so there it
// is not put as a job for an administrator.
const serviceSideStates = new Set([
	'disabled',
	'needs_configuration',
	'approval_required',
	'trial_only',
	'certification_required',
	'expired_proof'
]);

/**
 * Why a member cannot connect a platform yet. On the hosted service nobody
 * reading this can change it, so it says what the service is waiting for; on a
 * self-hosted instance the admin can.
 */
export function providerUnavailability(
	provider: ProviderEntry,
	hosted: boolean
): ProviderUnavailability {
	const platform = providerTitle(provider);
	const state = providerReadiness(provider).state;
	if (hosted && (serviceSideStates.has(state) || !hostedPlatforms.has(provider.platform))) {
		// Only a network that reviews the apps signing people in has a review
		// to wait for. A bot or a webhook waits for the service's own checks.
		const inReview =
			provider.auth_mode === 'oauth' && (state === 'approval_required' || state === 'trial_only');
		return inReview
			? {
					label: m.accounts_provider_in_review(),
					note: m.accounts_provider_in_review_note({ platform })
				}
			: {
					label: m.accounts_provider_not_open(),
					note: m.accounts_provider_not_open_note({ platform })
				};
	}
	if (state === 'needs_configuration') {
		return {
			label: m.provider_readiness_label_needs_configuration(),
			note: m.accounts_provider_admin_enable()
		};
	}
	return { label: providerStatusLabel(provider), note: providerReadinessMessage(provider) };
}

export function providerReadiness(provider: ProviderEntry): ProviderReadinessPresentation {
	return presentProviderReadiness(provider.readiness, 'connect');
}

export function providerStatusLabel(provider: ProviderEntry): string {
	if (isConnectorProvider(provider) && providerCanConnect(provider)) {
		return m.accounts_custom_connector();
	}
	if (provider.status === 'planned') return m.accounts_provider_planned();
	switch (providerReadiness(provider).state) {
		case 'unsupported':
			return m.provider_readiness_label_unsupported();
		case 'disabled':
			return m.provider_readiness_label_disabled();
		case 'needs_configuration':
			return m.provider_readiness_label_needs_configuration();
		case 'reconnect_required':
			return m.common_reconnect_required();
		case 'degraded':
			return m.provider_readiness_label_degraded();
		case 'approval_required':
			return m.provider_readiness_label_approval_required();
		case 'trial_only':
			return m.provider_readiness_label_trial_only();
		case 'policy_restricted':
			return m.provider_readiness_label_policy_restricted();
		case 'certification_required':
			return m.provider_readiness_label_certification_required();
		case 'expired_proof':
			return m.provider_readiness_label_expired_proof();
		case 'healthy':
		default:
			return '';
	}
}

export function providerStatusClass(provider: ProviderEntry): string {
	if (isConnectorProvider(provider)) {
		return 'border-border bg-muted text-muted-foreground';
	}
	if (provider.status === 'planned') {
		return 'border-blue-500/20 bg-blue-500/10 text-blue-700 dark:text-blue-300';
	}
	switch (providerReadiness(provider).tone) {
		case 'warning':
			return 'border-amber-500/20 bg-amber-500/10 text-amber-700 dark:text-amber-300';
		case 'error':
			return 'border-destructive/20 bg-destructive/10 text-destructive';
		case 'neutral':
		default:
			return 'border-blue-500/20 bg-blue-500/10 text-blue-700 dark:text-blue-300';
	}
}

export function readinessStateMessage(
	state: string,
	platform: string,
	hosted = isHostedEdition()
): string {
	if (hosted && serviceSideStates.has(state)) {
		return m.provider_readiness_hosted_unavailable({ platform });
	}
	switch (state) {
		case 'unsupported':
			return m.provider_readiness_unsupported({ platform });
		case 'disabled':
			return m.provider_readiness_disabled({ platform });
		case 'needs_configuration':
			return m.provider_readiness_needs_configuration({ platform });
		case 'reconnect_required':
			return m.provider_readiness_reconnect_required({ platform });
		case 'degraded':
			return m.provider_readiness_degraded({ platform });
		case 'approval_required':
			return m.provider_readiness_approval_required({ platform });
		case 'trial_only':
			return m.provider_readiness_trial_only({ platform });
		case 'policy_restricted':
			return m.provider_readiness_policy_restricted({ platform });
		case 'certification_required':
			return m.provider_readiness_certification_required({ platform });
		case 'expired_proof':
			return m.provider_readiness_expired_proof({ platform });
		case 'healthy':
		default:
			return '';
	}
}

export function providerReadinessMessage(provider: ProviderEntry): string {
	return readinessStateMessage(providerReadiness(provider).state, providerTitle(provider));
}

export function providerHasNativeConnection(provider: ProviderEntry): boolean {
	return (
		provider.auth_mode !== 'zernio' &&
		provider.status !== 'planned' &&
		provider.configured &&
		providerReadiness(provider).canProceed
	);
}

export function providerCanConnect(provider: ProviderEntry): boolean {
	return provider.zernio_available === true || providerHasNativeConnection(provider);
}

export function providerNeedsAdminSetup(provider: ProviderEntry): boolean {
	if (provider.zernio_available) return false;
	if (provider.status === 'planned') return true;
	const action = providerReadiness(provider).action;
	return action === 'configure' || action === 'contact_admin';
}
