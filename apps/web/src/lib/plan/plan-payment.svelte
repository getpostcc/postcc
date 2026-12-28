<!--
	The second step of the plan dialog: Paddle's payment form beside what is
	bought. Nothing of ours may cover Paddle's form, or the seller and the terms
	it names.
-->
<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { createQuery } from '@tanstack/svelte-query';
	import { mode } from 'mode-watcher';
	import type { Paddle, PaddleEventData } from '@paddle/paddle-js';
	import { purchaseTerms } from '@openpost/plan-catalog';
	import { planOfferQueryOptions } from '@openpost/query-catalog';
	import { captureTelemetryEvent } from '@openpost/telemetry';
	import { Button } from '@openpost/ui/components/button';
	import * as Dialog from '@openpost/ui/components/dialog';
	import { Skeleton } from '@openpost/ui/components/skeleton';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { planName } from '#lib/instance-user-plan.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { workspaceAllowanceQuery } from '#lib/query/allowance.ts';
	import { billingQueryAPI } from '#lib/query/billing.ts';
	import { showToast } from '#lib/toast.ts';
	import {
		checkoutStatus,
		loadPaddle,
		openPaddle,
		refreshPlan,
		refusedText,
		startCheckout,
		type Checkout
	} from './checkout.ts';
	import { keepSend } from './kept-send.ts';
	import { planDialog } from './plan-dialog-state.svelte.ts';
	import { dayLabel, dollars, periodPrice, planByID, type PlanOrder } from './plans.ts';
	import WaitingPost from './waiting-post.svelte';

	let { order, workspaceId }: { order: PlanOrder; workspaceId: string } = $props();

	const FRAME = 'plan-payment-frame';
	const CONFIRM_FOR = 60_000;
	const CONFIRM_EVERY = 1500;

	let step = $state<'loading' | 'open' | 'confirming' | 'slow' | 'failed'>('loading');
	// The plan runs already, so there is nothing to pay again.
	let hasPlan = $state(false);
	let failure = $state('');
	let checkout = $state.raw<Checkout | undefined>();
	let paddle: Paddle | undefined;
	let gone = false;

	const price = $derived(dollars(periodPrice(planByID(order.plan), order.period)));
	// What the plans before this step were offered with stands until the order is
	// open. An order without days of trial has none, and is paid today.
	const offerQuery = createQuery(() => planOfferQueryOptions(billingQueryAPI, workspaceId));
	const trialDays = $derived(
		checkout
			? (checkout.trial_days ?? 0)
			: (offerQuery.data?.trial_days ?? purchaseTerms.trial_days)
	);
	const trial = $derived(trialDays > 0);
	const firstCharge = $derived(
		dayLabel(checkout?.first_charge_at ?? new Date(Date.now() + trialDays * 86_400_000))
	);
	const yearly = $derived(order.period === 'annual');
	const renews = $derived.by(() => {
		if (trial) {
			return yearly
				? m.plan_pay_renews_annual({ price, date: firstCharge })
				: m.plan_pay_renews_monthly({ price, date: firstCharge });
		}
		return yearly
			? m.plan_pay_renews_now_annual({ price })
			: m.plan_pay_renews_now_monthly({ price });
	});
	const promises = $derived([
		...(trial ? [m.plan_pay_mail(), m.plan_pay_free_cancel()] : []),
		m.plan_pay_where(),
		...(trial ? [] : [m.plan_pay_refund({ days: String(purchaseTerms.refund_days) })])
	]);

	function onPaddleEvent(event: PaddleEventData) {
		if (event.name === 'checkout.completed') void confirm();
		if (gone) return;
		if (event.name === 'checkout.loaded') step = 'open';
		if (event.name === 'checkout.error' && step === 'loading') {
			failure = m.checkout_embed_failed();
			step = 'failed';
		}
	}

	async function start() {
		step = 'loading';
		failure = '';
		try {
			const [ready, opened] = await Promise.all([
				paddle ?? loadPaddle(onPaddleEvent),
				startCheckout(workspaceId, order)
			]);
			if (gone || !opened.transaction_id) return;
			paddle = ready;
			checkout = opened;
			const { publicationId, kind, again } = planDialog.sending ?? {};
			if (opened.id && publicationId && again && kind && kind !== 'reply') {
				keepSend({ attemptId: opened.id, workspaceId, publicationId, kind, ...again });
			}
			captureTelemetryEvent('billing checkout opened', {
				plan_id: order.plan,
				billing_period: order.period
			});
			openPaddle(ready, {
				frame: FRAME,
				dark: mode.current === 'dark',
				transactionId: opened.transaction_id,
				email: opened.customer_email ?? ''
			});
		} catch (cause) {
			failure = toUserMessage(cause, m.checkout_load_failed());
			step = 'failed';
		}
	}

	onMount(() => void start());
	onDestroy(() => {
		gone = true;
		paddle?.Checkout.close();
	});

	// Goes on when the dialog is closed meanwhile: paid is paid, and what waited
	// for the plan goes out once it runs.
	async function confirm() {
		const attempt = checkout?.id;
		if (!attempt || step === 'confirming') return;
		step = 'confirming';
		planDialog.confirming = true;
		const until = Date.now() + CONFIRM_FOR;
		while (Date.now() < until) {
			const answer = await checkoutStatus(attempt).catch(() => undefined);
			if (answer?.status === 'success') return done();
			if (answer?.status === 'failed') {
				// The offer has changed: a plan runs, or the trial is gone.
				await refreshPlan(workspaceId).catch(() => undefined);
				failure = refusedText(answer);
				hasPlan = answer.refused === 'second_plan';
				step = 'failed';
				planDialog.confirming = false;
				return;
			}
			await new Promise((resolve) => setTimeout(resolve, CONFIRM_EVERY));
		}
		step = 'slow';
		planDialog.confirming = false;
	}

	async function done() {
		await refreshPlan(workspaceId).catch(() => undefined);
		showToast(trial ? m.plan_started_trial({ date: firstCharge }) : m.plan_started(), 'success');
		planDialog.started();
	}

	// Somebody else, or another tab, may have started a plan meanwhile. Paying
	// here as well would buy a second one.
	const allowanceQuery = createQuery(() => workspaceAllowanceQuery(workspaceId));
	$effect(() => {
		if (step === 'open' && allowanceQuery.data?.canPublish) planDialog.started();
	});
