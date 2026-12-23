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
