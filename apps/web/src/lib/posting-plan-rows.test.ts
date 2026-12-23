import { describe, expect, it } from 'vitest';
import {
	addRow,
	ownTimeAccounts,
	replaceScope,
	rowsFromTimes,
	slotFromPlacement,
	summarizeRows,
	timesFromRows,
	toggleRowDay
} from './posting-plan-rows';

const time = (day: number, hour: number, minute = 0, account_id?: string, active = true) => ({
	id: `${day}-${hour}-${minute}-${account_id ?? ''}`,
	day,
	hour,
	minute,
	active,
	account_id
});

describe('posting plan rows', () => {
	it('round-trips a plan with shared and per-account times', () => {
		const times = [
			time(1, 9),
			time(3, 9),
			time(1, 18),
			time(0, 21, 30, 'tiktok'),
			time(2, 7, 0, 'shorts', false)
		];
		const rows = rowsFromTimes(times);
		expect(rows).toHaveLength(3);
		expect(rows.map((row) => [row.accountId, row.hour, row.days])).toEqual([
			['', 9, [1, 3]],
			['', 18, [1]],
			['tiktok', 21, [0]]
		]);
		expect(timesFromRows(rows)).toEqual([
			{ days: [1, 3], hour: 9, minute: 0 },
			{ days: [1], hour: 18, minute: 0 },
			{ days: [0], hour: 21, minute: 30, account_id: 'tiktok' }
		]);
		expect(ownTimeAccounts(rows)).toEqual(['tiktok']);
	});

	it('merges a time added twice and drops rows left without days', () => {
		let rows = addRow([], '', 9, 0, [1]);
		rows = addRow(rows, '', 9, 0, [2]);
		expect(rows).toHaveLength(1);
		expect(rows[0].days).toEqual([1, 2]);
		rows = toggleRowDay(toggleRowDay(rows, rows[0].key, 1), rows[0].key, 2);
		expect(timesFromRows(rows)).toEqual([]);
	});

	it('fills one scope with suggested times and keeps the others', () => {
		const rows = replaceScope(rowsFromTimes([time(1, 9), time(1, 12, 0, 'tiktok')]), 'tiktok', [
			{ hour: 8, minute: 0 },
			{ hour: 18, minute: 0 }
		]);
		expect(rows.map((row) => [row.accountId, row.hour, row.days.length])).toEqual([
			['', 9, 1],
			['tiktok', 8, 7],
			['tiktok', 18, 7]
		]);
	});

	it('summarizes daily and weekly times', () => {
		expect(summarizeRows([])).toEqual({ kind: 'none' });
		const daily = replaceScope([], '', [{ hour: 8, minute: 0 }]);
		expect(summarizeRows(daily)).toEqual({ kind: 'daily', clocks: [{ hour: 8, minute: 0 }] });
		expect(summarizeRows(toggleRowDay(daily, daily[0].key, 0))).toEqual({
			kind: 'weekly',
			count: 6
		});
	});
});

describe('posting plan placement', () => {
	it('keeps only the accounts that post at another time as overrides', () => {
		const at = '2026-12-20T08:00:00Z';
		expect(
			slotFromPlacement({
				customary: false,
				timezone: 'UTC',
				placements: [
					{
						at,
						destinations: [
							{ account_id: 'youtube', at: '2026-12-20T08:00:00.000Z' },
							{ account_id: 'tiktok', at: '2026-12-20T10:00:00Z' }
						]
					}
				]
			})
		).toEqual({ at, overrides: { tiktok: '2026-12-20T10:00:00Z' } });
		expect(slotFromPlacement({ customary: false, timezone: 'UTC', placements: [] })).toBe(
			undefined
		);
	});
});
