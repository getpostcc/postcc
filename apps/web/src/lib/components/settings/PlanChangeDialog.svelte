<!--
	PostCC: a paying organization moves to another plan or billing period, or
	changes how many add-on units it holds. The dialog shows the payment provider's own preview of the change (what is
	charged or credited now, what each later bill is) and what the organization
	holds beyond the new plan, before anything is changed.
-->
<script lang="ts">
	import * as Dialog from '@openpost/ui/components/dialog';
	import { Button } from '@openpost/ui/components/button';
	import AsyncActionButton from '#lib/components/async-action-button.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { client } from '#lib/api/client.ts';
	import type { components } from '#lib/api/types.js';
	import { apiProblem, toUserMessage } from '#lib/errors.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { planName } from '#lib/instance-user-plan.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { planUsageAmount } from '#lib/settings/plan-usage.ts';
	import { addOnForPlan } from '@openpost/plan-catalog';

	type Preview = components['schemas']['BillingPlanChangePreviewResponse'];
	type Overage = components['schemas']['BillingPlanChangeOverage'];
	type BillingPeriod = 'monthly' | 'annual';

	interface Props {
		open?: boolean;
		workspaceId: string;
		planId: string;
		period: BillingPeriod;
		/**
		 * The add-on units to hold, with the add-on's name, when the units are
		 * what changes. Left out, the dialog is about the plan.
		 */
		addOn?: { name: string; quantity: number };
		onChanged: (planId: string) => void | Promise<void>;
		/** Opens the customer portal where a refusal can be put right. */
		onOpenPortal: (purpose: 'manage' | 'update_payment_method') => void;
	}

	let {
		open = $bindable(false),
		workspaceId,
		planId,
		period,
		addOn,
		onChanged,
		onOpenPortal
	}: Props = $props();

	let preview = $state<Preview | null>(null);
	let loading = $state(false);
	let failure = $state('');
	// A reason the change is refused: from the preview, or from the change itself.
	let refused = $state('');
	let requestSequence = 0;

	const name = $derived(planName(planId));
	const periodLabel = $derived(period === 'annual' ? m.checkout_annual() : m.checkout_monthly());

	function money(amount: number, currency: string) {
		const value = amount / 100;
		return new Intl.NumberFormat(getLocaleTag(), {
			style: 'currency',
			currency: currency || 'USD',
			minimumFractionDigits: Number.isInteger(value) ? 0 : 2
		}).format(value);
	}

	function refusalText(reason: string) {
		if (reason === 'past_due') return m.plan_change_blocked_past_due();
		if (reason === 'cancellation_scheduled') return m.plan_change_blocked_cancellation();
		if (reason === 'renewal_due') return m.plan_change_blocked_renewal();
		if (reason === 'payment_declined') return m.plan_change_blocked_declined();
		return m.plan_change_blocked_other();
	}

	function overageText(item: Overage) {
		const values = { used: String(item.used), limit: String(item.limit) };
		if (item.key === 'social_accounts') {
			return m.plan_change_over_accounts({ ...values, count: String(item.used - item.limit) });
		}
		if (item.key === 'team_members') return m.plan_change_over_members(values);
		if (item.key === 'workspaces') return m.plan_change_over_workspaces(values);
		return m.plan_change_over_storage({
			used: planUsageAmount('media_bytes_stored', item.used),
			limit: planUsageAmount('media_bytes_stored', item.limit)
		});
	}

	const body = $derived({
		workspace_id: workspaceId,
		plan_id: planId,
		billing_period: period,
		add_on_quantity: addOn?.quantity
	});

	async function loadPreview() {
		const sequence = ++requestSequence;
		preview = null;
		failure = '';
		refused = '';
		loading = true;
		try {
			const result = await client.POST('/billing/plan-change/preview', { body });
			if (sequence !== requestSequence) return;
			if (result.error || !result.data) throw apiProblem(result);
			preview = result.data;
			refused = result.data.blocked ?? '';
		} catch (error) {
			if (sequence === requestSequence) {
				failure = toUserMessage(error, m.plan_change_preview_failed());
			}
		} finally {
			if (sequence === requestSequence) loading = false;
		}
	}

	$effect(() => {
		if (open && workspaceId && planId) void loadPreview();
		else requestSequence += 1;
	});

	async function confirm() {
		failure = '';
		const result = await client.POST('/billing/plan-change', { body });
		if (result.error || !result.data) {
			// A refusal names its reason where the client can read it.
			const reason = result.error?.errors?.find((item) => item.location === 'plan_change');
			if (result.response.status === 409 && reason?.message) refused = reason.message;
			else failure = toUserMessage(apiProblem(result), m.settings_action_failed());
			return;
		}
		open = false;
		await onChanged(result.data.plan_id);
	}

	const quote = $derived(preview && !refused ? preview : null);
	// Add-on units the new plan also offers move with the subscription.
	const carried = $derived(
		!addOn && quote && quote.add_on_quantity > 0
			? {
					name:
						addOnForPlan(planId)?.id === 'member' ? m.plan_addon_member() : m.plan_addon_account(),
					count: String(quote.add_on_quantity)
				}
			: null
	);
	const portalPurpose = $derived(
		refused === 'past_due' || refused === 'payment_declined' ? 'update_payment_method' : 'manage'
	);
	const canPutRight = $derived(
		['past_due', 'payment_declined', 'cancellation_scheduled'].includes(refused)
	);
