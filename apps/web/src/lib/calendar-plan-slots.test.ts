import { describe, expect, it } from 'vitest';
import type { PostingPlans, PostingPlanTime } from '@openpost/query-catalog';
import { openPlanSlots } from './calendar-plan-slots.ts';

function time(day: number, hour: number, minute: number, extra: Partial<PostingPlanTime> = {}) {
	return { id: `${day}-${hour}-${minute}`, day, hour, minute, active: true, label: '', ...extra };
}

const plans: PostingPlans = {
	timezone: 'Europe/Lisbon',
	suggestions: [],
	plans: [
		{
			id: 'queue',
			default: true,
			name: '',
			position: 0,
			times: [
				time(1, 18, 0),
				time(1, 9, 30),
				time(1, 12, 0, { active: false }),
				time(1, 20, 0, { account_id: 'only-youtube' }),
				time(2, 9, 30)
			]
		},
		{ id: 'other', default: false, name: 'Shorts', position: 1, times: [time(1, 7, 0)] }
	]
};

describe('openPlanSlots', () => {
	it('lists the default plan’s shared times for the weekday, earliest first', () => {
		expect(openPlanSlots(plans, 1, new Set()).map((slot) => slot.time)).toEqual(['09:30', '18:00']);
	});

	it('leaves out a time a post already takes and times that have passed today', () => {
		expect(openPlanSlots(plans, 1, new Set(['18:00'])).map((slot) => slot.time)).toEqual(['09:30']);
		expect(openPlanSlots(plans, 1, new Set(), 10 * 60).map((slot) => slot.time)).toEqual(['18:00']);
		expect(openPlanSlots(undefined, 1, new Set())).toEqual([]);
	});
});
