import { afterEach, describe, expect, it } from 'vitest';
import { m } from '#lib/paraglide/messages.js';
import { locales, setLocale } from '#lib/paraglide/runtime.js';
import { composerErrorMessage } from './composer/error-presentation';
import { loadServerText, serverOptionText, serverText } from './server-text.svelte.ts';

afterEach(async () => {
	setLocale('en', { reload: false });
	await loadServerText();
});

async function readIn(locale: 'zh' | 'en' | 'de') {
	setLocale(locale, { reload: false });
	await loadServerText();
}

describe('server text', () => {
	it('names this product in an error the composer shows', () => {
		expect(composerErrorMessage(new Error('OpenPost could not save this post.'))).toBe(
			'PostCC could not save this post.'
		);
	});

	it('says in every language that an account was not reconnected in time', () => {
		const told = new Set(
			locales.map((locale) => {
				setLocale(locale, { reload: false });
				return serverText(
					'This account was not reconnected within seven days, so the post did not go out. Reconnect the account, then publish the post again.'
				);
			})
		);
		expect(told.size).toBe(locales.length);
	});

	it('says in every language that a file of the post could not be read', () => {
		const told = new Set(
			locales.map((locale) => {
				setLocale(locale, { reload: false });
				return serverText(
					"One of this post's files could not be read, so the post did not go out. It is tried again automatically. If that keeps failing, upload the file again."
				);
			})
		);
		expect(told.size).toBe(locales.length);
	});

	it('tells a disabled person whom to write to, in every language', () => {
		for (const locale of locales) {
			setLocale(locale, { reload: false });
			expect(
				serverText('This account is disabled. Contact support to use it again.'),
				locale
			).toContain('support@getpostcc.com');
			expect(
				serverText(
					"The owner's account is disabled, so nothing can be sent. Your drafts are kept."
				),
				locale
			).toBe(m.workspace_owner_disabled());
		}
	});

	it("shows server text in the reader's language", async () => {
		await readIn('zh');

		expect(serverText('Privacy')).toBe('公开范围');
		expect(serverOptionText('unlisted')).toBe('不公开列出');
		// A sentence built around a setting name translates the name too. A setting
		// chosen from a list asks for a choice; one that is typed asks for text.
		expect(serverText('Category is required')).toBe('请选择分类');
		expect(serverText('Who can view this post is required')).toBe('请选择谁可以看这条作品');
		expect(serverText('Title is required')).toBe('请填写标题');
		expect(serverText('Add at least 2 media item(s).')).toBe('请至少添加 2 个媒体文件。');
		expect(serverText("The ja title is over YouTube's 100 character limit.")).toBe(
			'ja 版本的标题超过了 YouTube 100 个字符的上限。'
		);
	});

	it('lists each blocking issue with its platform', async () => {
		const blocked =
			'This post has errors that block publishing. Fix the issues listed on the post, then try again.: tiktok: Privacy is required; youtube: Title is required';
		await readIn('en');
		expect(serverText(blocked)).toBe(
			'This post has errors that block publishing. Fix the issues listed on the post, then try again. TikTok: Privacy is required; YouTube: Title is required'
		);
		await readIn('zh');
		expect(serverText(blocked)).toBe(
			'这条作品有问题，暂时发不出去。请按下面列出的问题改好再试。TikTok：请选择公开范围；YouTube：请填写标题'
		);
	});

	it('says what to do when the server of an account refuses or does not answer', async () => {
		const refused = 'loading Mastodon instance configuration: provider request failed with status ';
		await readIn('en');
		expect(serverText(`${refused}401`)).toContain('connect it again');
		expect(serverText(`${refused}503`)).toContain('Try again in a few minutes');
		await readIn('zh');
		expect(serverText(`${refused}401`)).toContain('重新授权');
		expect(serverText(`${refused}503`)).toContain('过几分钟再试');
	});

	it('names PostCC where the server text names the upstream project', async () => {
		await readIn('en');
		expect(serverText('an OpenPost account already uses this email')).toBe(
			'a PostCC account already uses this email'
		);
		expect(serverText('OpenPost could not reach the platform')).toBe(
			'PostCC could not reach the platform'
		);

		await readIn('zh');
		expect(serverText('stock media is not enabled on this OpenPost instance')).toBe(
			'stock media is not enabled on this PostCC instance'
		);
	});

	it('explains why a post failed, naming the platform the server named', async () => {
		await readIn('zh');

		expect(
			serverText(
				'TikTok rejected this post. Edit the text, media or destination settings, then publish again.'
			)
		).toBe('TikTok 没有接受这条作品。请改一下文字、素材或平台设置，再发一次。');
		expect(
			serverText(
				'YouTube could not publish this destination and gave no usable reason. Review the text and media against YouTube limits, then publish again. If it keeps failing, reconnect the account.'
			)
		).toBe(
			'YouTube 没发出去，也没有说明原因。请对照 YouTube 的限制检查文字和素材，再发一次；还是不行就重新连接账号。'
		);
		expect(
			serverText(
				'OpenPost could not reach Instagram. It will retry automatically. If this keeps failing, check Instagram status page.'
			)
		).toBe('连不上 Instagram，PostCC 会自动重试。一直失败的话，看看 Instagram 官方的服务状态。');
		expect(serverText('Bluesky session expired. Reconnect this account, then publish again.')).toBe(
			'Bluesky 的登录授权过期了。请重新连接这个账号，再发一次。'
		);
	});

	it('says when the plan, not the platform, stopped a post', async () => {
		await readIn('zh');

		expect(
			serverText(
				"This month's posts are used up. The count starts again next month; to publish sooner, upgrade the plan."
			)
		).toBe('这个月的发布条数用完了，下个月重新计算；想马上再发，可以升级套餐。');
		expect(
			serverText(
				'Paused accounts: second-channel, Studio. This plan includes 1 accounts; remove an account or upgrade the plan to post to them.'
			)
		).toBe(
			'这些账号已暂停：second-channel, Studio。当前套餐包含 1 个账号；移除一个账号或升级套餐后，就能继续发到它们。'
		);
		expect(
			serverText(
				'This account is paused: more accounts are connected than the plan includes. Remove an account or upgrade the plan to post to it again.'
			)
		).toBe(
			'这个账号已暂停：连接的账号数超过了套餐包含的数量。移除一个账号或升级套餐后，就能继续发到它。'
		);
	});

	it('keeps text it has no translation for', async () => {
		await readIn('zh');
		expect(serverText('A sentence nobody translated yet.')).toBe(
			'A sentence nobody translated yet.'
		);
		expect(serverOptionText('brandNewChoice')).toBe('Brand new choice');
	});

	it('leaves English and languages without a catalogue unchanged', async () => {
		await readIn('zh');
		await readIn('de');
		expect(serverText('Privacy')).toBe('Privacy');

		await readIn('zh');
		setLocale('en', { reload: false });
		// The Chinese catalogue is still loaded, but the reader now reads English.
		expect(serverText('Privacy')).toBe('Privacy');
	});
});
