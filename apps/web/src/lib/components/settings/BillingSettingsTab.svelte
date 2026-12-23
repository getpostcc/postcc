<script lang="ts">
	import { toUserMessage } from '#lib/errors.ts';
	import { onDestroy } from 'svelte';
	import { createQuery } from '@tanstack/svelte-query';
	import { get } from 'svelte/store';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { client } from '#lib/api/client.ts';
	import type { components } from '#lib/api/types.js';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { planName } from '#lib/instance-user-plan.ts';
	import {
		billingPlanDescription,
		billingPlanLimitLabel
	} from '#lib/settings/plan-presentation.ts';
	import { formatBytes as formatByteSize } from '#lib/byte-size.ts';
	import { checkoutPathForPlan, hostedPlanFromSearchParams } from '#lib/billing.ts';
	import {
		billingPortalBody,
		requiresBillingRecovery,
		type BillingPortalPurpose
	} from '#lib/billing-recovery.ts';
	import {
		billingPlans as billingPlanDefinitions,
		type BillingStatus,
		type ProviderCostSummary
	} from '#lib/settings/settings-data.ts';
	import { Button } from '@openpost/ui/components/button';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import PageLoading from '#lib/components/page-loading.svelte';
	import SectionHeader from '#lib/components/section-header.svelte';
	import AsyncActionButton from '#lib/components/async-action-button.svelte';
	import Disclosure from '#lib/components/disclosure.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { ProtectedIcon, ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { resolveAppPath } from '#lib/app-path.ts';
	import {
		billingQueryKeys,
		billingStatusQueryOptions,
		OpenPostQueryError
	} from '@openpost/query-catalog';
	import { workspaceAllowanceQuery } from '#lib/query/allowance.ts';
	import { billingQueryAPI, invalidateBillingDependencies } from '#lib/query/billing.ts';
	import PaidPlansLater from './PaidPlansLater.svelte';
	import PlanUsageBars from './PlanUsageBars.svelte';
	import PlanChangeDialog from './PlanChangeDialog.svelte';
	import { addOnForPlan } from '@openpost/plan-catalog';
	import { Input } from '@openpost/ui/components/input';
	import { workspaceAllowanceKey } from '#lib/query/allowance.ts';
	import { showToast } from '#lib/toast.ts';
	import { queryClient } from '#lib/query/client.ts';
	import {
		registerSettingsInitialLoad,
		SETTINGS_INITIAL_LOAD_PARTICIPANT
	} from '#lib/settings-initial-load.svelte.ts';
	import { auth } from '#lib/stores/auth.ts';

	let billingBusyPlan = $state('');
	let billingPortalBusy = $state(false);
	let billingError = $state('');
	let handledCheckoutPlan = '';
	// PostCC: the billing period the plan cards show, and the plan a paying
	// organization is about to move to.
	let comparePeriod = $state<'monthly' | 'annual' | null>(null);
	let planChangeOpen = $state(false);
	let planChangeTarget = $state('');
	// The add-on units typed in, until they are confirmed or the plan changes.
	let addOnDraft = $state<number | null>(null);
	let addOnChangeOpen = $state(false);
	const workspaceID = $derived(workspaceCtx.currentWorkspace?.id ?? '');
	const billingQuery = createQuery(
		() => billingStatusQueryOptions(billingQueryAPI, workspaceID),
		() => queryClient
	);
	const allowanceQuery = createQuery(() => workspaceAllowanceQuery(workspaceID));
	const billingAuthorizationFailed = $derived(
		billingQuery.error instanceof OpenPostQueryError &&
			(billingQuery.error.status === 401 || billingQuery.error.status === 403)
	);
	const billingStatus = $derived(
		!billingAuthorizationFailed && billingQuery.data
			? presentBillingStatus(billingQuery.data)
			: null
	);
	const billingStatusLoading = $derived(Boolean(workspaceID) && billingQuery.isPending);
	const billingLoadError = $derived(
		billingQuery.error
			? billingQuery.error instanceof Error
				? billingQuery.error.message
				: m.settings_billing_load_failed()
			: ''
	);
	const reportInitialLoad = registerSettingsInitialLoad(SETTINGS_INITIAL_LOAD_PARTICIPANT.billing);
	$effect(() => reportInitialLoad(billingStatusLoading));
	let billingPortalRequestSequence = 0;
	let active = true;
	let billingPortalReturnScope = $state<{
		workspaceID: string;
		organizationID: string;
	} | null>(null);

	onDestroy(() => {
		active = false;
		billingPortalRequestSequence += 1;
	});

	function isCurrentBillingTarget(workspaceID: string, organizationID: string) {
		return (
			workspaceCtx.currentWorkspace?.id === workspaceID &&
			(workspaceCtx.currentWorkspace?.organization_id ?? '') === organizationID
		);
	}

	function billingMetricLabel(metric: string) {
		if (metric === 'scheduled_posts_monthly') return m.settings_usage_scheduled_posts();
		if (metric === 'published_posts_monthly') return m.settings_usage_published_posts();
		if (metric === 'media_bytes_uploaded_monthly') return m.settings_usage_uploaded_media();
		if (metric === 'provider_write_calls_monthly') return m.settings_usage_provider_calls();
		return metric;
	}

	function billingStatusLabel(status: string) {
		const normalized = status.toLowerCase();
		if (normalized === 'none') return m.settings_billing_status_none();
		if (normalized === 'active') return m.settings_billing_status_active();
		if (normalized === 'trialing') return m.settings_billing_status_trialing();
		if (normalized === 'past_due') return m.settings_billing_status_past_due();
		if (normalized === 'canceled' || normalized === 'cancelled') {
			return m.settings_billing_status_canceled();
		}
		return status;
	}

	function providerCostName(provider: string) {
		return provider === 'x' ? 'X API' : provider;
	}

	function providerCostOperationLabel(operation: string) {
		if (operation === 'post_read') return m.analytics_content_title();
		if (operation === 'user_read') return m.common_connected_accounts();
		if (operation === 'post_create') return m.settings_provider_cost_post_create();
		if (operation === 'post_create_with_url') {
			return m.settings_provider_cost_post_create_with_url();
		}
		return operation;
	}

	function providerCostRequestLabel(count: number) {
		const formatted = new Intl.NumberFormat(getLocaleTag()).format(count);
		return count === 1
			? m.settings_provider_cost_request_one()
			: m.settings_provider_cost_requests({ count: formatted });
	}

	function providerCostReservationLabel(count: number) {
		const formatted = new Intl.NumberFormat(getLocaleTag()).format(count);
		return count === 1
			? m.settings_provider_cost_reservation_one()
			: m.settings_provider_cost_reservations({ count: formatted });
	}

	function formatProviderCost(microunits: number, currency: string) {
		const amount = microunits / 1_000_000;
		try {
			return new Intl.NumberFormat(getLocaleTag(), {
				style: 'currency',
				currency,
				minimumFractionDigits: 2,
				maximumFractionDigits: 3
			}).format(amount);
		} catch {
			return `${amount.toFixed(3)} ${currency}`;
		}
	}

	function providerCostExposure(cost: ProviderCostSummary) {
		return cost.cost_microusd + cost.reserved_cost_microusd;
	}

	function presentBillingStatus(
		status: components['schemas']['BillingStatusResponse']
	): BillingStatus {
		return {
			...status,
			status: status.status ?? 'none',
			provider_costs: status.provider_costs ?? null
		};
	}

	function providerCostBudgetLabel(cost: ProviderCostSummary) {
		return m.settings_provider_cost_budget({
			confirmed: formatProviderCost(cost.cost_microusd, cost.currency),
			reserved: formatProviderCost(cost.reserved_cost_microusd, cost.currency),
			budget: formatProviderCost(cost.budget_microusd, cost.currency)
		});
	}

	function providerCostProgress(cost: ProviderCostSummary) {
		const exposure = providerCostExposure(cost);
		if (cost.budget_microusd <= 0) return exposure > 0 ? 100 : 0;
		return Math.min(100, Math.round((exposure / cost.budget_microusd) * 100));
	}

	async function loadBillingStatus() {
		if (workspaceID) await billingQuery.refetch();
	}

	async function startCheckout(planID: string) {
		if (billingStatus && !billingStatus.can_manage_billing) return;
		billingBusyPlan = planID;
		await goto(resolveAppPath(checkoutPathForPlan(planID, shownPeriod)));
		billingBusyPlan = '';
	}

	function choosePlan(planID: string) {
		if (!canChangePlan) return startCheckout(planID);
		planChangeTarget = planID;
		planChangeOpen = true;
	}

	async function addOnChanged() {
		addOnDraft = null;
		showToast(m.plan_addon_done(), 'success');
		await refreshAfterPlanChange();
	}

	async function planChanged(planID: string) {
		addOnDraft = null;
		showToast(m.plan_change_done({ plan: planName(planID) }), 'success');
		await refreshAfterPlanChange();
	}

	async function refreshAfterPlanChange() {
		const scope = {
			workspaceID,
			organizationID:
				billingStatus?.organization_id ?? workspaceCtx.currentWorkspace?.organization_id ?? ''
		};
		// The new plan's limits decide what every page allows from here on.
		await Promise.all([
			invalidateBillingDependencies(queryClient, scope),
			queryClient.invalidateQueries({ queryKey: workspaceAllowanceKey(workspaceID) })
		]);
	}

	async function openBillingPortal(purpose: BillingPortalPurpose = 'manage') {
		const actorID = get(auth).user?.id ?? '';
		const workspaceID = workspaceCtx.currentWorkspace?.id;
		const organizationID =
			billingStatus?.organization_id ?? workspaceCtx.currentWorkspace?.organization_id ?? '';
		if (!actorID || !workspaceID || !billingStatus?.can_manage_billing || !billingStatus?.plan_id)
			return;
		const requestSequence = ++billingPortalRequestSequence;
		const isCurrentRequest = () =>
			active &&
			requestSequence === billingPortalRequestSequence &&
			get(auth).user?.id === actorID &&
			isCurrentBillingTarget(workspaceID, organizationID);
		billingPortalBusy = true;
		billingError = '';
		try {
			const { data, error: err } = organizationID
				? await client.POST('/organizations/{id}/billing/portal', {
						params: { path: { id: organizationID }, query: { purpose } }
					})
				: await client.POST('/billing/portal', {
						body: billingPortalBody(workspaceID, purpose)
					});
			if (!isCurrentRequest()) return;
			if (err || !data?.url) throw new Error(m.settings_action_failed(), { cause: err });
			billingPortalReturnScope = { workspaceID, organizationID };
			if (!isCurrentRequest()) return;
			window.location.assign(data.url);
		} catch (e) {
			if (isCurrentRequest()) {
				billingError = toUserMessage(e, m.settings_action_failed());
			}
		} finally {
			if (isCurrentRequest()) billingPortalBusy = false;
		}
	}

	async function refreshBillingAfterReturn() {
		if (
			document.visibilityState === 'visible' &&
			workspaceCtx.currentWorkspace?.id &&
			!billingStatusLoading
		) {
			const returnScope = billingPortalReturnScope;
			billingPortalReturnScope = null;
			if (returnScope) await invalidateBillingDependencies(queryClient, returnScope);
			else {
				await queryClient.invalidateQueries({
					queryKey: billingQueryKeys.status(workspaceCtx.currentWorkspace.id),
					exact: true,
					refetchType: 'none'
				});
			}
			await loadBillingStatus();
		}
	}

	function formatBillingValue(metric: string, value: number): string {
		if (metric.includes('bytes')) {
			return formatBytes(value);
		}
		return new Intl.NumberFormat(getLocaleTag()).format(value);
	}

	function formatPlanPrice(amount: number): string {
		return new Intl.NumberFormat(getLocaleTag(), {
			style: 'currency',
			currency: 'USD',
			maximumFractionDigits: 0
		}).format(amount);
	}

	function formatBytes(value: number): string {
		// Billing surfaces quote decimal (SI) sizes, matching plan catalog limits.
		return formatByteSize(value, { locale: getLocaleTag(), base: 'si' }) ?? '—';
	}

	function formatDate(value: string): string {
		return new Intl.DateTimeFormat(getLocaleTag()).format(new Date(value));
	}

	function formatDateTime(value: string): string {
		return new Intl.DateTimeFormat(getLocaleTag(), {
			dateStyle: 'medium',
			timeStyle: 'short'
		}).format(new Date(value));
	}

	const billingPlans = $derived(
		billingPlanDefinitions.map((plan) => ({
			...plan,
			name: planName(plan.id),
			workspaceLabel: billingPlanLimitLabel({ kind: 'workspaces', count: plan.workspaces }),
			description: billingPlanDescription(plan.id),
			limits: plan.limits.map(billingPlanLimitLabel)
		}))
	);
	const currentBillingPlan = $derived(
		billingPlans.find((plan) => plan.id === billingStatus?.plan_id) ?? null
	);
	const providerCosts = $derived(billingStatus?.provider_costs ?? []);
	const hasActiveBillingPlan = $derived(
		Boolean(
			billingStatus?.plan_id &&
			['active', 'trialing'].includes((billingStatus.status ?? '').toLowerCase())
		)
	);
	const hasBillingSubscription = $derived(
		Boolean(billingStatus?.provider && billingStatus.plan_id)
	);
	// A plan given by an administrator has no payment, invoices or portal.
	const hasProviderSubscription = $derived(
		hasBillingSubscription && billingStatus?.provider === 'paddle'
	);
	const billingRecoveryRequired = $derived(requiresBillingRecovery(billingStatus));
	// Without a payment provider there is no plan to choose or move to.
	const plansOnSale = $derived(Boolean(workspaceCtx.currentWorkspace?.paid_plans_enabled));
	const currentPeriod = $derived(billingStatus?.billing_period ?? 'monthly');
	const shownPeriod = $derived(comparePeriod ?? currentPeriod);
	// A plan bought through the payment provider is changed on the same subscription.
	const canChangePlan = $derived(hasActiveBillingPlan && billingStatus?.provider === 'paddle');
	// What the plan in force can hold more of, bought by the unit.
	const addOn = $derived.by(() => {
		const held = billingStatus?.add_on;
		const offered = held && addOnForPlan(billingStatus?.plan_id ?? '');
		if (!held || !offered || offered.id !== held.key) return null;
		const annual = currentPeriod === 'annual';
		const price = formatPlanPrice(
			annual ? offered.addOn.annual_price_usd : offered.addOn.monthly_price_usd
		);
		return {
			...held,
			name: held.key === 'member' ? m.plan_addon_member() : m.plan_addon_account(),
			terms: [
				annual ? m.plan_addon_price_annual({ price }) : m.plan_addon_price_monthly({ price }),
				// An extra member brings accounts along.
				held.key === 'member' &&
					m.plan_addon_member_note({ accounts: String(offered.addOn.social_accounts) }),
				held.max_quantity < 100 && m.plan_addon_limit({ max: String(held.max_quantity) })
			]
				.filter(Boolean)
				.join(' · ')
		};
	});
	const addOnQuantity = $derived(addOnDraft ?? addOn?.quantity ?? 0);
	const addOnValid = $derived(
		Boolean(addOn) &&
			Number.isInteger(addOnQuantity) &&
			addOnQuantity >= 0 &&
			addOnQuantity <= (addOn?.max_quantity ?? 0)
	);
	const requestedBillingPlan = $derived.by(() => {
		const planID = hostedPlanFromSearchParams(page.url.searchParams);
		return billingPlans.some((plan) => plan.id === planID) ? planID : '';
	});
	const monthlyBillingUsageRows = $derived.by(() => {
		if (!billingStatus) return [];
		return Object.entries(billingStatus.limits ?? {})
			.filter(([metric]) => metric.endsWith('_monthly'))
			.map(([metric, limit]) => ({
				metric,
				label: billingMetricLabel(metric),
				current: billingStatus?.usage?.[metric] ?? 0,
				limit
			}));
	});

	$effect(() => {
		if (
			requestedBillingPlan &&
			plansOnSale &&
			workspaceCtx.currentWorkspace &&
			billingStatus?.can_manage_billing &&
			handledCheckoutPlan !== requestedBillingPlan &&
			!billingBusyPlan
		) {
			handledCheckoutPlan = requestedBillingPlan;
			void startCheckout(requestedBillingPlan);
		}
	});
