// One limit of a plan with what is used of it, as the plan pages show it.
import { formatBytes } from '#lib/byte-size.ts';
import { getLocaleTag } from '#lib/i18n.ts';
import { m } from '#lib/paraglide/messages.js';
import type { AllowanceItem } from '#lib/query/allowance.ts';

function label(key: AllowanceItem['key']): string {
	if (key === 'social_accounts') return m.common_accounts();
	if (key === 'team_members') return m.settings_members();
	if (key === 'ai_actions_monthly') return m.plan_usage_ai();
	return m.plan_usage_storage();
}

// Plan limits are decimal: 5 GB is 5,000,000,000 bytes.
export function planUsageAmount(key: AllowanceItem['key'], value: number): string {
	return key === 'media_bytes_stored'
		? (formatBytes(value, { base: 'si', locale: getLocaleTag() }) ?? String(value))
		: String(value);
}

export type PlanUsageRow = ReturnType<typeof planUsageRow>;

export function planUsageRow(item: AllowanceItem) {
	const taken = item.used;
	// A plan for one person is not a member limit that has been used up.
	const alone = item.key === 'team_members' && !item.unlimited && item.limit === 1 && taken <= 1;
	return {
		item,
		alone,
		label: label(item.key),
		taken,
		share: item.unlimited || item.limit <= 0 ? 1 : Math.min(1, taken / item.limit),
		text: alone
			? m.plan_pick_alone()
			: item.unlimited
				? m.plan_usage_no_limit({ used: planUsageAmount(item.key, taken) })
				: m.plan_usage_amount({
						used: planUsageAmount(item.key, taken),
						limit: planUsageAmount(item.key, item.limit)
					}),
		full: !item.unlimited && taken >= item.limit
	};
}
