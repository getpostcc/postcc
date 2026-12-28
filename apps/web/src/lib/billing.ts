import type { ReadonlyURLSearchParams } from '$app/state';
import {
	billingPeriods,
	hostedPlanIDs,
	planCatalog,
	type BillingPeriod,
	type HostedPlanID
} from '@openpost/plan-catalog';

export { billingPeriods, hostedPlanIDs, planCatalog, type BillingPeriod, type HostedPlanID };

export interface HostedPlan {
	id: HostedPlanID;
	name: string;
	description: string;
	monthlyPriceUSD: number;
	annualPriceUSD: number;
	featured?: boolean;
	bestFor: string;
}

export const hostedPlans: readonly HostedPlan[] = planCatalog.plans.map((plan) => ({
	id: plan.id,
	name: plan.name,
	description: plan.description,
	monthlyPriceUSD: plan.monthly_price_usd,
	annualPriceUSD: plan.annual_price_usd,
	featured: plan.featured,
	bestFor: plan.best_for
}));

const hostedPlanIDSet = new Set<string>(hostedPlanIDs);
const billingPeriodSet = new Set<string>(billingPeriods);
const paddleTransactionIDPattern = /^txn_[A-Za-z0-9]{8,120}$/;

function isHostedPlanID(value: string): value is HostedPlanID {
	return hostedPlanIDSet.has(value);
}

function isBillingPeriod(value: string): value is BillingPeriod {
	return billingPeriodSet.has(value);
}

export function normalizeHostedPlanID(planID: string | null | undefined): HostedPlanID | '' {
	const normalized = planID?.trim().toLowerCase() ?? '';
	return isHostedPlanID(normalized) ? normalized : '';
}

export function normalizeBillingPeriod(period: string | null | undefined): BillingPeriod | '' {
	const normalized = period?.trim().toLowerCase() ?? '';
	return isBillingPeriod(normalized) ? normalized : '';
}

export function hostedPlanFromSearchParams(
	searchParams: ReadonlyURLSearchParams
): HostedPlanID | '' {
	return normalizeHostedPlanID(searchParams.get('plan'));
}

export function billingPeriodFromSearchParams(
	searchParams: ReadonlyURLSearchParams
): BillingPeriod | '' {
	return normalizeBillingPeriod(searchParams.get('billing_period'));
}

export function paddleTransactionIDFromSearchParams(searchParams: ReadonlyURLSearchParams): string {
	const transactionID = searchParams.get('_ptxn')?.trim() ?? '';
	return paddleTransactionIDPattern.test(transactionID) ? transactionID : '';
}

export function planPriceUSD(plan: HostedPlan, period: BillingPeriod): number {
	return period === 'annual' ? plan.annualPriceUSD : plan.monthlyPriceUSD;
}

export function onboardingPathForPlan(
	planID: string | null | undefined,
	period: string | null | undefined
): string {
	const normalizedPlan = normalizeHostedPlanID(planID);
	const normalizedPeriod = normalizeBillingPeriod(period);
	if (!normalizedPlan || !normalizedPeriod) return '';
	const query = new URLSearchParams({ plan: normalizedPlan, billing_period: normalizedPeriod });
	return `/onboarding?${query}`;
}
