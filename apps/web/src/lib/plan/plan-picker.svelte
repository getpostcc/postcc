<!-- The first step of the plan dialog: which plan, and paid by the month or by the year. -->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { purchaseTerms } from '@openpost/plan-catalog';
	import { planOfferQueryOptions } from '@openpost/query-catalog';
	import { Button } from '@openpost/ui/components/button';
	import * as Dialog from '@openpost/ui/components/dialog';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { billingQueryAPI } from '#lib/query/billing.ts';
	import { planDialog } from './plan-dialog-state.svelte.ts';
	import {
		asPlanID,
		dayLabel,
		dollars,
		periodPrice,
		planByID,
		plans,
		type BillingPeriod,
		type HostedPlanID
	} from './plans.ts';
	import PlanCards from './plan-cards.svelte';
	import WaitingPost from './waiting-post.svelte';

	let { workspaceId, onLater }: { workspaceId: string; onLater: () => void } = $props();

	const offerQuery = createQuery(() => planOfferQueryOptions(billingQueryAPI, workspaceId));
	const offer = $derived(offerQuery.data);
	// Until the offer is here the catalogue's own trial shows; most people still have it.
	const trialDays = $derived(offer?.trial_days ?? purchaseTerms.trial_days);
	const firstCharge = $derived(
		offer?.first_charge_at ?? new Date(Date.now() + trialDays * 86_400_000)
	);
	const suggested = $derived(asPlanID(offer?.suggested_plan_id));

	let chosen = $state<HostedPlanID | undefined>(planDialog.picked?.plan);
	let period = $state<BillingPeriod>(planDialog.picked?.period ?? 'monthly');
	const planID = $derived(chosen ?? suggested ?? plans[0].id);
	const price = $derived(dollars(periodPrice(planByID(planID), period)));
	const then = $derived(
		period === 'annual'
			? m.plan_pick_then_annual({ price, date: dayLabel(firstCharge) })
			: m.plan_pick_then_monthly({ price, date: dayLabel(firstCharge) })
	);
	const blocked = $derived.by(() => {
		if (!offer) return '';
		if (!offer.on_sale) return m.plan_pick_not_on_sale();
		if (offer.can_manage_billing) return '';
		return m.plan_pick_ask({ people: (offer.ask_people ?? []).join(', ') });
	});
</script>

<div class="flex min-h-0 flex-col" data-testid="plan-picker">
	<div class="grid content-start gap-4 px-5 pt-6 pb-4 sm:gap-6 sm:px-9 sm:pt-8">
		<Dialog.Header class="gap-1.5 pe-10 text-start sm:text-start">
			<Dialog.Title
				class="text-xl! leading-7! font-bold! tracking-tight text-balance sm:text-[28px]! sm:leading-9!"
			>
				{trialDays > 0 ? m.plan_pick_title_trial({ days: trialDays }) : m.plan_pick_title()}
			</Dialog.Title>
			<Dialog.Description class="text-sm! leading-6! text-pretty sm:text-base!">
				{trialDays > 0
					? m.plan_pick_lead_trial({ date: dayLabel(firstCharge) })
					: m.plan_pick_lead()}
			</Dialog.Description>
		</Dialog.Header>

		<WaitingPost {workspaceId} />
		{#if blocked}
			<InlineNotice tone="info" message={blocked} />
		{:else if offerQuery.isError}
			<InlineNotice tone="error" message={m.settings_billing_load_failed()}>
				{#snippet actions()}
					<Button variant="outline" size="sm" onclick={() => void offerQuery.refetch()}
						>{m.common_retry()}</Button
					>
				{/snippet}
			</InlineNotice>
		{/if}

		<PlanCards bind:planID={() => planID, (id) => (chosen = id)} bind:period {suggested} />

		<p class="text-center text-[13px] leading-5 text-balance text-muted-foreground sm:text-[15px]">
			<span class="sm:hidden">{m.plan_pick_every_short()}</span>
			<span class="hidden sm:inline">{m.plan_pick_every()}</span>
		</p>
	</div>

	<!-- The price and the way on stay in sight on a phone. -->
	<div
		class="sticky bottom-0 mt-auto flex flex-col gap-3 border-t bg-card px-5 pt-3 pb-[max(1.25rem,env(safe-area-inset-bottom))] sm:mx-9 sm:flex-row sm:items-center sm:px-0 sm:py-6"
	>
		<div class="flex min-w-0 flex-1 items-baseline justify-between gap-3 sm:block">
			<p class="shrink-0 text-lg font-bold whitespace-nowrap sm:text-2xl" data-testid="plan-today">
				{m.plan_pick_today({ price: trialDays > 0 ? dollars(0) : price })}
			</p>
			<p class="text-end text-[13px] text-muted-foreground sm:mt-0.5 sm:text-start sm:text-[15px]">
				{trialDays > 0 ? then : m.plan_pay_tax()}
			</p>
		</div>
		<div class="flex gap-2 max-sm:flex-col-reverse">
			<Button variant="ghost" class="min-h-11 text-sm sm:min-h-12 sm:text-base" onclick={onLater}
				>{m.plan_pick_later()}</Button
			>
			<Button
				class="min-h-11 px-6 text-sm font-semibold sm:min-h-12 sm:px-8 sm:text-base"
				disabled={Boolean(blocked) || !offer}
				onclick={() => planDialog.pay({ plan: planID, period })}
				data-testid="plan-continue">{m.plan_pick_continue()}</Button
			>
		</div>
	</div>
</div>
