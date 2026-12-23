import { describe, expect, it } from 'vitest';
import { getTimezoneLabel, timezoneOptions, usernameProblem } from './settings-data';

describe('usernameProblem', () => {
	it('accepts what the server accepts after normalizing case and a leading @', () => {
		expect(usernameProblem('@Rodrigo_Dias-2')).toBeNull();
		expect(usernameProblem('abc')).toBeNull();
	});

	it('names the rule a rejected username breaks', () => {
		expect(usernameProblem('ab')).toBe('length');
		expect(usernameProblem('a'.repeat(31))).toBe('length');
		expect(usernameProblem('bad name!!')).toBe('pattern');
		expect(usernameProblem('-edge')).toBe('pattern');
		expect(usernameProblem('Settings')).toBe('reserved');
	});
});

describe('getTimezoneLabel', () => {
	it("names a zone by today's rules, not those of 1970", () => {
		// Portugal used Central European Time from 1966 to 1976.
		expect(getTimezoneLabel('Europe/Lisbon', 'en')).toBe('Lisbon (Western European Time)');
	});

	it('leads with the translated time name and adds the city only to tell zones apart', () => {
		expect(getTimezoneLabel('Asia/Taipei', 'zh-CN')).toBe('台北标准时间');
		const labels = new Map(
			timezoneOptions('', 'zh-CN').map((option) => [option.value, option.label])
		);
		expect(labels.get('Asia/Taipei')).toBe('台北标准时间');
		// Chicago and Knox share one name, so each keeps its city.
		expect(labels.get('America/Chicago')).toBe('北美中部时间（Chicago）');
		expect(labels.get('America/Indiana/Knox')).toBe('北美中部时间（Indiana / Knox）');
		expect(getTimezoneLabel('America/Chicago', 'zh-CN')).toBe('北美中部时间（Chicago）');
	});
});
