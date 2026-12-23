// How a paid plan is described on the plan pages: its one-line description and
// each of its limits, in the reader's language.
import { getLocaleTag } from '#lib/i18n.ts';
import { m } from '#lib/paraglide/messages.js';

export function billingPlanDescription(planID: string) {
	if (planID === 'founder') return m.settings_plan_founder_description();
	if (planID === 'team') return m.settings_plan_team_description();
	if (planID === 'agency') return m.settings_plan_agency_description();
	return '';
}

export function billingPlanLimitLabel(limit: { readonly kind: string; readonly count: number }) {
	const value = new Intl.NumberFormat(getLocaleTag()).format(limit.count);
	if (limit.kind === 'workspaces') {
		return limit.count === 1
			? m.settings_plan_limit_workspace_one()
			: m.settings_plan_limit_workspaces({ value });
	}
	if (limit.kind === 'social_accounts') {
		return limit.count === 1
			? m.settings_plan_limit_social_account_one()
			: m.settings_plan_limit_social_accounts({ value });
	}
	if (limit.kind === 'scheduled_posts_monthly') {
		return m.settings_plan_limit_scheduled_posts({ value });
	}
	if (limit.kind === 'unlimited_posts') return m.settings_plan_limit_unlimited_posts();
	if (limit.kind === 'media_gb') return m.settings_plan_limit_media({ value });
	if (limit.kind === 'included_seats') return m.settings_plan_limit_seats({ value });
	return value;
}