</script>

<svelte:window onfocus={refreshBillingAfterReturn} onpageshow={refreshBillingAfterReturn} />

<SectionHeader title={m.settings_billing()} class="mb-4">
	{#snippet actions()}
		{#if billingStatus?.can_manage_billing && hasProviderSubscription}
			<AsyncActionButton
				variant="outline"
				label={m.settings_customer_portal()}
				pendingLabel={m.settings_customer_portal()}
				icon="external-link"
				state={billingPortalBusy ? 'pending' : 'idle'}
				disabled={billingPortalBusy}
				onclick={() => void openBillingPortal()}
			/>
		{/if}
	{/snippet}
</SectionHeader>

{#if billingLoadError}
	<InlineNotice tone={billingStatus ? 'warning' : 'error'} message={billingLoadError} class="mb-4">
		{#snippet actions()}
			<Button
				variant="outline"
				size="sm"
				onclick={() => void loadBillingStatus()}
				disabled={billingStatusLoading}
			>
				{m.common_retry()}
			</Button>
		{/snippet}
	</InlineNotice>
{/if}
{#if billingStatusLoading && !billingStatus}
	<div class="mb-4">
		<PageLoading layout="grid" label={m.common_loading()} items={2} />
	</div>
{:else if billingStatus}
	{#if hasBillingSubscription}
		{#if billingRecoveryRequired}
			<InlineNotice tone="error" class="mb-4">
				<div data-testid="billing-recovery-card">
					<p class="font-semibold">{m.settings_billing_recovery_title()}</p>
					<p class="mt-1 leading-6">{m.settings_billing_recovery_body()}</p>
					{#if billingStatus.past_due_since}
						<p class="mt-1 text-xs">
							{m.billing_recovery_notice_since({
								date: formatDateTime(billingStatus.past_due_since)
							})}
						</p>
					{/if}
					<p class="mt-1 text-sm font-medium">
						{billingStatus.can_manage_billing
							? m.settings_billing_recovery_confirmation()
							: m.billing_recovery_notice_member_action()}
					</p>
					{#if billingStatus.can_manage_billing}
						<AsyncActionButton
							variant="destructive"
							class="mt-3 w-full sm:w-auto"
							label={m.common_update_payment_method()}
							pendingLabel={m.common_update_payment_method()}
							state={billingPortalBusy ? 'pending' : 'idle'}
							disabled={billingPortalBusy}
							onclick={() => void openBillingPortal('update_payment_method')}
						/>
					{/if}
				</div>
			</InlineNotice>
		{/if}

		<div class="mb-4 rounded-lg border bg-muted/20 p-4" data-testid="billing-plan-usage">
			<div class="flex flex-wrap items-end justify-between gap-x-6 gap-y-2">
				<div class="min-w-0">
					<p class="text-xs font-medium text-muted-foreground">{m.settings_current_plan()}</p>
					<div class="mt-1 flex flex-wrap items-baseline gap-x-3 gap-y-1">
						<p class="text-2xl font-semibold">
							{currentBillingPlan?.name ?? (billingStatus.plan_id || m.settings_no_active_plan())}
						</p>
						<p class="text-sm text-muted-foreground">
							{billingStatusLabel(billingStatus.status ?? '')}
						</p>
					</div>
				</div>
				<p class="text-sm text-muted-foreground">
					{#if billingStatus.current_period_end}
						{m.settings_billing_period_ends({
							date: formatDate(billingStatus.current_period_end)
						})}
						{#if billingStatus.cancel_at_period_end}
							· {m.settings_billing_cancels_after_period()}
						{/if}
					{:else if !hasActiveBillingPlan && plansOnSale}
						{m.settings_start_checkout()}
					{/if}
				</p>
			</div>
			<div class="mt-5 border-t pt-4">
				{#if allowanceQuery.data}
					<!-- PostCC: the same five limits the free plan's page shows. -->
					<PlanUsageBars allowance={allowanceQuery.data} />
				{:else if monthlyBillingUsageRows.length}
					<p class="text-xs font-medium text-muted-foreground">{m.settings_usage_month()}</p>
					<div class="mt-3 grid gap-x-8 gap-y-4 sm:grid-cols-2">
						{#each monthlyBillingUsageRows as row (row.metric)}
							<div class="min-w-0">
								<div class="mb-1.5 flex flex-wrap items-baseline justify-between gap-x-2 text-sm">
									<span>{row.label}</span>
									<span class="text-muted-foreground tabular-nums">
										{formatBillingValue(row.metric, row.current)} / {formatBillingValue(
											row.metric,
											row.limit
										)}
									</span>
								</div>
								<div class="h-2 overflow-hidden rounded-full bg-muted">
									<div
										class="h-full rounded-full bg-primary"
										style:width={`${Math.min(100, Math.round((row.current / Math.max(row.limit, 1)) * 100))}%`}
									></div>
								</div>
							</div>
						{/each}
					</div>
				{:else}
					<p class="text-xs font-medium text-muted-foreground">{m.settings_usage_month()}</p>
					<p class="mt-2 text-sm text-muted-foreground">{m.settings_usage_empty()}</p>
				{/if}
			</div>
		</div>

		{#if addOn && canChangePlan && (addOn.available || addOn.quantity > 0)}
			<div class="mb-4 rounded-lg border bg-background p-4" data-testid="billing-add-on">
				<div class="flex flex-wrap items-end justify-between gap-3">
					<div class="min-w-0">
						<h3 class="font-semibold">
							<label for="billing-add-on-quantity">{addOn.name}</label>
						</h3>
						<p class="text-sm text-muted-foreground">{addOn.terms}</p>
					</div>
					{#if billingStatus.can_manage_billing && addOn.available}
						<div class="flex items-center gap-2">
							<Input
								id="billing-add-on-quantity"
								type="number"
								class="w-24"
								min="0"
								max={addOn.max_quantity}
								step="1"
								inputmode="numeric"
								aria-invalid={!addOnValid}
								value={addOnQuantity}
								oninput={(event) => (addOnDraft = event.currentTarget.valueAsNumber)}
							/>
							<Button
								variant="outline"
								disabled={!addOnValid ||
									addOnQuantity === addOn.quantity ||
									billingRecoveryRequired}
								onclick={() => (addOnChangeOpen = true)}
							>
								{m.purchase_choice_change()}
							</Button>
						</div>
					{:else}
						<p class="text-sm font-medium tabular-nums" id="billing-add-on-quantity">
							{addOn.quantity}
						</p>
					{/if}
				</div>
			</div>
		{/if}

		{#if hasProviderSubscription}
			<div class="mb-4 rounded-lg border bg-background p-4" data-testid="billing-provider-boundary">
				<div class="flex flex-col gap-1 sm:flex-row sm:items-baseline sm:justify-between">
					<h3 class="font-semibold">{m.settings_paddle_manages()}</h3>
					{#if billingStatus.billing_contact_email}
						<p class="text-sm [overflow-wrap:anywhere] text-muted-foreground">
							{m.settings_billing_contact()}: {billingStatus.billing_contact_email}
						</p>
					{/if}
				</div>
				{#if billingStatus.can_manage_billing}
					<div class="mt-3 flex flex-wrap items-center gap-2">
						<Button
							variant="outline"
							size="sm"
							onclick={() => void openBillingPortal('update_payment_method')}
							disabled={billingPortalBusy}
						>
							{m.common_update_payment_method()}
						</Button>
						<Button
							variant="outline"
							size="sm"
							onclick={() => void openBillingPortal('invoices')}
							disabled={billingPortalBusy}
						>
							{m.settings_view_invoices_receipts()}
						</Button>
						<Button
							variant="outline"
							size="sm"
							onclick={() => void openBillingPortal('billing_details')}
							disabled={billingPortalBusy}
						>
							{m.settings_update_billing_details()}
						</Button>
						<Button
							variant="ghost"
							size="sm"
							class="text-destructive hover:text-destructive sm:ms-auto"
							onclick={() => void openBillingPortal('cancel_subscription')}
							disabled={billingPortalBusy}
						>
							{m.settings_cancel_subscription()}
						</Button>
					</div>
				{:else}
					<p class="mt-3 text-sm font-medium">{m.settings_billing_owner_action()}</p>
				{/if}
			</div>
		{/if}
	{:else if plansOnSale}
		<InlineNotice tone="info" message={m.settings_start_checkout()} class="mb-4" />
	{/if}

	{#if providerCosts.length}
		<div class="mb-4 rounded-lg border bg-background p-4" data-testid="provider-cost-usage">
			{#each providerCosts as providerCost (providerCost.provider)}
				<div class="min-w-0">
					<div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
						<div class="max-w-2xl">
							<h3 class="font-semibold">{m.settings_provider_costs()}</h3>
						</div>
						<div class="shrink-0 text-start sm:text-end">
							<p class="font-medium">
								{providerCostName(providerCost.provider)}
							</p>
							<p class="text-sm text-muted-foreground">
								{providerCostBudgetLabel(providerCost)}
							</p>
						</div>
					</div>

					<div
						class="mt-4 h-2 overflow-hidden rounded-full bg-muted"
						role="progressbar"
						aria-label={providerCostBudgetLabel(providerCost)}
						aria-valuemin="0"
						aria-valuemax={Math.max(providerCost.budget_microusd, 1)}
						aria-valuenow={Math.min(
							providerCostExposure(providerCost),
							Math.max(providerCost.budget_microusd, 1)
						)}
					>
						<div
							class={[
								'h-full rounded-full',
								providerCostProgress(providerCost) >= 100
									? 'bg-destructive'
									: providerCostProgress(providerCost) >= 80
										? 'bg-amber-500'
										: 'bg-primary'
							]}
							style:width={`${providerCostProgress(providerCost)}%`}
						></div>
					</div>

					{#if providerCost.operations?.length}
						<ul class="mt-4 grid gap-x-6 gap-y-2 sm:grid-cols-2">
							{#each providerCost.operations as operation (operation.operation)}
								<li class="flex min-w-0 items-baseline justify-between gap-3 text-sm">
									<div class="min-w-0">
										<p class="truncate">
											{providerCostOperationLabel(operation.operation)}
										</p>
										<p class="text-xs text-muted-foreground">
											{providerCostRequestLabel(operation.event_count)}
										</p>
										{#if operation.reserved_event_count > 0}
											<p class="text-xs text-amber-700 dark:text-amber-300">
												{providerCostReservationLabel(operation.reserved_event_count)}
											</p>
										{/if}
									</div>
									<div class="shrink-0 text-end">
										<p class="font-medium">
											{formatProviderCost(operation.cost_microusd, providerCost.currency)}
										</p>
										{#if operation.reserved_cost_microusd > 0}
											<p class="text-xs text-amber-700 dark:text-amber-300">
												{m.settings_provider_cost_reserved_amount({
													amount: formatProviderCost(
														operation.reserved_cost_microusd,
														providerCost.currency
													)
												})}
											</p>
										{/if}
									</div>
								</li>
							{/each}
						</ul>
					{/if}

					<div
						class="mt-4 flex flex-col gap-3 border-t pt-3 sm:flex-row sm:items-center sm:justify-between"
					>
						<p class="max-w-2xl text-xs text-muted-foreground">
							{m.settings_provider_cost_estimate_note()}
						</p>
						<Button
							href={providerCost.pricing_source_url}
							target="_blank"
							rel="noreferrer"
							variant="ghost"
							size="sm"
							class="self-start sm:self-auto"
						>
							{m.settings_provider_cost_view_pricing()}
							<ThemeIcon role="external-link" class="ms-1 h-3.5 w-3.5" />
						</Button>
					</div>
				</div>
			{/each}
		</div>
	{/if}
{/if}

{#if plansOnSale}
	<Disclosure
		class="border-t pt-4"
		open={!hasActiveBillingPlan}
		summary={hasActiveBillingPlan ? m.settings_compare_plan() : m.settings_choose_plan()}
	>
		<div class="mt-4 flex flex-wrap items-center justify-between gap-3">
			<p class="min-w-0 text-sm text-muted-foreground">
				{m.settings_plan_price_estimate_note()}
			</p>
			<div
				class="flex rounded-lg bg-muted p-1"
				role="group"
				aria-label={m.checkout_billing_period()}
			>
				{#each ['monthly', 'annual'] as const as option (option)}
					<Button
						type="button"
						variant={shownPeriod === option ? 'default' : 'ghost'}
						size="sm"
						class="min-h-11 md:min-h-8"
						aria-pressed={shownPeriod === option}
						onclick={() => (comparePeriod = option)}
					>
						{option === 'annual' ? m.checkout_annual() : m.checkout_monthly()}
					</Button>
				{/each}
			</div>
		</div>
		<div class="mt-3 grid gap-3 lg:grid-cols-3" data-testid="billing-plan-cards">
			{#each billingPlans as plan (plan.id)}
				{@const isCurrent =
					hasActiveBillingPlan &&
					billingStatus?.plan_id === plan.id &&
					(!canChangePlan || shownPeriod === currentPeriod)}
				{@const checkoutLabel = isCurrent
					? m.settings_current_plan()
					: canChangePlan
						? m.plan_change_switch({ plan: plan.name })
						: hasActiveBillingPlan
							? m.settings_use_portal()
							: m.settings_choose_named_plan({ plan: plan.name })}
				<article
					class={`flex flex-col rounded-lg border p-4 ${isCurrent ? 'border-primary bg-primary/5 shadow-sm' : 'bg-background'}`}
					data-plan={plan.id}
				>
					<div class="mb-3 flex items-start justify-between gap-3">
						<div>
							<h3 class="font-semibold">{plan.name}</h3>
							<p class="text-sm text-muted-foreground">{plan.description}</p>
						</div>
						<div class="text-end">
							<div class="text-xl font-semibold">
								{formatPlanPrice(
									shownPeriod === 'annual' ? plan.annualPriceUSD / 12 : plan.monthlyPriceUSD
								)}
							</div>
							<div class="text-xs text-muted-foreground">
								{m.settings_price_per_month()}
							</div>
						</div>
					</div>
					{#if shownPeriod === 'annual'}
						<p class="mb-3 text-xs text-muted-foreground">
							{m.plan_upgrade_yearly({
								amount: formatPlanPrice(plan.annualPriceUSD),
								percent: Math.round((1 - plan.annualPriceUSD / (plan.monthlyPriceUSD * 12)) * 100)
							})}
						</p>
					{/if}
					<p class="mb-3 text-sm">{plan.workspaceLabel}</p>
					<ul class="mb-4 space-y-1 text-sm text-muted-foreground">
						{#each plan.limits as limit (limit)}
							<li>{limit}</li>
						{/each}
					</ul>
					<AsyncActionButton
						class="mt-auto w-full"
						variant={isCurrent ? 'outline' : 'default'}
						label={checkoutLabel}
						pendingLabel={checkoutLabel}
						state={billingBusyPlan === plan.id ? 'pending' : 'idle'}
						disabled={Boolean(billingBusyPlan) ||
							isCurrent ||
							(hasActiveBillingPlan && !canChangePlan) ||
							billingRecoveryRequired ||
							Boolean(billingStatus && !billingStatus.can_manage_billing)}
						onclick={() => choosePlan(plan.id)}
					/>
				</article>
			{/each}
		</div>
	</Disclosure>
{:else}
	<PaidPlansLater />
{/if}

{#if addOn && canChangePlan && addOnValid && billingStatus?.plan_id}
	<PlanChangeDialog
		bind:open={addOnChangeOpen}
		workspaceId={workspaceID}
		planId={billingStatus.plan_id}
		period={currentPeriod}
		addOn={{ name: addOn.name, quantity: addOnQuantity }}
		onChanged={addOnChanged}
		onOpenPortal={(purpose) => void openBillingPortal(purpose)}
	/>
{/if}

{#if canChangePlan && planChangeTarget}
	<PlanChangeDialog
		bind:open={planChangeOpen}
		workspaceId={workspaceID}
		planId={planChangeTarget}
		period={shownPeriod}
		onChanged={planChanged}
		onOpenPortal={(purpose) => void openBillingPortal(purpose)}
	/>
{/if}

{#if billingError}
	<InlineNotice tone="error" message={billingError} class="mt-4" />
{/if}
