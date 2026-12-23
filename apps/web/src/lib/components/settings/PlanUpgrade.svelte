<!--
	PostCC: where an organization on the free plan chooses a paid one. Shown
	only when the server can take payment; the choice opens the checkout page,
	which starts the payment for the current Workspace's organization.
-->
<script lang="ts">
	import { goto } from '$app/navigation';
	import { Button } from '@openpost/ui/components/button';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { checkoutPathForPlan, type BillingPeriod } from '#lib/billing.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { planName } from '#lib/instance-user-plan.ts';
	import { m } from '#lib/paraglide/messages.js';
	import {
		billingPlanDescription,
		billingPlanLimitLabel
	} from '#lib/settings/plan-presentation.ts';
	import { billingPlans } from '#lib/settings/settings-data.ts';

	let {
		canManage,
		trialRunning
	}: {
		/** Only an owner or admin of the organization may start a payment. */
		canManage: boolean;
		trialRunning: boolean;
	} = $props();

	let period = $state<BillingPeriod>('monthly');
	let opening = $state('');

	const price = (amount: number) =>
		new Intl.NumberFormat(getLocaleTag(), {
			style: 'currency',
			currency: 'USD',
			maximumFractionDigits: 0
		}).format(amount);

	const plans = $derived(
		billingPlans.map((plan) => ({
			id: plan.id,
			featured: plan.featured,
			name: planName(plan.id),
			description: billingPlanDescription(plan.id),
			// A year is shown as what it comes to per month, with the yearly charge beside it.
			perMonth: price(period === 'annual' ? plan.annualPriceUSD / 12 : plan.monthlyPriceUSD),
			perYear: price(plan.annualPriceUSD),
			saving: Math.round((1 - plan.annualPriceUSD / (plan.monthlyPriceUSD * 12)) * 100),
			workspaces: billingPlanLimitLabel({ kind: 'workspaces', count: plan.workspaces }),
			limits: plan.limits.map(billingPlanLimitLabel)
		}))
	);

	async function choose(planID: string) {
		if (!canManage || opening) return;
		opening = planID;
		try {
			await goto(resolveAppPath(checkoutPathForPlan(planID, period)));
		} finally {
			opening = '';
		}
	}
</script>

<section
	class="rounded-xl border bg-card p-4 md:p-6"
	aria-labelledby="plan-upgrade-title"
	data-testid="plan-upgrade"
>
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div class="min-w-0">
			<h3 id="plan-upgrade-title" class="font-semibold">{m.plan_upgrade_title()}</h3>
			<p class="mt-1 text-sm text-muted-foreground">{m.plan_upgrade_lead()}</p>
		</div>
		<div class="flex rounded-lg bg-muted p-1" role="group" aria-label={m.checkout_billing_period()}>
			<Button
				type="button"
				variant={period === 'monthly' ? 'default' : 'ghost'}
				size="sm"
				class="min-h-11 md:min-h-8"
				aria-pressed={period === 'monthly'}
				onclick={() => (period = 'monthly')}>{m.checkout_monthly()}</Button
			>
			<Button
				type="button"
				variant={period === 'annual' ? 'default' : 'ghost'}
				size="sm"
				class="min-h-11 md:min-h-8"
				aria-pressed={period === 'annual'}
				onclick={() => (period = 'annual')}>{m.checkout_annual()}</Button
			>
		</div>
	</div>

	<p class="mt-3 text-xs text-muted-foreground">{m.settings_plan_price_estimate_note()}</p>
	<ul class="mt-2 grid gap-3 lg:grid-cols-3">
		{#each plans as plan (plan.id)}
			<li
				class={`flex flex-col rounded-lg border p-4 ${plan.featured ? 'border-primary bg-primary/5' : 'bg-background'}`}
				data-plan={plan.id}
			>
				<h4 class="font-semibold">{plan.name}</h4>
				<p class="min-h-10 text-sm text-muted-foreground">{plan.description}</p>
				<p class="mt-3">
					<span class="text-2xl font-semibold tracking-tight">{plan.perMonth}</span>
					<span class="text-sm text-muted-foreground">{m.settings_price_per_month()}</span>
				</p>
				<p class="min-h-5 text-xs text-muted-foreground">
					{#if period === 'annual'}
						{m.plan_upgrade_yearly({ amount: plan.perYear, percent: plan.saving })}
					{/if}
				</p>
				<p class="mt-3 text-sm">{plan.workspaces}</p>
				<ul class="mt-1 mb-4 space-y-1 text-sm text-muted-foreground">
					{#each plan.limits as limit (limit)}
						<li>{limit}</li>
					{/each}
				</ul>
				<Button
					class="mt-auto min-h-11 w-full md:min-h-9"
					variant={plan.featured ? 'default' : 'outline'}
					disabled={!canManage || Boolean(opening)}
					title={canManage ? undefined : m.plan_upgrade_owner_only()}
					onclick={() => void choose(plan.id)}
				>
					{m.settings_choose_named_plan({ plan: plan.name })}
				</Button>
			</li>
		{/each}
	</ul>

	<div class="mt-4 space-y-1 text-xs text-muted-foreground">
		{#if !canManage}
			<p class="text-sm text-foreground">{m.plan_upgrade_owner_only()}</p>
		{/if}
		{#if trialRunning}
			<p>{m.plan_upgrade_ends_trial()}</p>
		{/if}
	</div>
</section>
