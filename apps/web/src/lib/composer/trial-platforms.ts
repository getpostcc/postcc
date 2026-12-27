// Try before connecting. A Workspace without any account can still make a
// post: the author marks the platforms it is meant for and previews it there
// under a sample account. The choice is a note on this device; the saved
// draft has no destinations until real accounts are connected and picked.
import type { ProviderInfo, SocialAccount } from '#lib/api/client.ts';
import {
	HOSTED_FIRST_PLATFORMS,
	isConnectorProvider,
	platformIsUnsupported,
	providerIsClosed,
	providerIsLeftOut,
	providerUnavailability
} from '#lib/components/account-presentation.ts';
import { readLocalStorage, writeLocalStorage } from '#lib/safe-storage.ts';

/** Platforms offered before any account is connected, in display order. */
export const TRIAL_PLATFORMS = [
	'youtube',
	'tiktok',
	'instagram',
	'facebook',
	'x',
	'threads',
	'linkedin',
	'bluesky'
] as const;

/** Every platform a trial can be marked for, in display order. */
const KNOWN_PLATFORMS = [...new Set<string>([...TRIAL_PLATFORMS, ...HOSTED_FIRST_PLATFORMS])];

/** One platform of the list; `closed` says why it cannot be connected yet. */
export type TrialPlatform = { key: string; closed: string };

/**
 * The list before any account is connected. The hosted service puts what can be
 * connected now first and names the rest as closed, by the same judgement as the
 * window that connects an account. A self-hosted instance lists every platform,
 * and so does the hosted service, but for those it does not support, while its
 * answer is missing.
 */
export function trialPlatformList(
	providers: readonly ProviderInfo[] | undefined,
	hosted: boolean
): TrialPlatform[] {
	if (!hosted || !providers)
		return TRIAL_PLATFORMS.filter((platform) => !platformIsUnsupported(platform, hosted)).map(
			(platform) => ({ key: platform, closed: '' })
		);
	const direct = new Map(
		providers
			.filter((provider) => !isConnectorProvider(provider))
			.map((provider) => [provider.platform, provider])
	);
	const open: TrialPlatform[] = [];
	const closed: TrialPlatform[] = [];
	for (const platform of KNOWN_PLATFORMS) {
		const provider = direct.get(platform);
		if (!provider || providerIsLeftOut(provider, hosted)) continue;
		if (!providerIsClosed(provider, hosted)) open.push({ key: platform, closed: '' });
		else if (TRIAL_PLATFORMS.some((named) => named === platform))
			closed.push({ key: platform, closed: providerUnavailability(provider, hosted).label });
	}
	return [...open, ...closed];
}

/** How many platforms are marked before the author chooses. */
const DEFAULT_COUNT = 3;

/**
 * Where a kind of content mostly goes, by the answer given after signing up:
 * the first three are marked. The later ones step in for those not open yet.
 */
function trialPlatformsFor(contentKind: string): readonly string[] {
	if (contentKind === 'long_video') return ['youtube', 'facebook'];
	if (contentKind === 'images_text') return ['instagram', 'facebook', 'x', 'bluesky', 'discord'];
	return ['youtube', 'tiktok', 'instagram'];
}

const storageKey = (workspaceId: string) => `postcc-trial-platforms:${workspaceId}`;

/** Keeps known platforms, once each, in display order. */
export function normalizeTrialPlatforms(platforms: readonly string[]): string[] {
	return KNOWN_PLATFORMS.filter((platform) => platforms.includes(platform));
}

/**
 * The platforms the author marked on this device. Before any choice they follow
 * what the organization said it mostly posts, and are the short-video trio
 * when it said nothing. A platform that cannot be connected yet is never marked
 * for the author: they would find out only after writing the post. A choice that
 * the list no longer holds is dropped, since nobody could take it back.
 */
export function readTrialPlatforms(
	workspaceId: string,
	contentKind: string,
	list: readonly TrialPlatform[]
): string[] {
	const stored = readLocalStorage(storageKey(workspaceId));
	if (stored === null) {
		const open = list.filter((platform) => !platform.closed).map((platform) => platform.key);
		return trialPlatformsFor(contentKind)
			.filter((platform) => open.includes(platform))
			.slice(0, DEFAULT_COUNT);
	}
	const listed = new Set(list.map((platform) => platform.key));
	return normalizeTrialPlatforms(stored.split(',')).filter((platform) => listed.has(platform));
}

export function writeTrialPlatforms(workspaceId: string, platforms: readonly string[]): void {
	writeLocalStorage(storageKey(workspaceId), normalizeTrialPlatforms(platforms).join(','));
}

/** Adds the platform when it is missing and removes it when it is there. */
export function toggleTrialPlatform(platforms: readonly string[], platform: string): string[] {
	return normalizeTrialPlatforms(
		platforms.includes(platform)
			? platforms.filter((candidate) => candidate !== platform)
			: [...platforms, platform]
	);
}

const trialPrefix = 'trial:';

/** A stand-in account for previews. It is never saved or sent anywhere. */
export function trialAccount(platform: string, name: string): SocialAccount {
	return {
		id: `${trialPrefix}${platform}`,
		slug: platform,
		platform,
		account_id: '',
		account_username: name,
		account_avatar_url: '',
		instance_url: '',
		is_active: true,
		thread_replies_supported: false,
		messaging_supported: false,
		messages_enabled: false,
		grant_destination_count: 0,
		shared_grant: false
	};
}

export function isTrialAccount(account: Pick<SocialAccount, 'id'>): boolean {
	return account.id.startsWith(trialPrefix);
}
