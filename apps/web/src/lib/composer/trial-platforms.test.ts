import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ProviderInfo } from '#lib/api/client.ts';
import {
	isTrialAccount,
	normalizeTrialPlatforms,
	readTrialPlatforms,
	toggleTrialPlatform,
	trialAccount,
	trialPlatformList,
	writeTrialPlatforms
} from './trial-platforms.ts';

const everywhere = trialPlatformList(undefined, false);
const read = (workspace: string, kind = '', list = everywhere) =>
	readTrialPlatforms(workspace, kind, list);

const unknown = 'unknown';

function readiness(open: boolean): ProviderInfo['readiness'] {
	return {
		state: open ? 'healthy' : 'needs_configuration',
		connectable: open,
		publishable: open,
		discoverable: true,
		executable: open,
		observable: false,
		advertisable: open,
		analytics_ready: false,
		blockers: [],
		facts: {
			approval: unknown,
			authorization: unknown,
			configuration: unknown,
			control: unknown,
			live_certification: unknown,
			local_test: unknown,
			policy: unknown
		}
	};
}

/** The hosted service's answer, with these networks open. */
function hosted(...open: string[]) {
	const platforms = ['youtube', 'tiktok', 'instagram', 'facebook', 'x', 'threads', 'linkedin'];
	return trialPlatformList(
		[...platforms, 'pinterest', 'telegram', 'discord', 'bluesky', 'mastodon', 'tumblr'].map(
			(platform): ProviderInfo => ({
				platform,
				display_name: platform,
				auth_mode: 'oauth',
				status: 'available',
				configured: open.includes(platform),
				readiness: readiness(open.includes(platform))
			})
		),
		true
	);
}

describe('trial platforms', () => {
	beforeEach(() => {
		const stored = new Map<string, string>();
		vi.stubGlobal('localStorage', {
			getItem: (key: string) => stored.get(key) ?? null,
			setItem: (key: string, value: string) => stored.set(key, value)
		});
	});
	afterEach(() => vi.unstubAllGlobals());

	it('starts on the short-video trio and remembers the choice per workspace', () => {
		expect(read('ws-1')).toEqual(['youtube', 'tiktok', 'instagram']);

		writeTrialPlatforms('ws-1', ['bluesky', 'youtube']);

		expect(read('ws-1')).toEqual(['youtube', 'bluesky']);
		expect(read('ws-2')).toEqual(['youtube', 'tiktok', 'instagram']);
	});

	it('starts from what the organization said it mostly posts until the author chooses', () => {
		expect(read('ws-1', 'long_video')).toEqual(['youtube', 'facebook']);
		expect(read('ws-1', 'images_text')).toEqual(['instagram', 'facebook', 'x']);
		expect(read('ws-1', 'short_video')).toEqual(['youtube', 'tiktok', 'instagram']);

		writeTrialPlatforms('ws-1', ['bluesky']);

		expect(read('ws-1', 'long_video')).toEqual(['bluesky']);
	});

	it('offers what the hosted service can connect first, and names the rest as closed', () => {
		const list = hosted('youtube', 'discord', 'bluesky', 'mastodon');

		expect(list.filter((platform) => !platform.closed).map((platform) => platform.key)).toEqual([
			'youtube',
			'bluesky',
			'discord',
			'mastodon'
		]);
		expect(list.filter((platform) => platform.closed).map((platform) => platform.key)).toEqual([
			'instagram',
			'facebook',
			'x',
			'threads',
			'linkedin'
		]);
	});

	it('never marks a closed platform for the author, and follows when one opens', () => {
		const now = hosted('youtube', 'discord', 'bluesky', 'mastodon');

		expect(read('ws-1', '', now)).toEqual(['youtube']);
		expect(read('ws-1', 'images_text', now)).toEqual(['bluesky', 'discord']);
		expect(read('ws-1', '', hosted('youtube', 'tiktok'))).toEqual(['youtube', 'tiktok']);

		// TikTok is not supported there: it stands in the list only for somebody it is open to.
		expect(now.map((platform) => platform.key)).not.toContain('tiktok');

		// The author's own choice stays, open or not, as long as the list holds it:
		// one that left the list could not be taken back.
		writeTrialPlatforms('ws-1', ['tiktok', 'instagram', 'discord']);
		expect(read('ws-1', '', now)).toEqual(['instagram', 'discord']);
		expect(read('ws-1', '', hosted('youtube', 'tiktok', 'discord'))).toEqual([
			'tiktok',
			'instagram',
			'discord'
		]);
	});

	it('offers nothing the hosted service does not support while its answer is missing', () => {
		const list = trialPlatformList(undefined, true).map((platform) => platform.key);
		expect(list).toContain('youtube');
		expect(list).not.toContain('tiktok');
		expect(everywhere.map((platform) => platform.key)).toContain('tiktok');
	});

	it('remembers an empty choice instead of going back to the default', () => {
		writeTrialPlatforms('ws-1', []);

		expect(read('ws-1')).toEqual([]);
	});

	it('keeps known platforms once each in display order', () => {
		expect(normalizeTrialPlatforms(['x', 'myspace', 'youtube', 'x'])).toEqual(['youtube', 'x']);
	});

	it('toggles one platform', () => {
		expect(toggleTrialPlatform(['youtube'], 'tiktok')).toEqual(['youtube', 'tiktok']);
		expect(toggleTrialPlatform(['youtube', 'tiktok'], 'youtube')).toEqual(['tiktok']);
	});

	it('marks its stand-in accounts so they are never taken for connected ones', () => {
		const sample = trialAccount('youtube', 'Your account');

		expect(sample.platform).toBe('youtube');
		expect(isTrialAccount(sample)).toBe(true);
		expect(isTrialAccount({ id: '0f8f6a5e-youtube' })).toBe(false);
	});
});