</script>

<div
	class="grid content-start gap-5 px-5 pt-5 pb-6 sm:gap-6 sm:px-8 sm:pt-7 sm:pb-8"
	data-testid="plan-payment"
>
	<Dialog.Header class="flex-row items-center gap-2 pe-10 text-start sm:text-start">
		<Button
			variant="ghost"
			size="icon-sm"
			class="-ms-2 min-h-11 min-w-11 sm:min-h-9 sm:min-w-9"
			disabled={step === 'confirming'}
			onclick={() => planDialog.back()}
		>
			<ThemeIcon role="arrow-left" class="size-5" />
			<span class="sr-only">{m.common_back()}</span>
		</Button>
		<Dialog.Title
			class="text-xl! leading-7! font-bold! tracking-tight sm:text-[28px]! sm:leading-9!"
			>{m.plan_pay_title()}</Dialog.Title
		>
	</Dialog.Header>

	<div class="grid min-w-0 gap-5 md:grid-cols-[minmax(0,5fr)_minmax(0,6fr)] md:gap-7">
		<section class="grid min-w-0 content-start gap-4 rounded-2xl bg-primary/8 p-4 sm:p-5">
			<div class="flex items-baseline justify-between gap-3">
				<h3 class="text-base font-bold sm:text-xl">
					{m.plan_pay_order({
						plan: planName(order.plan),
						period: yearly ? m.checkout_annual() : m.checkout_monthly()
					})}
				</h3>
				<button
					type="button"
					class="shrink-0 rounded-md text-sm font-semibold text-primary hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none sm:text-base"
					disabled={step === 'confirming'}
					onclick={() => planDialog.back()}>{m.plan_pay_change()}</button
				>
			</div>
			<dl class="grid gap-2 border-t border-primary/15 pt-4 text-sm sm:text-base">
				<div class="flex items-baseline justify-between gap-4">
					<dt class="text-muted-foreground">{m.common_today()}</dt>
					<dd class="text-lg font-bold sm:text-xl" data-testid="plan-pay-today">
						{dollars(trial ? 0 : periodPrice(planByID(order.plan), order.period))}
					</dd>
				</div>
				{#if trial}
					<div class="flex items-baseline justify-between gap-4">
						<dt class="text-muted-foreground">
							{yearly
								? m.plan_pay_from_annual({ date: firstCharge })
								: m.plan_pay_from_monthly({ date: firstCharge })}
						</dt>
						<dd class="text-lg font-bold sm:text-xl">{price}</dd>
					</div>
				{/if}
			</dl>
			<p class="text-[13px] text-muted-foreground">{m.plan_pay_tax()}</p>
			<ul
				class="hidden gap-3 border-t border-primary/15 pt-4 text-[15px] leading-6 text-balance md:grid"
			>
				{#each promises as promise (promise)}
					<li class="flex gap-2.5">
						<ThemeIcon role="check" class="mt-1 size-4 shrink-0 text-primary" />{promise}
					</li>
				{/each}
			</ul>
			<WaitingPost {workspaceId} compact />
		</section>

		<section class="min-w-0" aria-label={m.checkout_secure()}>
			{#if step === 'failed' || step === 'slow'}
				<InlineNotice
					tone={step === 'slow' ? 'warning' : 'error'}
					message={step === 'slow' ? m.plan_pay_slow() : failure}
				>
					{#snippet actions()}
						{#if hasPlan}
							<Button size="sm" onclick={() => planDialog.started()}
								>{m.compose_ai_continue()}</Button
							>
						{:else}
							<Button
								variant="outline"
								size="sm"
								onclick={() => void (step === 'slow' ? confirm() : start())}
								>{m.common_retry()}</Button
							>
						{/if}
					{/snippet}
				</InlineNotice>
			{:else if step === 'confirming'}
				<InlineNotice tone="info" message={m.plan_pay_confirming()} />
			{:else if step === 'loading'}
				<!-- As tall as the form, so that nothing jumps when it arrives. -->
				<div
					class="grid min-h-96 content-start gap-4"
					role="status"
					aria-label={m.checkout_loading()}
				>
					<Skeleton class="h-11 rounded-lg" />
					<div class="grid grid-cols-2 gap-3">
						<Skeleton class="h-11 rounded-lg" /><Skeleton class="h-11 rounded-lg" />
					</div>
					<Skeleton class="h-11 rounded-lg" />
					<Skeleton class="h-11 rounded-lg" />
					<Skeleton class="mt-4 h-12 rounded-lg" />
				</div>
			{/if}
			<div class={[FRAME, step === 'open' ? '' : 'h-0 overflow-hidden']}></div>
			{#if step === 'open'}
				<!-- What is charged and when stands right below Paddle's button. -->
				<p
					class="mt-2 text-center text-[13px] leading-5 font-medium text-balance sm:text-sm"
					data-testid="plan-renews"
				>
					{renews}
				</p>
				<p
					class="mt-2 text-center text-xs leading-5 text-balance text-muted-foreground sm:text-[13px]"
				>
					<ThemeIcon role="lock" class="me-1.5 inline size-3.5 align-[-2px]" />{m.plan_pay_paddle()}
				</p>
			{/if}
		</section>
	</div>
</div>
