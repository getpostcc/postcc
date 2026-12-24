// The start page's heading, shared by the page and the frame that holds its place while it loads.
import { getLocaleTag } from '#lib/i18n.ts';
import { m } from '#lib/paraglide/messages.js';

/** Greets by the viewer's clock and names the day. */
export function homeGreeting(
	user: { display_name?: string; email?: string } | null | undefined,
	now: Date
) {
	const name = user?.display_name || user?.email?.split('@')[0] || m.common_untitled_user();
	const hour = now.getHours();
	const greet =
		hour >= 5 && hour < 12
			? m.home_greeting_morning
			: hour >= 12 && hour < 18
				? m.home_greeting_afternoon
				: m.home_greeting_evening;
	return {
		title: greet({ name }),
		date: now.toLocaleDateString(getLocaleTag(), {
			month: 'long',
			day: 'numeric',
			weekday: 'long'
		})
	};
}
