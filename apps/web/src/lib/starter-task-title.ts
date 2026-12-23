import { m } from '#lib/paraglide/messages.js';

/** The short name of a starter task, shared by Home and the plan page. */
export function starterTaskTitle(key: string): string {
	if (key === 'first_draft') return m.home_task_draft();
	if (key === 'first_account') return m.common_connect_an_account();
	if (key === 'first_post') return m.home_step_publish();
	if (key === 'weekly_goal') return m.home_task_goal();
	if (key === 'invite_colleague') return m.home_task_invite();
	if (key === 'second_language') return m.home_task_language();
	if (key === 'second_platform') return m.home_task_platform();
	return m.home_task_busy_week();
}