</script>

<Dialog.Root bind:open>
	<Dialog.Content class="sm:max-w-lg" data-testid="plan-change-dialog">
		<Dialog.Header>
			<Dialog.Title>
				{addOn
					? m.plan_change_addon_title({ name: addOn.name, count: String(addOn.quantity) })
					: m.plan_change_title({ plan: name, period: periodLabel })}
			</Dialog.Title>
			<Dialog.Description>{m.plan_change_takes_effect()}</Dialog.Description>
		</Dialog.Header>

		<div class="space-y-4" aria-live="polite" aria-busy={loading}>
			{#if loading}
				<p class="text-sm text-muted-foreground">{m.common_loading()}</p>
			{:else if refused}
				<InlineNotice tone="warning" message={refusalText(refused)} />
			{:else if quote}
				<div class="rounded-lg border bg-muted/20 p-4" data-testid="plan-change-amount">
					{#if quote.action === 'charge'}
						<p class="text-lg font-semibold">
							{m.plan_change_charge({ amount: money(quote.amount, quote.currency ?? '') })}
						</p>
						<p class="mt-1 text-sm text-muted-foreground">
							{addOn ? m.plan_change_addon_charge_note() : m.plan_change_charge_note()}
						</p>
					{:else if quote.action === 'credit'}
						<p class="text-lg font-semibold">
							{m.plan_change_credit({ amount: money(quote.amount, quote.currency ?? '') })}
						</p>
						<p class="mt-1 text-sm text-muted-foreground">
							{addOn ? m.plan_change_addon_credit_note() : m.plan_change_credit_note()}
						</p>
					{:else}
						<p class="text-lg font-semibold">{m.plan_change_free()}</p>
					{/if}
					{#if quote.next_billed_at}
						{@const later = {
							amount: money(quote.recurring_amount, quote.currency ?? ''),
							date: new Intl.DateTimeFormat(getLocaleTag(), { dateStyle: 'long' }).format(
								new Date(quote.next_billed_at)
							)
						}}
						<p class="mt-3 border-t pt-3 text-sm">
							{period === 'annual'
								? m.plan_change_then_annual(later)
								: m.plan_change_then_monthly(later)}
						</p>
					{/if}
					{#if carried}
						<p class="mt-1 text-sm text-muted-foreground" data-testid="plan-change-carried">
							{m.plan_change_carries_addon(carried)}
						</p>
					{/if}
				</div>
				{#if quote.over?.length}
					<div data-testid="plan-change-over">
						<h3 class="text-sm font-medium">{m.plan_change_over_title()}</h3>
						<ul class="mt-2 list-disc space-y-1.5 ps-5 text-sm text-muted-foreground">
							{#each quote.over as item (item.key)}
								<li data-over={item.key}>{overageText(item)}</li>
							{/each}
						</ul>
					</div>
				{/if}
			{/if}
			{#if failure}
				<InlineNotice tone="error" message={failure} />
			{/if}
		</div>

		<Dialog.Footer>
			<Button type="button" variant="outline" onclick={() => (open = false)}>
				{m.common_cancel()}
			</Button>
			{#if refused && canPutRight}
				<Button type="button" onclick={() => onOpenPortal(portalPurpose)}>
					{portalPurpose === 'manage'
						? m.settings_customer_portal()
						: m.common_update_payment_method()}
				</Button>
			{:else if quote}
				<AsyncActionButton
					label={quote.action === 'charge'
						? addOn
							? m.plan_change_addon_confirm_pay()
							: m.plan_change_confirm_pay()
						: addOn
							? m.common_save_changes()
							: m.plan_change_confirm()}
					onclick={confirm}
				/>
			{/if}
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
