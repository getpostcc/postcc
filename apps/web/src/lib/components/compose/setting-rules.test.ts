import { afterEach, describe, expect, it } from 'vitest';
import { setLocale } from '#lib/paraglide/runtime.js';
import { loadServerText } from '#lib/server-text.svelte.ts';
import { noticeSegments, type SettingNotice } from './setting-rules';

const musicUsage = 'https://www.tiktok.com/legal/page/global/music-usage-confirmation/en';
const brandedContent = 'https://www.tiktok.com/legal/page/global/bc-policy/en';
const youtubeTerms = 'https://www.youtube.com/t/terms';
const youtubeGuidelines = 'https://www.youtube.com/t/community_guidelines';

// The declarations TikTok's Content Sharing Guidelines and the YouTube API
// Services Terms of Service (9.1) require beside the publish button, with the
// pages they must link.
const declarations: SettingNotice[] = [
	{
		key: 'tiktok_music_usage',
		placement: 'publish',
		text: "By posting, you agree to TikTok's Music Usage Confirmation.",
		links: [{ label: 'Music Usage Confirmation', url: musicUsage }]
	},
	{
		key: 'tiktok_branded_content_policy',
		placement: 'publish',
		text: "By posting, you agree to TikTok's Branded Content Policy and Music Usage Confirmation.",
		links: [
			{ label: 'Branded Content Policy', url: brandedContent },
			{ label: 'Music Usage Confirmation', url: musicUsage }
		]
	},
	{
		key: 'youtube_upload_terms',
		placement: 'publish',
		text: "By posting, you certify that the content you are uploading complies with the YouTube Terms of Service (including the YouTube Community Guidelines). Please be sure not to violate others' copyright or privacy rights.",
		links: [
			{ label: 'YouTube Terms of Service', url: youtubeTerms },
			{ label: 'YouTube Community Guidelines', url: youtubeGuidelines }
		]
	}
];

afterEach(async () => {
	setLocale('en', { reload: false });
	await loadServerText();
});

async function readIn(locale: 'zh' | 'en') {
	setLocale(locale, { reload: false });
	await loadServerText();
}

describe('provider notices', () => {
	it("shows a declaration in the reader's language with every required link", async () => {
		await readIn('zh');

		expect(noticeSegments(declarations[1])).toEqual([
			{ text: '发布即表示你同意 TikTok 的' },
			{ text: '品牌内容政策', url: brandedContent },
			{ text: '和' },
			{ text: '音乐使用确认', url: musicUsage },
			{ text: '。' }
		]);
		expect(declarations).toHaveLength(3);
		for (const notice of declarations) {
			const segments = noticeSegments(notice);
			expect(segments.flatMap((segment) => segment.url ?? [])).toEqual(
				(notice.links ?? []).map((link) => link.url)
			);
			expect(segments.map((segment) => segment.text).join('')).not.toBe(notice.text);
		}
	});

	it('keeps the server wording when a translation would lose a link', async () => {
		await readIn('zh');

		// "Allow comments" has a translation, but the label alone is not a phrase of it.
		expect(
			noticeSegments({
				key: 'example',
				placement: 'publish',
				text: 'Allow comments',
				links: [{ label: 'comments', url: 'https://example.test/rules' }]
			})
		).toEqual([{ text: 'Allow ' }, { text: 'comments', url: 'https://example.test/rules' }]);
	});
});
