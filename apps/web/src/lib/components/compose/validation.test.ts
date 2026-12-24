import { afterEach, describe, expect, it } from 'vitest';
import { setLocale } from '#lib/paraglide/runtime.js';
import { loadServerText } from '#lib/server-text.svelte.ts';
import { capabilityIssues, isAccountSpecificIssue, type ValidationIssue } from './validation';

// What the server answers for a TikTok creator at the posting cap. TikTok's
// Content Sharing Guidelines (1b) require stopping the attempt and asking the
// creator to try again later.
const postingCap =
	"TikTok isn't accepting more posts from this account right now. Try again later.";
const tiktok = { provider: 'tiktok', profile: 'short_video', output_profile: 'tiktok.video' };

afterEach(async () => {
	setLocale('en', { reload: false });
	await loadServerText();
});

describe('capability issues', () => {
	it('lists a provider that cannot take the post right now as an error on that account', () => {
		const issues = capabilityIssues({ ...tiktok, issues: null, unavailable_reason: postingCap });

		expect(issues).toHaveLength(1);
		expect(issues[0]).toMatchObject({ severity: 'error', message: postingCap, provider: 'tiktok' });
		expect(isAccountSpecificIssue(issues[0])).toBe(true);
	});

	it("gives the reason in the reader's language", async () => {
		setLocale('zh', { reload: false });
		await loadServerText();

		const issues = capabilityIssues({ ...tiktok, issues: [], unavailable_reason: postingCap });

		expect(issues.map((issue) => issue.message)).toEqual([
			'TikTok 暂时不接受这个账号继续发布，请稍后再试。'
		]);
	});

	it('does not repeat a reason the server already listed', () => {
		const listed: ValidationIssue = {
			severity: 'error',
			code: 'connector_destination_unavailable',
			message: postingCap,
			fallback_message: postingCap,
			provider: 'tiktok'
		};

		expect(
			capabilityIssues({ ...tiktok, issues: [listed], unavailable_reason: postingCap })
		).toEqual([listed]);
	});

	it('adds nothing for an account that can post', () => {
		expect(capabilityIssues({ ...tiktok, issues: null })).toEqual([]);
	});
});

describe('a file too large for an account', () => {
	const discord = { provider: 'discord', profile: 'short_video', output_profile: 'discord.video' };
	const tooLarge = (
		parameters: NonNullable<ValidationIssue['parameters']>,
		code = 'media_size'
	): ValidationIssue => ({
		severity: 'error',
		code,
		message: 'Video is too large',
		fallback_message: 'Video is too large',
		parameters,
		media_id: 'media-1'
	});
	const told = (issue: ValidationIssue) =>
		capabilityIssues({ ...discord, issues: [issue] })[0].message;
	const video = {
		size_bytes: 45_000_000,
		max_size_bytes: 10 * 1024 * 1024,
		media_kind: 'video',
		link_instead: true
	};

	it('names both sizes and a way out', () => {
		expect(told(tooLarge(video))).toBe(
			'The video is 45 MB; this account takes at most 10.4 MB. Choose a smaller file, or remove the video and put a YouTube link in the text.'
		);
		expect(told(tooLarge(video, 'dynamic_video_size'))).toContain('45 MB');
	});

	it('offers no link where a post has to be a video', () => {
		expect(told(tooLarge({ ...video, link_instead: undefined }))).toBe(
			'The video is 45 MB; this account takes at most 10.4 MB. Choose a smaller file.'
		);
	});

	it("writes the numbers the reader's way", async () => {
		setLocale('de', { reload: false });
		expect(told(tooLarge(video))).toContain('höchstens 10,4 MB');
		setLocale('zh', { reload: false });
		expect(told(tooLarge(video))).toBe(
			'视频有 45 MB，这个账号最多收 10.4 MB。请换一个小一点的文件，或者去掉这个视频，在文字里放 YouTube 链接。'
		);
	});

	it('never shows a file just over the limit as equal to it', () => {
		const message = told(tooLarge({ ...video, size_bytes: 100_000_001, max_size_bytes: 1e8 }));
		expect(message).toContain('100.1 MB; this account takes at most 100 MB');
	});

	it('keeps the server text when it gives no sizes', () => {
		expect(told(tooLarge({}))).toBe('Video is too large');
	});
});
