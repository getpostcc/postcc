<!--
	Plan and usage of a hosted organization: where its plan stands and what
	happens next, what is used of it, the way to another plan, how to pay, and
	how to cancel. A plan that was given says so and speaks of no money.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { purchaseTerms } from '@openpost/plan-catalog';
	import { billingStatusQueryOptions, planOfferQueryOptions } from '@openpost/query-catalog';
	import { Button } from '@openpost/ui/components/button';
	import AsyncActionButton from '#lib/components/async-action-button.svelte';
	import DestructiveConfirmDialog from '#lib/components/destructive-confirm-dialog.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import PageLoading from '#lib/components/page-loading.svelte';
	import SectionHeader from '#lib/components/section-header.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { planName } from '#lib/instance-user-plan.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { cancelPlan, keepPlan, refreshPlan } from '#lib/plan/checkout.ts';
	import PlanCards from '#lib/plan/plan-cards.svelte';
	import { planDialog } from '#lib/plan/plan-dialog-state.svelte.ts';
	import {
		asPlanID,
		dayLabel,
		momentLabel,
		dollars,
		periodPrice,
		planByID,
		type BillingPeriod,
		type HostedPlanID
	} from '#lib/plan/plans.ts';
	import { phoneStore } from '#lib/plan/phone-store.ts';
	import { openPortal, type PortalPurpose } from '#lib/plan/portal.ts';
	import { workspaceAllowanceQuery } from '#lib/query/allowance.ts';
	import { billingQueryAPI } from '#lib/query/billing.ts';
	import {
		registerSettingsInitialLoad,
		SETTINGS_INITIAL_LOAD_PARTICIPANT
	} from '#lib/settings-initial-load.svelte.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { showToast } from '#lib/toast.ts';
	import PlanChangeDialog from './PlanChangeDialog.svelte';
	import PlanUsageBars from './PlanUsageBars.svelte';

	const workspaceId = $derived(workspaceCtx.currentWorkspace?.id ?? '');
	const allowanceQuery = createQuery(() => workspaceAllowanceQuery(workspaceId));
	const allowance = $derived(allowanceQuery.data);
	const standing = $derived(allowance?.standing);
	const planState = $derived(standing?.state);
	const reportInitialLoad = registerSettingsInitialLoad(SETTINGS_INITIAL_LOAD_PARTICIPANT.billing);
	$effect(() => reportInitialLoad(Boolean(workspaceId) && allowanceQuery.isPending));

	const billed = $derived(
		planState === 'trialing' || planState === 'active' || planState === 'past_due'
	);
	const runs = $derived(planState === 'trialing' || planState === 'active');
	const chooses = $derived(planState === 'none' || planState === 'ended');
	const offerQuery = createQuery(() => ({
		...planOfferQueryOptions(billingQueryAPI, workspaceId),
		enabled: chooses && Boolean(workspaceId)
	}));
	const billingQuery = createQuery(() => ({
		...billingStatusQueryOptions(billingQueryAPI, workspaceId),
		enabled: Boolean(workspaceId) && billed
	}));
	const billingEmail = $derived(billingQuery.data?.billing_contact_email ?? '');

	// While a payment is missing no plan is in force, but the customer still has one.
	const currentPlan = $derived(standing?.plan_id ?? allowance?.planId ?? '');
	const plan = $derived(asPlanID(currentPlan));
	const period = $derived<BillingPeriod>(standing?.billing_period ?? 'monthly');
	const price = $derived(plan ? dollars(periodPrice(planByID(plan), period)) : '');
	const endsAt = $derived(standing?.ends_at ? dayLabel(standing.ends_at, true) : '');
	const store = $derived(phoneStore(standing?.provider));

	const title = $derived.by(() => {
		if (planState === 'none') return m.plan_page_none();
		if (planState === 'ended') return m.plan_page_ended();
		return planName(currentPlan);
	});
	const badge = $derived.by(() => {
		if (planState === 'gift') return m.plan_page_gift();
		if (planState === 'past_due') return m.plan_page_past_due();
		if (standing?.cancel_at_period_end) return m.settings_billing_status_canceled();
		if (planState === 'trialing') return m.plan_page_trialing();
		return '';
	});
	// What happens next, in one or two sentences.
	const next = $derived.by(() => {
		if (!standing) return '';
		if (planState === 'gift') return m.plan_page_gift_text();
		if (planState === 'past_due') {
			return standing.grace_ends_at
				? m.plan_page_grace_text({ date: momentLabel(standing.grace_ends_at) })
				: m.plan_page_past_due_text();
		}
		if (planState === 'ended') {
			return standing.ended_at
				? m.plan_page_ended_text({ date: dayLabel(standing.ended_at, true) })
				: m.plan_page_ended_text_undated();
		}
		if (planState === 'none') {
			if (!standing.on_sale) return m.plan_pick_not_on_sale();
			const days = offerQuery.data?.trial_days ?? purchaseTerms.trial_days;
			return days > 0
				? m.plan_page_none_text({ days: String(days) })
				: m.plan_page_none_text_paid();
		}
		if (standing.cancel_at_period_end) return m.plan_page_canceled_text({ date: endsAt });
		// A store has its own price, in the customer's money and with the tax.
		if (store) {
			return planState === 'trialing'
				? m.plan_store_trial({ store: store.name, date: endsAt })
				: m.plan_store_renews({ store: store.name, date: endsAt });
		}
		if (planState === 'trialing') {
			return period === 'annual'
				? m.plan_page_trial_annual({ price, date: endsAt })
				: m.plan_page_trial_monthly({ price, date: endsAt });
		}
		return period === 'annual'
			? m.plan_page_renews_annual({ price, date: endsAt })
			: m.plan_page_renews_monthly({ price, date: endsAt });
	});

	let failure = $state('');
	let leavingFor = $state<PortalPurpose | ''>('');
	let cancelOpen = $state(false);
	let choosing = $state(false);
	let nextPlan = $state<HostedPlanID>('founder');
	let nextPeriod = $state<BillingPeriod>('monthly');
	let changeOpen = $state(false);

	async function visitPortal(purpose: PortalPurpose) {
		if (leavingFor) return;
		leavingFor = purpose;
		failure = '';
		try {
			await openPortal(workspaceId, purpose);
		} catch (cause) {
			failure = toUserMessage(cause, m.settings_action_failed());
			leavingFor = '';
		}
	}

	async function cancel() {
		try {
			const until = await cancelPlan(workspaceId);
			showToast(m.plan_page_canceled_done({ date: dayLabel(until) }), 'success');
			return { ok: true as const };
		} catch (cause) {
			return { ok: false as const, message: toUserMessage(cause, m.settings_action_failed()) };
		}
	}

	async function keep() {
		failure = '';
		try {
			await keepPlan(workspaceId);
			showToast(m.plan_page_kept(), 'success');
		} catch (cause) {
			failure = toUserMessage(cause, m.settings_action_failed());
		}
	}

	function choose() {
		nextPlan = plan ?? 'founder';
		nextPeriod = period;
		choosing = !choosing;
	}

	async function changed(id: string) {
		choosing = false;
		showToast(m.plan_change_done({ plan: planName(id) }), 'success');
		await refreshPlan(workspaceId);
	}

	// The customer's page is another site; what was changed there shows on the way back.
	function comeBack() {
		leavingFor = '';
		if (document.visibilityState === 'visible' && billed) void refreshPlan(workspaceId);
	}
