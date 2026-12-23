import type { components } from '#lib/api/types.js';
import type { PostingPlanPlacement } from '@openpost/query-catalog';

type PlanTime = components['schemas']['Time'];
type TimeInput = components['schemas']['TimeInput'];

export const EVERY_DAY = [0, 1, 2, 3, 4, 5, 6] as const;

/** One weekly time of a plan as the editor shows it: a clock time on some days, for all accounts or one. */
export interface PlanRow {
	readonly key: string;
	readonly hour: number;
	readonly minute: number;
	/** Empty when the time applies to every account. */
	readonly accountId: string;
	readonly days: readonly number[];
}

export function planRowKey(accountId: string, hour: number, minute: number): string {
	return `${accountId}|${hour}:${minute}`;
}

function sortRows(rows: PlanRow[]): PlanRow[] {
	return rows.sort(
		(a, b) => a.accountId.localeCompare(b.accountId) || a.hour - b.hour || a.minute - b.minute
	);
}

/** Groups a plan's stored times into editor rows; inactive times are left out. */
export function rowsFromTimes(times: readonly PlanTime[]): PlanRow[] {
	const rows = new Map<
		string,
		{ hour: number; minute: number; accountId: string; days: Set<number> }
	>();
	for (const time of times) {
		if (!time.active) continue;
		const accountId = time.account_id ?? '';
		const key = planRowKey(accountId, time.hour, time.minute);
		const row = rows.get(key) ?? {
			hour: time.hour,
			minute: time.minute,
			accountId,
			days: new Set()
		};
		row.days.add(time.day);
		rows.set(key, row);
	}
	return sortRows(
		[...rows.entries()].map(([key, row]) => ({
			key,
			hour: row.hour,
			minute: row.minute,
			accountId: row.accountId,
			days: [...row.days].sort((a, b) => a - b)
		}))
	);
}

/** The complete list of times a plan is saved with; rows without days are dropped. */
export function timesFromRows(rows: readonly PlanRow[]): TimeInput[] {
	return rows
		.filter((row) => row.days.length > 0)
		.map((row) => ({
			days: [...row.days],
			hour: row.hour,
			minute: row.minute,
			account_id: row.accountId || undefined
		}));
}

/** Adds a time, or merges its days into the row already at that time. */
export function addRow(
	rows: readonly PlanRow[],
	accountId: string,
	hour: number,
	minute: number,
	days: readonly number[]
): PlanRow[] {
	const key = planRowKey(accountId, hour, minute);
	const existing = rows.find((row) => row.key === key);
	const merged = [...new Set([...(existing?.days ?? []), ...days])].sort((a, b) => a - b);
	return sortRows([
		...rows.filter((row) => row.key !== key),
		{ key, hour, minute, accountId, days: merged }
	]);
}

export function toggleRowDay(rows: readonly PlanRow[], key: string, day: number): PlanRow[] {
	return rows.map((row) =>
		row.key !== key
			? row
			: {
					...row,
					days: row.days.includes(day)
						? row.days.filter((candidate) => candidate !== day)
						: [...row.days, day].sort((a, b) => a - b)
				}
	);
}

/** Replaces one scope's times (all accounts, or one account) with the given clock times every day. */
export function replaceScope(
	rows: readonly PlanRow[],
	accountId: string,
	clocks: readonly { hour: number; minute: number }[]
): PlanRow[] {
	return sortRows([
		...rows.filter((row) => row.accountId !== accountId),
		...clocks.map((clock) => ({
			key: planRowKey(accountId, clock.hour, clock.minute),
			hour: clock.hour,
			minute: clock.minute,
			accountId,
			days: [...EVERY_DAY]
		}))
	]);
}

export type PlanSummary =
	| { kind: 'none' }
	| { kind: 'daily'; clocks: { hour: number; minute: number }[] }
	| { kind: 'weekly'; count: number };

/** How one scope's times read in a list: every day at the same times, or a count per week. */
export function summarizeRows(rows: readonly PlanRow[]): PlanSummary {
	const active = rows.filter((row) => row.days.length > 0);
	if (active.length === 0) return { kind: 'none' };
	if (active.every((row) => row.days.length === EVERY_DAY.length)) {
		return { kind: 'daily', clocks: active.map(({ hour, minute }) => ({ hour, minute })) };
	}
	return { kind: 'weekly', count: active.reduce((sum, row) => sum + row.days.length, 0) };
}

/** Accounts with their own times, in the order their first time appears. */
export function ownTimeAccounts(rows: readonly PlanRow[]): string[] {
	return [...new Set(rows.filter((row) => row.accountId).map((row) => row.accountId))];
}

/** Where a post lands in a plan: its scheduled_at, and the accounts that post at another time. */
export interface PostingPlanSlot {
	readonly at: string;
	readonly overrides: Record<string, string>;
}

/** The first placement of a plan as the post's time and each account's own time. */
export function slotFromPlacement(placement: PostingPlanPlacement): PostingPlanSlot | undefined {
	const first = placement.placements?.[0];
	if (!first) return undefined;
	const at = new Date(first.at).getTime();
	const overrides: Record<string, string> = {};
	for (const destination of first.destinations ?? []) {
		if (new Date(destination.at).getTime() !== at)
			overrides[destination.account_id] = destination.at;
	}
	return { at: first.at, overrides };
}
