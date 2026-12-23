import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
	isTrialAccount,
	normalizeTrialPlatforms,
	readTrialPlatforms,
	toggleTrialPlatform,
	trialAccount,
	writeTrialPlatforms
} from './trial-platforms.ts';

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
		expect(readTrialPlatforms('ws-1')).toEqual(['youtube', 'tiktok', 'instagram']);

		writeTrialPlatforms('ws-1', ['bluesky', 'youtube']);

		expect(readTrialPlatforms('ws-1')).toEqual(['youtube', 'bluesky']);
		expect(readTrialPlatforms('ws-2')).toEqual(['youtube', 'tiktok', 'instagram']);
	});

	it('starts from what the organization said it mostly posts until the author chooses', () => {
		expect(readTrialPlatforms('ws-1', 'long_video')).toEqual(['youtube', 'facebook']);
		expect(readTrialPlatforms('ws-1', 'images_text')).toEqual(['instagram', 'facebook', 'x']);
		expect(readTrialPlatforms('ws-1', 'short_video')).toEqual(['youtube', 'tiktok', 'instagram']);

		writeTrialPlatforms('ws-1', ['bluesky']);

		expect(readTrialPlatforms('ws-1', 'long_video')).toEqual(['bluesky']);
	});

	it('remembers an empty choice instead of going back to the default', () => {
		writeTrialPlatforms('ws-1', []);

		expect(readTrialPlatforms('ws-1')).toEqual([]);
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
