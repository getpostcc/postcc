import { getLocaleTag } from '#lib/i18n.ts';
import { m } from '#lib/paraglide/messages.js';

/** What a chart shows, for people who hear it. The chart package only knows English. */
export const chartSummary = (names: readonly string[], labels: readonly string[]) =>
	m.chart_summary({
		names: new Intl.ListFormat(getLocaleTag(), { type: 'conjunction' }).format(names),
		from: labels[0] ?? '',
		to: labels.at(-1) ?? ''
	});
