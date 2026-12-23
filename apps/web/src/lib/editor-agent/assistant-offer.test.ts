import { describe, expect, it } from 'vitest';
import { assistantIsOffered } from './assistant-offer.ts';

describe('assistantIsOffered', () => {
	it('lists the assistant where it answers', () => {
		expect(assistantIsOffered({ available: true }, false)).toBe(true);
	});

	it('leaves it out before the server has answered and where no AI is set up', () => {
		expect(assistantIsOffered(undefined, true)).toBe(false);
		expect(assistantIsOffered({ available: false, reason: 'not_configured' }, true)).toBe(false);
	});

	it('asks for a paid plan only where one can be bought', () => {
		const status = { available: false, reason: 'paid_plan_required' };
		expect(assistantIsOffered(status, true)).toBe(true);
		expect(assistantIsOffered(status, false)).toBe(false);
	});

	it('still lists it for a reason the reader can wait out', () => {
		expect(assistantIsOffered({ available: false, reason: 'monthly_limit' }, false)).toBe(true);
	});
});
