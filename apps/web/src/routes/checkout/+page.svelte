<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import type { Paddle, PaddleEventData } from '@paddle/paddle-js';
	import { Button } from '@openpost/ui/components/button';
	import { Card, CardContent } from '@openpost/ui/components/card';
	import { ProtectedIcon, ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { PRODUCT_NAME } from '@openpost/query-catalog';
	import { client } from '#lib/api/client.ts';
	import { appBranding } from '#lib/app-branding.svelte.ts';
	import { resolveAppPath } from '#lib/app-path.ts';
	import {
		billingPeriodFromSearchParams,
		hostedPlanFromSearchParams,
		paddleTransactionIDFromSearchParams
	} from '#lib/billing.ts';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import Logo from '#lib/components/Logo.svelte';
	import { apiProblem, errorStatus, toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import {
		checkoutStatus,
		loadPaddle,
		openPaddleOverlay,
		refreshPlan,
		refusedText
	} from '#lib/plan/checkout.ts';
	import { planDialog } from '#lib/plan/plan-dialog-state.svelte.ts';
	import { productSite } from '#lib/product-site.ts';
	import { safeSameOriginRedirect } from '#lib/redirects.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';

	// Two kinds of link end here. Paddle's own, with _ptxn, asks a customer for a
	// payment or a new payment method, and works without signing in. Every other
	// one starts a plan, which happens in the plan dialog.
	const CONFIRM_TRIES = 40;

	let status = $state<'loading' | 'open' | 'confirming' | 'success' | 'error' | 'unavailable'>(
		'loading'
	);
	let failure = $state('');
	// Set once a payment was made: from then on nothing here may take another.
	let paid = $state<'' | 'slow' | 'refused'>('');
	let paddle: Paddle | undefined;
	let stopped = false;
	const transactionID = paddleTransactionIDFromSearchParams(page.url.searchParams);
	const attemptID = page.url.searchParams.get('attempt')?.trim() ?? '';

	function onPaddleEvent(event: PaddleEventData) {
		if (stopped) return;
		if (event.name === 'checkout.loaded') status = 'open';
		if (event.name === 'checkout.completed') {
			if (attemptID) void confirmPlan();
			else status = 'success';
		}
		if (event.name === 'checkout.closed' && status !== 'success' && status !== 'confirming') {
			fail(transactionID ? m.checkout_managed_closed() : m.checkout_closed());
		}
		if (event.name === 'checkout.error') fail(m.checkout_embed_failed());
	}

	function fail(message: string) {
		failure = message;
		status = 'error';
	}

	async function attemptTransaction(): Promise<string> {
		const result = await client.GET('/billing/checkout/{attempt_id}', {
			params: { path: { attempt_id: attemptID } }
		});
		if (result.error || !result.data?.transaction_id) throw apiProblem(result);
		return result.data.transaction_id;
	}

	async function open() {
		status = 'loading';
		failure = '';
		try {
			const [ready, transaction] = await Promise.all([
				paddle ?? loadPaddle(onPaddleEvent),
				transactionID || attemptTransaction()
			]);
			if (stopped) return;
			paddle = ready;
			openPaddleOverlay(ready, transaction);
		} catch (cause) {
			if (stopped) return;
			// A server without a payment provider answers 501. That is how it is set up, not a failure.
			if (errorStatus(cause) === 501) status = 'unavailable';
			else fail(toUserMessage(cause, m.checkout_load_failed()));
		}
	}

	/** Waits until the plan that was just paid for runs, then goes on. */
	async function confirmPlan() {
		status = 'confirming';
		for (let attempt = 0; attempt < CONFIRM_TRIES && !stopped; attempt += 1) {
			const answer = await checkoutStatus(attemptID).catch(() => undefined);
			if (stopped) return;
			if (answer?.status === 'success') {
				await refreshPlan(workspaceCtx.currentWorkspace?.id ?? '').catch(() => undefined);
				status = 'success';
				return;
			}
			if (answer?.status === 'failed') {
				paid = 'refused';
				return fail(refusedText(answer));
			}
			await new Promise((resolve) => setTimeout(resolve, 1500));
		}
		paid = 'slow';
		fail(m.checkout_confirmation_delayed());
	}

	async function choosePlan() {
		const plan = hostedPlanFromSearchParams(page.url.searchParams);
		const period = billingPeriodFromSearchParams(page.url.searchParams) || 'monthly';
		await goto(resolveAppPath(safeSameOriginRedirect(page.url, '/home')), { replaceState: true });
		planDialog.show(plan ? { plan, period } : undefined);
	}

	onMount(() => {
		if (!transactionID && !attemptID) void choosePlan();
		else if (page.url.searchParams.get('status') === 'success') void confirmPlan();
		else void open();
		return () => {
			stopped = true;
			paddle?.Checkout.close();
		};
	});
</script>

<svelte:head>
	<title>{appBranding.title(m.checkout_title())}</title>
	<meta name="robots" content="noindex" />
</svelte:head>

{#snippet mark(icon: 'check' | 'lock' | 'settings', look: string)}
	<div class={['flex size-14 items-center justify-center rounded-full', look]}>
		<ThemeIcon role={icon} class="size-7" />
	</div>
{/snippet}

{#snippet heading(title: string, text: string)}
	<div class="space-y-2">
		<h1 class="text-2xl font-semibold tracking-tight">{title}</h1>
		{#if text}<p class="text-sm/6 text-muted-foreground">{text}</p>{/if}
	</div>
{/snippet}

<div class="min-h-dvh bg-muted/30">
	<header class="border-b bg-background/95">
		<div
			class="mx-auto flex min-h-16 w-full max-w-5xl items-center justify-between gap-4 px-4 sm:min-h-20 sm:px-6"
		>
			<a
				href={resolveAppPath('/')}
				class="rounded-md focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:outline-none"
				aria-label={PRODUCT_NAME}
			>
				<Logo width={132} height={30} showText />
			</a>
			{#if status !== 'unavailable'}
				<div class="hidden items-center gap-2 text-sm font-medium text-muted-foreground sm:flex">
					<ThemeIcon role="lock" class="size-4 text-primary" />
					{m.checkout_secure()}
				</div>
			{/if}
		</div>
	</header>

	<main
		class="mx-auto grid w-full max-w-5xl place-items-center px-4 pt-12 pb-[max(3rem,calc(env(safe-area-inset-bottom)+1.5rem))] sm:px-6 sm:pt-20"
	>
		<Card class="w-full max-w-lg shadow-sm">
			<CardContent
				class="flex flex-col items-center gap-6 px-6 py-10 text-center sm:px-10 sm:py-12"
			>
				{#if status === 'success'}
					{@render mark('check', 'bg-emerald-500/10 text-emerald-600')}
					{#if attemptID}
						{@render heading(m.checkout_success_heading(), m.checkout_success_description())}
						<Button size="lg" href={resolveAppPath(safeSameOriginRedirect(page.url, '/home'))}
							>{m.compose_ai_continue()}</Button
						>
					{:else}
						{@render heading(
							m.checkout_managed_success_heading(),
							m.checkout_managed_success_description()
						)}
					{/if}
				{:else if status === 'unavailable'}
					{@render mark('settings', 'bg-muted text-muted-foreground')}
					<div data-testid="checkout-billing-unavailable">
						{@render heading(m.checkout_billing_unavailable_heading(), '')}
					</div>
					<Button href={resolveAppPath('/')} size="lg"
						>{m.checkout_billing_unavailable_back()}</Button
					>
				{:else if status === 'confirming'}
					<ProtectedIcon
						icon="loading"
						class="size-10 animate-spin text-primary motion-reduce:animate-none"
					/>
					<div role="status">
						{@render heading(m.checkout_confirming_heading(), m.checkout_confirming_description())}
					</div>
				{:else}
					{@render mark('lock', 'bg-primary/10 text-primary')}
					{@render heading(
						m.checkout_managed_heading(),
						transactionID ? m.checkout_managed_link_description() : m.checkout_managed_description()
					)}
					{#if status === 'error'}
						<div class="w-full space-y-4 text-start">
							<InlineNotice tone="error" message={failure} />
							{#if paid === 'refused'}
								<Button class="w-full" size="lg" href={resolveAppPath('/settings?tab=plan')}
									>{m.compose_ai_continue()}</Button
								>
							{:else}
								<Button
									class="w-full"
									size="lg"
									onclick={() => void (paid === 'slow' ? confirmPlan() : open())}
									>{m.common_retry()}</Button
								>
							{/if}
						</div>
					{:else}
						<div class="flex items-center gap-2 text-sm text-muted-foreground" role="status">
							{#if status === 'open'}
								<ThemeIcon role="lock" class="size-4 shrink-0" />
								{m.checkout_payment_open()}
							{:else}
								<ProtectedIcon
									icon="loading"
									class="size-4 animate-spin motion-reduce:animate-none"
								/>
								{m.checkout_loading()}
							{/if}
						</div>
					{/if}
				{/if}

				{#if status !== 'unavailable'}
					<p class="text-xs/5 text-muted-foreground">
						{m.checkout_paddle_mor()}
						<a class="underline underline-offset-2 hover:text-foreground" href={productSite.terms}
							>{m.checkout_terms()}</a
						>,
						<a class="underline underline-offset-2 hover:text-foreground" href={productSite.privacy}
							>{m.public_home_privacy()}</a
						>,
						{m.checkout_and()}
						<a class="underline underline-offset-2 hover:text-foreground" href={productSite.refunds}
							>{m.public_home_refunds()}</a
						>.
					</p>
				{/if}
			</CardContent>
		</Card>
	</main>
</div>
