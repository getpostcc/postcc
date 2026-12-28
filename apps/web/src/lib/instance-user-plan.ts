import { m } from '#lib/paraglide/messages.js';

/**
 * The name people see for one plan ID. The IDs are older than the names:
 * `founder` is Starter, `team` is Pro and `agency` is Team.
 */
export function planName(planID: string) {
	if (planID === 'starter') return m.settings_plan_starter();
	if (planID === 'founder') return m.settings_plan_starter();
	if (planID === 'pro') return m.settings_plan_pro();
	if (planID === 'team') return m.settings_plan_pro();
	if (planID === 'agency') return m.common_team();
	if (planID === 'selfhost') return m.settings_instance_plan_self_hosted();
	return planID;
}

/** One label for a user's plans. */
export function instancePlanLabel(planIDs: readonly string[]) {
	return planIDs.length ? planIDs.map(planName).join(', ') : m.settings_no_active_plan();
}
