import { describe, expect, it } from 'vitest';
import { createLastChoiceSeeder } from './last-choices.ts';

const lastChoices = {
	youtube: { privacy: 'unlisted', category_id: '20', embeddable: false },
	telegram: { chat_id: '-100' }
};

describe('last choices on a new post', () => {
	it('fills in what the account chose last time and keeps what the author already set', () => {
		const seeder = createLastChoiceSeeder();
		const settings = { youtube: { privacy: 'private', title: 'Level 12' } };

		expect(seeder.seed(['youtube', 'bluesky'], settings, lastChoices)).toEqual({
			youtube: { privacy: 'private', title: 'Level 12', category_id: '20', embeddable: false }
		});
		expect(settings, 'the input is not changed in place').toEqual({
			youtube: { privacy: 'private', title: 'Level 12' }
		});
	});

	it('offers an account its last choices once, so a cleared value stays cleared', () => {
		const seeder = createLastChoiceSeeder();
		const seeded = seeder.seed(['youtube'], {}, lastChoices);
		expect(seeded).toEqual({ youtube: lastChoices.youtube });

		// The author removes the category; picking the account again must not bring it back.
		const cleared = { youtube: { privacy: 'unlisted', embeddable: false } };
		expect(seeder.seed(['youtube'], cleared, lastChoices)).toBeNull();
		expect(seeder.seed([], cleared, lastChoices)).toBeNull();
		expect(seeder.seed(['youtube'], cleared, lastChoices)).toBeNull();

		// An account added later still gets its own.
		expect(seeder.seed(['youtube', 'telegram'], cleared, lastChoices)).toEqual({
			...cleared,
			telegram: { chat_id: '-100' }
		});
	});

	it('leaves the accounts of a saved post alone and starts over on a new post', () => {
		const seeder = createLastChoiceSeeder();
		seeder.settle(['youtube']);
		expect(seeder.seed(['youtube'], {}, lastChoices)).toBeNull();

		seeder.reset();
		expect(seeder.seed(['youtube'], {}, lastChoices)).toEqual({ youtube: lastChoices.youtube });
	});
});