</script>

<svelte:window onpageshow={(event) => event.persisted && comeBack()} />

{#snippet card(name: string, children: import('svelte').Snippet)}
	<section class="rounded-xl border bg-card p-4 md:p-6" data-testid={name}>
		{@render children()}
	</section>
{/snippet}

<SectionHeader title={m.settings_plan()} class="mb-4" />

{#if allowanceQuery.isError && !allowance}
	<InlineNotice tone="error" message={m.settings_billing_load_failed()}>
		{#snippet actions()}
			<Button variant="outline" size="sm" onclick={() => void allowanceQuery.refetch()}
				>{m.common_retry()}</Button
			>
		{/snippet}
	</InlineNotice>
{:else if !allowance || !standing}
	<PageLoading layout="grid" label={m.common_loading()} items={2} />
{:else}
	<div class="grid gap-4" data-plan-state={planState}>
		{#if failure}<InlineNotice tone="error" message={failure} />{/if}

		{#snippet current()}
			<div class="flex flex-wrap items-start justify-between gap-x-6 gap-y-4">
				<div class="min-w-0 flex-1 basis-72">
					<h3
						class="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-2xl font-bold tracking-tight"
					>
						{title}
						{#if badge}
							<span
								class={[
									'rounded-md px-2 py-0.5 text-xs font-semibold tracking-normal',
									planState === 'past_due'
										? 'bg-destructive/10 text-destructive'
										: 'bg-primary/12 text-primary'
								]}
								data-testid="plan-badge">{badge}</span
							>
						{/if}
					</h3>
					<p
						class="mt-2 max-w-prose text-sm leading-6 text-muted-foreground"
						data-testid="plan-next"
					>
						{next}
					</p>
				</div>
				<div class="flex flex-wrap gap-2">
					{#if chooses && standing.on_sale}
						<Button class="min-h-11 px-6 md:min-h-10" onclick={() => planDialog.show()}
							>{m.plan_pick_title()}</Button
						>
					{:else if store && billed}
						<Button
							variant={planState === 'past_due' ? 'default' : 'outline'}
							class="min-h-11 md:min-h-10"
							href={store.href}
							target="_blank"
							rel="noopener noreferrer">{m.plan_store_manage({ store: store.name })}</Button
						>
					{:else if planState === 'past_due'}
						<Button
							class="min-h-11 md:min-h-10"
							disabled={Boolean(leavingFor)}
							onclick={() => void visitPortal('update_payment_method')}
							>{m.common_update_payment_method()}</Button
						>
					{:else if runs && standing.cancel_at_period_end}
						<AsyncActionButton
							class="min-h-11 md:min-h-10"
							label={m.plan_page_keep()}
							onclick={keep}
						/>
					{:else if runs}
						<Button
							variant="outline"
							class="min-h-11 md:min-h-10"
							aria-expanded={choosing}
							onclick={choose}>{m.settings_instance_change_plan()}</Button
						>
					{/if}
				</div>
			</div>
			{#if choosing && runs && plan}
				<div class="mt-6 grid gap-4 border-t pt-6" data-testid="plan-change-choice">
					<PlanCards bind:planID={nextPlan} bind:period={nextPeriod} current={plan} />
					<div class="flex justify-end gap-2">
						<Button variant="ghost" class="min-h-11 md:min-h-10" onclick={() => (choosing = false)}
							>{m.common_cancel()}</Button
						>
						<Button
							class="min-h-11 md:min-h-10"
							disabled={nextPlan === plan && nextPeriod === period}
							onclick={() => (changeOpen = true)}
							>{m.plan_change_switch({ plan: planName(nextPlan) })}</Button
						>
					</div>
				</div>
			{/if}
		{/snippet}
		{@render card('plan-current', current)}

		{#snippet usage()}
			<h3 class="mb-4 font-semibold">{m.plan_page_usage()}</h3>
			<PlanUsageBars {allowance} />
		{/snippet}
		{@render card('plan-usage', usage)}

		{#if billed && store}
			<p class="px-1 text-sm leading-6 text-muted-foreground" data-testid="plan-store">
				{m.plan_store_text({ store: store.name })}
			</p>
		{:else if billed}
			{#snippet payment()}
				<h3 class="font-semibold">{m.plan_page_payment()}</h3>
				<p class="mt-1 text-sm leading-6 text-muted-foreground">
					{billingEmail
						? m.plan_page_payment_email({ email: billingEmail })
						: m.plan_page_payment_text()}
				</p>
				<div class="mt-4 flex flex-wrap gap-2">
					<!-- With a failed payment this button leads the page already. -->
					{#if planState !== 'past_due'}
						<Button
							variant="outline"
							class="min-h-11 md:min-h-9"
							disabled={Boolean(leavingFor)}
							onclick={() => void visitPortal('update_payment_method')}
							>{m.common_update_payment_method()}</Button
						>
					{/if}
					<Button
						variant="outline"
						class="min-h-11 md:min-h-9"
						disabled={Boolean(leavingFor)}
						onclick={() => void visitPortal('invoices')}
						>{m.settings_view_invoices_receipts()}</Button
					>
					<Button
						variant="outline"
						class="min-h-11 md:min-h-9"
						disabled={Boolean(leavingFor)}
						onclick={() => void visitPortal('billing_details')}
						>{m.settings_update_billing_details()}</Button
					>
				</div>
			{/snippet}
			{@render card('plan-payment-settings', payment)}
		{/if}

		{#if billed && !store && !standing.cancel_at_period_end}
			<p class="px-1 text-sm text-muted-foreground">
				{m.plan_page_cancel_note()}
				<button
					type="button"
					class="ms-1 rounded-sm font-medium text-foreground underline underline-offset-4 hover:no-underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none max-md:min-h-11"
					onclick={() => (cancelOpen = true)}
					data-testid="plan-cancel">{m.plan_page_cancel()}</button
				>
			</p>
		{/if}
	</div>

	<DestructiveConfirmDialog
		bind:open={cancelOpen}
		title={m.plan_page_cancel()}
		description={planState === 'past_due'
			? m.plan_page_cancel_now()
			: planState === 'trialing'
				? m.plan_page_cancel_trial({ date: endsAt })
				: m.plan_page_cancel_paid({ date: endsAt })}
		consequences={[
			m.plan_page_cancel_stops(),
			m.plan_page_cancel_keeps(),
			...(planState === 'active'
				? [m.plan_page_cancel_refund({ days: String(purchaseTerms.refund_days) })]
				: [])
		]}
		confirmLabel={m.plan_page_cancel()}
		cancelLabel={m.plan_page_cancel_not()}
		onConfirm={cancel}
	/>
	{#if runs}
		<PlanChangeDialog
			bind:open={changeOpen}
			{workspaceId}
			planId={nextPlan}
			period={nextPeriod}
			onChanged={changed}
			onUpdatePayment={() => void visitPortal('update_payment_method')}
		/>
	{/if}
{/if}
