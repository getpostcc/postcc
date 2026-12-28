import { afterEach, describe, expect, it } from 'vitest';
import { locales, setLocale } from '#lib/paraglide/runtime.js';
import {
	missingExtraLabel,
	missingExtraNames,
	missingExtraReason,
	publicationIsAddingExtras
} from './missing-extras.ts';

const extras = ['thumbnail', 'caption', 'playlist'] as const;
const reasons = [
	'busy',
	'verify_phone',
	'reconnect',
	'permission',
	'daily_quota',
	'not_found',
	'refused'
] as const;

afterEach(() => setLocale('en', { reload: false }));

describe('missing extras', () => {
	it('says in every language when it goes on, and that nobody has to do anything', () => {
		const item = {
			extra: 'caption',
			reason: 'busy',
			adding: true,
			waits_until: '2026-12-28T08:05:00Z'
		} as const;
		const seen = new Set<string>();
		for (const locale of locales) {
			setLocale(locale, { reload: false });
			const text = missingExtraReason(item, 'YouTube');
			expect(text, locale).toContain('YouTube');
			expect(text, locale).toMatch(/2026|٢٠٢٦/);
			seen.add(text);
		}
		expect(seen.size).toBe(locales.length);
		expect(publicationIsAddingExtras([{ missing_extras: [item] }]), 'nothing changes soon').toBe(
			false
		);
	});

	it('has its own words for every reason in every language', () => {
		const english = reasons.map((reason) =>
			missingExtraReason({ extra: 'thumbnail', reason, adding: false }, 'YouTube')
		);
		expect(new Set(english).size).toBe(reasons.length);
		for (const locale of locales) {
			setLocale(locale, { reload: false });
			for (const extra of extras) expect(missingExtraLabel(extra), locale).toBeTruthy();
			for (const [index, reason] of reasons.entries()) {
				const text = missingExtraReason({ extra: 'thumbnail', reason, adding: false }, 'YouTube');
				// These two are not about what the platform did.
				if (reason === 'reconnect' || reason === 'busy')
					expect(text, `${locale} ${reason}`).not.toContain('YouTube');
				else expect(text, `${locale} ${reason}`).toContain('YouTube');
				if (locale !== 'en') expect(text, `${locale} ${reason}`).not.toBe(english[index]);
			}
		}
	});

	it('names in a list only what waits for a person', () => {
		const renditions = [
			{
				missing_extras: [
					{ extra: 'thumbnail' as const, reason: 'busy' as const, adding: true },
					{ extra: 'caption' as const, reason: 'refused' as const, adding: false }
				]
			},
			{}
		];
		expect(missingExtraNames(renditions)).toBe('Caption file');
		expect(publicationIsAddingExtras(renditions)).toBe(true);
		expect(missingExtraNames([{ missing_extras: null }])).toBe('');
		expect(publicationIsAddingExtras(undefined)).toBe(false);
	});
});
