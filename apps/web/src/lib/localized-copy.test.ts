import { describe, expect, it } from 'vitest';
import {
	isWebLink,
	localizedDescriptionUsage,
	parseLocalizedCopy,
	serializeLocalizedCopy,
	withCopyLink
} from './localized-copy';

describe('localized copy', () => {
	it('round-trips versions and drops empty fields', () => {
		const stored = serializeLocalizedCopy([
			{ language: 'zh-Hans', title: '上线预告', description: '', link: 'https://example.com/cn' }
		]);
		expect(stored).toBe(
			'[{"language":"zh-Hans","title":"上线预告","link":"https://example.com/cn"}]'
		);
		expect(parseLocalizedCopy(stored)).toEqual([
			{ language: 'zh-Hans', title: '上线预告', link: 'https://example.com/cn' }
		]);
	});

	it('clears the setting when no version is left', () => {
		expect(serializeLocalizedCopy([])).toBe('');
		expect(parseLocalizedCopy('  ')).toEqual([]);
	});

	it('reports values it cannot read instead of guessing', () => {
		for (const value of [
			'{"ja":{}}',
			'[{"title":"no language"}]',
			'[{"language":"ja","title":1}]',
			'x'
		]) {
			expect(parseLocalizedCopy(value)).toBeNull();
		}
	});

	it('joins the link the way the server delivers it', () => {
		expect(withCopyLink(' Play now ', ' https://example.com/app ')).toBe(
			'Play now\n\nhttps://example.com/app'
		);
		expect(withCopyLink('', 'https://example.com/app')).toBe('https://example.com/app');
		expect(withCopyLink('See https://example.com/app', 'https://example.com/app')).toBe(
			'See https://example.com/app'
		);
	});

	it('counts the link toward each provider limit', () => {
		const link = 'https://example.com/app';
		const youtube = localizedDescriptionUsage('youtube', {
			language: 'ja',
			description: 'a'.repeat(4990),
			link
		});
		expect(youtube).toEqual({ count: 4990 + 2 + link.length, limit: 5000, over: true });
		// YouTube counts bytes: one CJK character is three.
		expect(
			localizedDescriptionUsage('youtube', { language: 'zh-Hans', description: '糖' }).count
		).toBe(3);
		const tiktok = localizedDescriptionUsage('tiktok', {
			language: 'ja',
			description: 'caption',
			link
		});
		expect(tiktok).toEqual({ count: 7 + 2 + link.length, limit: 2200, over: false });
	});

	it('accepts only absolute web links', () => {
		expect(isWebLink('')).toBe(true);
		expect(isWebLink('https://play.google.com/store/apps/details?id=a.b')).toBe(true);
		for (const link of [
			'example.com/app',
			'ftp://example.com',
			'https://exa mple.com',
			'javascript:alert(1)'
		]) {
			expect(isWebLink(link)).toBe(false);
		}
	});
});
