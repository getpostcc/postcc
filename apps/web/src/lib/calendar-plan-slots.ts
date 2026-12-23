// The posting plan's open slots on a calendar day: the default plan's
// Workspace-wide times for that weekday that no post already takes. The
// calendar draws them as light spaces with their time, and a click starts a
// post there. Times are wall-clock times in the Workspace's zone, as the plan
// and the calendar both use it.
import type { PostingPlans } from '@openpost/query-catalog';

export type PlanSlot = { time: string; hour: number; minute: number };

function clock(hour: number, minute: number) {
	return `${String(hour).padStart(2, '0')}:${String(minute).padStart(2, '0')}`;
}

/**
 * @param weekday 0 = Sunday, as the plan stores days.
 * @param taken clock times (HH:MM) of the posts already on that day.
 * @param notBefore minutes after midnight before which a slot has passed (today only).
 */
export function openPlanSlots(
	plans: PostingPlans | undefined,
	weekday: number,
	taken: ReadonlySet<string>,
	notBefore = 0
): PlanSlot[] {
	const plan = plans?.plans?.find((candidate) => candidate.default);
	const slots = new Map<string, PlanSlot>();
	for (const time of plan?.times ?? []) {
		if (!time.active || time.account_id || time.day !== weekday) continue;
		if (time.hour * 60 + time.minute < notBefore) continue;
		const at = clock(time.hour, time.minute);
		if (!taken.has(at)) slots.set(at, { time: at, hour: time.hour, minute: time.minute });
	}
	return [...slots.values()].sort((a, b) => a.time.localeCompare(b.time));
}

export function slotClock(hour: number, minute: number) {
	return clock(hour, minute);
}
