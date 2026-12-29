// The three plans as the plan dialog and the plan page show them. Every number
// comes from packages/plan-catalog/src/catalog.json.
import {
	billingPeriods,
	hostedPlanIDs,
	planCatalog,
	type BillingPeriod,
	type HostedPlanDefinition,
	type HostedPlanID
} from '@openpost/plan-catalog';
import { getLocaleTag } from '#lib/i18n.ts';
import { m } from '#lib/paraglide/messages.js';
import { formatWorkspaceTime } from '#lib/workspace-time.ts';

export { billingPeriods, type BillingPeriod, type HostedPlanID };

/** What somebody chose: a plan, paid by the month or by the year. */
export interface PlanOrder {
	plan: HostedPlanID;
	period: BillingPeriod;
}

export const plans: readonly HostedPlanDefinition[] = planCatalog.plans;

export function planByID(id: HostedPlanID): HostedPlanDefinition {
	return plans.find((plan) => plan.id === id) ?? plans[0];
}

export function asPlanID(value: string | null | undefined): HostedPlanID | undefined {
	return hostedPlanIDs.find((id) => id === value);
}

/** What one payment of the period costs, before tax. */
export function periodPrice(plan: HostedPlanDefinition, period: BillingPeriod): number {
	return period === 'annual' ? plan.annual_price_usd : plan.monthly_price_usd;
}

/**
 * An amount in US dollars as "$19", with cents only when there are some. Arabic
 * writes "US$" even for the narrow symbol, which falls apart to "$US" from right
 * to left.
 */
export function dollars(amount: number): string {
	return new Intl.NumberFormat(getLocaleTag(), {
		style: 'currency',
		currency: 'USD',
		currencyDisplay: 'narrowSymbol',
		minimumFractionDigits: Number.isInteger(amount) ? 0 : 2,
		maximumFractionDigits: 2
	})
		.format(amount)
		.replace('US$', '$');
}

/** An amount the payment provider worked out, in the currency's smallest unit. */
export function providerAmount(amount: number, currency: string): string {
	const options = { style: 'currency', currency, currencyDisplay: 'narrowSymbol' } as const;
	const digits = new Intl.NumberFormat('en', options).resolvedOptions().maximumFractionDigits ?? 2;
	const value = amount / 10 ** digits;
	return new Intl.NumberFormat(getLocaleTag(), {
		...options,
		minimumFractionDigits: Number.isInteger(value) ? 0 : digits
	}).format(value);
}

/**
 * A day in the reader's language: "January 10", "1月10日". Russian ends a full
 * date with "г.", which doubles the full stop of the sentence it stands in.
 */
export function dayLabel(value: string | Date, withYear = false): string {
	return formatWorkspaceTime(value, {
		month: 'long',
		day: 'numeric',
		year: withYear ? 'numeric' : undefined
	}).replace(/\s*г\.$/u, '');
}

/** A day and hour in the reader's language: "January 10 at 4:30 PM", "1月10日 16:30". */
export function momentLabel(value: string): string {
	return formatWorkspaceTime(value, {
		month: 'long',
		day: 'numeric',
		hour: 'numeric',
		minute: '2-digit'
	});
}

/** What a plan includes, one line each, the accounts first. */
export function planLines(plan: HostedPlanDefinition): string[] {
	return [
		m.analytics_account_total({ count: String(plan.limits.social_accounts) }),
		plan.limits.team_members === undefined ? m.plan_pick_team() : m.plan_pick_alone(),
		m.plan_pick_posts()
	];
}
