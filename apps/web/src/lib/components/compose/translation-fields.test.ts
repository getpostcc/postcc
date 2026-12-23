import { describe, expect, it } from 'vitest';
import { planTranslation, translationLanguageName } from './translation-fields';

describe('planTranslation', () => {
	it('translates a text shared by several places once, under the tightest limit', () => {
		const plan = planTranslation([
			{ target: 'text', text: 'New trailer is out' },
			{ target: 'youtube-title', text: 'Launch day', maxCharacters: 100 },
			{ target: 'tiktok-title', text: 'Launch day', maxCharacters: 90 },
			{ target: 'empty-title', text: '   ' }
		]);

		expect(plan.batches).toEqual([
			[
				{ key: 'f0', text: 'New trailer is out' },
				{ key: 'f1', text: 'Launch day', max_characters: 90 }
			]
		]);
		expect(plan.targets.get('f0')).toEqual(['text']);
		expect(plan.targets.get('f1')).toEqual(['youtube-title', 'tiktok-title']);
	});

	it('splits more copy than one request takes into several requests', () => {
		const plan = planTranslation(
			Array.from({ length: 10 }, (_, index) => ({ target: index, text: `Text ${index}` }))
		);

		expect(plan.batches.map((batch) => batch.length)).toEqual([8, 2]);
		expect(plan.batches[1]?.[0]).toEqual({ key: 'f8', text: 'Text 8' });
	});

	it('plans nothing for a draft without copy', () => {
		expect(planTranslation([{ target: 'text', text: '' }]).batches).toEqual([]);
	});
});

describe('translationLanguageName', () => {
	it('names a language in the reader’s language', () => {
		expect(translationLanguageName('ja', 'en')).toBe('Japanese');
		expect(translationLanguageName('zh-Hans', 'en')).toBe('Simplified Chinese');
		expect(translationLanguageName('ja', 'zh')).toBe('日语');
	});
});
