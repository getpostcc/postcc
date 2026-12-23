import { afterEach, describe, expect, it } from 'vitest';
import type { components } from '#lib/api/types.js';
import { setLocale } from '#lib/paraglide/runtime.js';
import { loadServerText } from '#lib/server-text.svelte.ts';
import englishMessages from '../../messages/en.json';
import { providerOptionLabel, settingMessages, settingValueLabel } from './setting-label.ts';

type SettingDefinition = components['schemas']['SettingDefinition'];

function picker(key: string, source: string): SettingDefinition {
	return {
		key,
		message_key: '',
		label: key,
		group: 'distribution',
		control: 'remote_picker',
		type: 'select',
		scope: 'destination',
		required: false,
		options_source: source
	};
}

afterEach(async () => {
	setLocale('en', { reload: false });
	await loadServerText();
});

describe('choices returned for a connected account', () => {
	it("names TikTok's audiences in the reader's language", async () => {
		setLocale('zh', { reload: false });
		await loadServerText();
		const audience = picker('privacy_level', 'tiktok_privacy_levels');

		expect(
			[
				{ value: 'PUBLIC_TO_EVERYONE', label: 'Everyone' },
				{ value: 'MUTUAL_FOLLOW_FRIENDS', label: 'Friends' },
				{ value: 'FOLLOWER_OF_CREATOR', label: 'Followers' },
				{ value: 'SELF_ONLY', label: 'Only me' }
			].map((option) => providerOptionLabel(audience, option))
		).toEqual(['所有人', '好友（互相关注）', '粉丝', '仅自己']);
	});

	it('keeps a name the account owner chose, even when it reads like a setting', async () => {
		setLocale('zh', { reload: false });
		await loadServerText();

		// "Public" is in the catalogue as a privacy choice; here it is somebody's playlist.
		expect(
			providerOptionLabel(picker('playlist_id', 'youtube_playlists'), {
				value: 'PL123',
				label: 'Public'
			})
		).toBe('Public');
	});
});

describe('choices on a page that only shows them', () => {
	it('names fixed choices and leaves out IDs that only the platform can name', async () => {
		setLocale('zh', { reload: false });
		await loadServerText();
		const privacy: SettingDefinition = {
			...picker('privacy', ''),
			options: ['public', 'unlisted', 'private']
		};

		expect(settingValueLabel(privacy, 'private')).toBe('私享');
		expect(settingValueLabel(picker('category_id', 'youtube_categories'), '1')).toBeNull();
		expect(settingValueLabel(picker('privacy_level', 'tiktok_privacy_levels'), 'SELF_ONLY')).toBe(
			'仅自己'
		);
		expect(settingValueLabel(picker('title', ''), 'My title')).toBe('My title');
		expect(settingValueLabel(undefined, 'kept as it is')).toBe('kept as it is');
	});
});

describe('setting labels in the message catalog', () => {
	it('names every one of them', () => {
		const written = Object.keys(englishMessages).filter((key) =>
			key.startsWith('publishing_setting_')
		);
		expect(Object.keys(settingMessages).sort()).toEqual(written.sort());
	});
});
