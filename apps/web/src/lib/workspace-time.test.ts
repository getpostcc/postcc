import { afterEach, describe, expect, it } from 'vitest';
import { formatRelativeTime } from './format-relative-time.ts';
import { formatActivityTime, formatFullTimestamp, formatUpcomingTime } from './relative-time.ts';
import { workspaceCtx } from './stores/workspace.svelte.ts';
import {
	foreignZone,
	formatWorkspaceTime,
	workspaceDay,
	workspaceDaysBetween,
	workspaceTimeZone
} from './workspace-time.ts';

const device = Intl.DateTimeFormat().resolvedOptions().timeZone;
// Whatever zone the suite runs in, one of these reads differently.
const abroad =
	new Date('2026-12-28T01:00:00Z').getTimezoneOffset() === -480 ? 'Asia/Tokyo' : 'Asia/Shanghai';
const hour = abroad === 'Asia/Tokyo' ? '10:00 AM' : '9:00 AM';
const zone = abroad === 'Asia/Tokyo' ? 'GMT+9' : 'GMT+8';
const morning = '2026-12-28T01:00:00Z';

function workspaceIn(timeZone: string) {
	workspaceCtx.settingsWorkspaceID = 'ws-1';
	workspaceCtx.settings.timezone = timeZone;
}

describe('times in the workspace’s zone', () => {
	afterEach(() => {
		workspaceCtx.settingsWorkspaceID = '';
		workspaceCtx.settings.timezone = 'UTC';
	});

	it('names the zone beside a time that reads differently on this device', () => {
		workspaceIn(abroad);
		expect(formatWorkspaceTime(morning)).toBe(`Dec 28, 2026, ${hour} ${zone}`);
		expect(formatWorkspaceTime(morning, { hour: 'numeric', minute: '2-digit' })).toBe(
			`${hour} ${zone}`
		);
		expect(formatFullTimestamp(morning)).toBe(`Monday, December 28, 2026 at ${hour} ${zone}`);
	});

	it('leaves the zone out where the device reads the same, and beside a date', () => {
		workspaceIn(device);
		expect(foreignZone(morning)).toBe('');
		workspaceIn(abroad);
		expect(formatWorkspaceTime(morning, { month: 'short', day: 'numeric' })).toBe('Dec 28');
	});

	it('names the zone for a reader elsewhere when asked to', () => {
		expect(formatWorkspaceTime(morning, undefined, { timeZone: abroad, nameZone: true })).toBe(
			`Dec 28, 2026, ${hour} ${zone}`
		);
	});

	it('keeps a name with a hyphen on one line', () => {
		expect(formatWorkspaceTime(morning, undefined, { timeZone: 'Etc/GMT+5', nameZone: true })).toBe(
			'Dec 27, 2026, 8:00 PM GMT-\u20605'
		);
	});

	it('uses the device’s zone while there is no workspace', () => {
		expect(workspaceTimeZone()).toBe(device);
		expect(foreignZone(morning)).toBe('');
	});

	it('is empty for a moment that is missing or not one', () => {
		for (const value of [undefined, null, '', 'soon']) expect(formatWorkspaceTime(value)).toBe('');
	});

	it('counts days by the workspace’s calendar', () => {
		workspaceIn('Asia/Shanghai');
		expect(workspaceDay('2026-12-27T17:00:00Z').toString()).toBe('2026-12-28');
		expect(workspaceDaysBetween('2026-12-27T15:00:00Z', '2026-12-27T17:00:00Z')).toBe(1);
		expect(workspaceDaysBetween('2026-12-27T17:00:00Z', morning)).toBe(0);
	});

	it('writes older activity and the year in the workspace’s zone', () => {
		workspaceIn(abroad);
		const now = Date.parse('2027-01-10T00:00:00Z');
		expect(formatActivityTime(morning, now)).toBe(`Dec 28, 2026, ${hour} ${zone}`);
		// Already 2027 in the workspace.
		expect(formatRelativeTime('2026-12-31T20:00:00Z', now)).toBe('Jan 1');
	});

	it('calls a coming post’s day by the workspace’s calendar', () => {
		workspaceIn(abroad);
		const today = workspaceDay(Date.now()).add({ days: 1 }).toDate(abroad);
		expect(formatUpcomingTime(new Date(today.getTime() + 3_600_000).toISOString())).toBe(
			`Tomorrow 1:00 AM ${zone}`
		);
	});
});
