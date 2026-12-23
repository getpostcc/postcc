/** One instant as the target market reads it: the zone's everyday name and its local date and time. */
export interface TargetMarketTime {
	readonly zone: string;
	readonly time: string;
}

/**
 * The target market's reading of an instant, or undefined when no target is set,
 * it is the Workspace's own zone, or the instant or zone is not valid.
 */
export function targetMarketTime(
	at: string,
	targetZone: string,
	workspaceZone: string,
	locale: string
): TargetMarketTime | undefined {
	if (!targetZone || targetZone === workspaceZone) return undefined;
	const instant = new Date(at);
	if (!Number.isFinite(instant.getTime())) return undefined;
	try {
		const zone =
			new Intl.DateTimeFormat(locale, { timeZone: targetZone, timeZoneName: 'longGeneric' })
				.formatToParts(instant)
				.find((part) => part.type === 'timeZoneName')?.value ?? targetZone;
		const time = new Intl.DateTimeFormat(locale, {
			timeZone: targetZone,
			month: 'short',
			day: 'numeric',
			hour: 'numeric',
			minute: '2-digit'
		}).format(instant);
		return { zone, time };
	} catch {
		return undefined;
	}
}
