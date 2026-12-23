// Try before connecting. A Workspace without any account can still make a
// post: the author marks the platforms it is meant for and previews it there
// under a sample account. The choice is a note on this device; the saved
// draft has no destinations until real accounts are connected and picked.
import type { SocialAccount } from '#lib/api/client.ts';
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

/** The short-video trio the product is built around. */
const DEFAULT_TRIAL_PLATFORMS = ['youtube', 'tiktok', 'instagram'];

/** Where a kind of content mostly goes, by the answer given after signing up. */
function trialPlatformsFor(contentKind: string): readonly string[] {
	if (contentKind === 'long_video') return ['youtube', 'facebook'];
	if (contentKind === 'images_text') return ['instagram', 'facebook', 'x'];
	return DEFAULT_TRIAL_PLATFORMS;
}

const storageKey = (workspaceId: string) => `postcc-trial-platforms:${workspaceId}`;

/** Keeps known platforms, once each, in display order. */
export function normalizeTrialPlatforms(platforms: readonly string[]): string[] {
	return TRIAL_PLATFORMS.filter((platform) => platforms.includes(platform));
}

/**
 * The platforms the author marked on this device. Before any choice they follow
 * what the organization said it mostly posts, and are the short-video trio
 * when it said nothing.
 */
export function readTrialPlatforms(workspaceId: string, contentKind = ''): string[] {
	const stored = readLocalStorage(storageKey(workspaceId));
	if (stored === null) return [...trialPlatformsFor(contentKind)];
	return normalizeTrialPlatforms(stored.split(','));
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
