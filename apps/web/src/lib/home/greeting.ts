// The start page's heading, shared by the page and the frame that holds its place while it loads.
import { m } from '#lib/paraglide/messages.js';
import { formatWorkspaceTime } from '#lib/workspace-time.ts';

/** Greets by the viewer's clock and names the workspace's day, the one the week below starts on. */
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
		date: formatWorkspaceTime(now, {
			month: 'long',
			day: 'numeric',
			weekday: 'long'
		})
	};
}
