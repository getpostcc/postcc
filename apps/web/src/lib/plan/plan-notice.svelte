<!--
	Across the top of every page while posts cannot go out as planned, or soon
	will not: a payment failed, the plan is over with posts still waiting, or
	posts were missed before a plan ran again. Somebody who is only writing sees
	nothing here.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { Button } from '@openpost/ui/components/button';
	import { client } from '#lib/api/client.ts';
	import { resolveAppPath } from '#lib/app-path.ts';
	import AsyncActionButton from '#lib/components/async-action-button.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { apiProblem, toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { planPageHref } from '#lib/plan-page.ts';
	import { workspaceAllowanceKey, workspaceAllowanceQuery } from '#lib/query/allowance.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { auth } from '#lib/stores/auth.ts';
	import { ui } from '#lib/stores/ui.svelte.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { showToast } from '#lib/toast.ts';
	import { planDialog } from './plan-dialog-state.svelte.ts';
	import { momentLabel } from './plans.ts';
	import { phoneStore } from './phone-store.ts';
	import { openPortal } from './portal.ts';

	let { workspaceId }: { workspaceId: string } = $props();

	const allowanceQuery = createQuery(() => ({
		...workspaceAllowanceQuery(workspaceId),
		// A payment that went through elsewhere shows on the way back to this tab.
		refetchOnWindowFocus: true
	}));
	const standing = $derived(allowanceQuery.data?.standing);
	const store = $derived(phoneStore(standing?.provider));
	// Only an owner or admin of the organization can do something about its plan.
	const managesPlan = $derived(
		Boolean(
			planPageHref({
				instanceAdmin: Boolean($auth.user?.is_admin),
				workspace: workspaceCtx.currentWorkspace,
				workspaceLoading: workspaceCtx.loading,
				workspaces: workspaceCtx.workspaces
			})
		)
	);
	const canEdit = $derived(Boolean(workspaceCtx.currentWorkspace?.can_edit));
	const waiting = $derived((standing?.waiting_posts ?? 0) + (standing?.missed_posts ?? 0));
	const kind = $derived.by(() => {
		if (!standing || standing.state === 'self_hosted') return '';
		if (standing.state === 'past_due') return standing.grace_ends_at ? 'grace' : 'past_due';
		if (!standing.can_publish) return waiting > 0 && standing.on_sale ? 'waiting' : '';
		return standing.missed_posts > 0 && canEdit ? 'missed' : '';
	});

	let failure = $state('');

	async function updatePayment() {
		failure = '';
		try {
			await openPortal(workspaceId, 'update_payment_method');
		} catch (cause) {
			failure = toUserMessage(cause, m.settings_action_failed());
		}
	}

	/** Gives everything that was missed the next free times, in the order it was planned. */
	async function reschedule() {
		failure = '';
		try {
			const result = await client.POST('/publications/held/reschedule', {
				body: { workspace_id: workspaceId }
			});
			if (result.error || !result.data) throw apiProblem(result);
			const placed = (result.data.posts ?? []).filter((post) => post.scheduled_at).length;
			if (placed > 0) showToast(m.plan_notice_placed({ count: String(placed) }), 'success');
			if (placed < (result.data.posts ?? []).length) failure = m.plan_notice_some_left();
			ui.invalidatePublications(
				{
					workspaceId,
					scopes: ['activity', 'calendar', 'drafts'],
					activities: ['draft', 'scheduled']
				},
				{ immediate: true }
			);
			await queryClient.invalidateQueries({ queryKey: workspaceAllowanceKey(workspaceId) });
		} catch (cause) {
			failure = toUserMessage(cause, m.settings_action_failed());
		}
	}
</script>

{#if kind}
	<InlineNotice
		tone={kind === 'past_due' ? 'error' : 'warning'}
		class="rounded-none border-x-0 border-t-0 px-4 py-3 md:px-6"
	>
		<div
			class="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-center sm:justify-between"
			data-testid="plan-notice"
			data-kind={kind}
		>
			<div class="max-w-3xl min-w-0">
				<p class="font-semibold">
					{#if kind === 'past_due'}{m.plan_notice_past_due()}
					{:else if kind === 'grace'}{m.plan_notice_grace({
							date: momentLabel(standing?.grace_ends_at ?? '')
						})}
					{:else if kind === 'waiting'}{m.plan_notice_waiting({ count: waiting })}
					{:else}{m.plan_notice_missed({ count: standing?.missed_posts ?? 0 })}{/if}
				</p>
				<p class="mt-0.5 text-sm">
					{#if kind === 'missed'}{m.plan_notice_missed_text()}
					{:else if !managesPlan}{m.plan_notice_ask()}
					{:else if kind === 'past_due'}{m.plan_notice_past_due_text()}
					{:else if kind === 'grace'}{m.plan_notice_grace_text()}
					{:else}{m.plan_notice_waiting_text()}{/if}
				</p>
				{#if failure}<p class="mt-1 text-sm font-medium">{failure}</p>{/if}
			</div>
			<div class="flex shrink-0 flex-wrap gap-2 max-sm:w-full">
				{#if kind === 'missed'}
					<Button
						variant="ghost"
						class="min-h-11 md:min-h-9"
						href={resolveAppPath('/publications?tab=scheduled')}>{m.plan_notice_look()}</Button
					>
					<AsyncActionButton
						class="min-h-11 md:min-h-9"
						label={m.plan_notice_place()}
						onclick={reschedule}
					/>
				{:else if managesPlan && store && (kind === 'past_due' || kind === 'grace')}
					<Button
						variant={kind === 'grace' ? 'default' : 'destructive'}
						class="min-h-11 max-sm:w-full md:min-h-9"
						href={store.href}
						target="_blank"
						rel="noopener noreferrer">{m.plan_store_manage({ store: store.name })}</Button
					>
				{:else if managesPlan && (kind === 'past_due' || kind === 'grace')}
					<AsyncActionButton
						variant={kind === 'grace' ? 'default' : 'destructive'}
						class="min-h-11 max-sm:w-full md:min-h-9"
						label={m.common_update_payment_method()}
						onclick={updatePayment}
					/>
				{:else if managesPlan}
					<Button class="min-h-11 max-sm:w-full md:min-h-9" onclick={() => planDialog.show()}
						>{m.plan_pick_title()}</Button
					>
				{/if}
			</div>
		</div>
	</InlineNotice>
{/if}
