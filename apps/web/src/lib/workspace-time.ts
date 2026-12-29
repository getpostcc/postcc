// Every moment on the pages is written in the workspace's time zone, so one
// post never shows two times. Where the clock of this device reads differently
// at that moment, the zone stands beside the time.
import { CalendarDate, fromDate } from '@internationalized/date';
import { browserTimeZone, getLocaleTag } from '#lib/i18n.ts';
import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';

export type Moment = Date | number | string;

const DAY_AND_TIME: Intl.DateTimeFormatOptions = { dateStyle: 'medium', timeStyle: 'short' };

/** The workspace's zone. Pages without a workspace, such as a sign-up, use the device's own. */
export function workspaceTimeZone(): string {
	return workspaceCtx.settingsWorkspaceID
		? workspaceCtx.settings.timezone || 'UTC'
		: browserTimeZone();
}

function wallClock(date: Date, timeZone?: string): string {
	return new Intl.DateTimeFormat('en-GB', {
		dateStyle: 'short',
		timeStyle: 'short',
		timeZone
	}).format(date);
}

/**
 * The zone's short name in the reader's language, such as "GMT+8" or "EST".
 * Browsers break a line after the hyphen in "GMT-5"; the word joiner keeps it whole.
 */
function zoneName(date: Date, timeZone: string): string {
	const name =
		new Intl.DateTimeFormat(getLocaleTag(), { timeZone, timeZoneName: 'short' })
			.formatToParts(date)
			.find((part) => part.type === 'timeZoneName')?.value ?? timeZone;
	return name.replace(/-(?=\d)/, '-\u2060');
}

/** The zone's name when this device's clock reads differently at that moment, or nothing. */
export function foreignZone(value: Moment, timeZone = workspaceTimeZone()): string {
	const date = new Date(value);
	if (Number.isNaN(date.getTime()) || wallClock(date) === wallClock(date, timeZone)) return '';
	return zoneName(date, timeZone);
}

/** A moment in the workspace's zone, with the zone beside a time that reads differently here. */
export function formatWorkspaceTime(
	value: Moment | null | undefined,
	options: Intl.DateTimeFormatOptions = DAY_AND_TIME,
	{ timeZone = workspaceTimeZone(), nameZone = false } = {}
): string {
	if (value === null || value === undefined || value === '') return '';
	const date = new Date(value);
	if (Number.isNaN(date.getTime())) return '';
	const text = new Intl.DateTimeFormat(getLocaleTag(), { ...options, timeZone }).format(date);
	if (!options.timeStyle && !options.hour) return text;
	const zone = nameZone ? zoneName(date, timeZone) : foreignZone(date, timeZone);
	return zone ? `${text} ${zone}` : text;
}

/** The calendar day of a moment in the workspace's zone. */
export function workspaceDay(value: Moment, timeZone = workspaceTimeZone()): CalendarDate {
	const zoned = fromDate(new Date(value), timeZone);
	return new CalendarDate(zoned.year, zoned.month, zoned.day);
}

/** How many calendar days a moment lies after another, 0 for the same day. */
export function workspaceDaysBetween(from: Moment, to: Moment): number {
	return workspaceDay(to).compare(workspaceDay(from));
}
