import { describe, expect, it } from 'vitest';
import { homeGreeting } from './greeting.ts';

// Local times, so the expectations hold in whatever zone the suite runs.
const at = (hour: number, minute = 0) => new Date(2026, 11, 17, hour, minute);
const title = (now: Date) => homeGreeting({ display_name: 'Ada' }, now).title;

describe('homeGreeting', () => {
	it('greets by the viewer’s clock', () => {
		expect(title(at(4, 59))).toBe('Good evening, Ada');
		expect(title(at(5))).toBe('Good morning, Ada');
		expect(title(at(11, 59))).toBe('Good morning, Ada');
		expect(title(at(12))).toBe('Good afternoon, Ada');
		expect(title(at(17, 59))).toBe('Good afternoon, Ada');
		expect(title(at(18))).toBe('Good evening, Ada');
	});

	it('uses the start of the address for someone without a name, and names the day', () => {
		const greeting = homeGreeting({ display_name: '', email: 'ada@example.com' }, at(9));
		expect(greeting.title).toBe('Good morning, ada');
		expect(greeting.date).toBe('Thursday, December 17');
	});
});
