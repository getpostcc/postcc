<!--
	Says, before anyone tries, that the Workspace has connected every account its
	plan includes, and how to get room for another. The server refuses the
	connection either way; reconnecting an account that stopped working stays
	possible.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { Button } from '@openpost/ui/components/button';
	import { resolveAppPath } from '#lib/app-path.ts';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { planDialog } from '#lib/plan/plan-dialog-state.svelte.ts';
	import { planPageHref } from '#lib/plan-page.ts';
	import { workspaceAllowanceQuery } from '#lib/query/allowance.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { auth } from '#lib/stores/auth.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';

	interface Props {
		workspaceId: string;
		/** Accounts the Workspace has connected now, as the page lists them. */
		used: number;
		/** Accounts the plan no longer covers, which wait until there is room. */
		paused?: number;
		/** Whether another account cannot be added. */
		reached?: boolean;
	}

	let { workspaceId, used, paused = 0, reached = $bindable(false) }: Props = $props();

	const allowanceQuery = createQuery(
		() => workspaceAllowanceQuery(workspaceId),
		() => queryClient
	);
	const accounts = $derived(
		(allowanceQuery.data?.items ?? []).find((item) => item.key === 'social_accounts')
	);
	const limit = $derived(accounts && !accounts.unlimited ? accounts.limit : null);
	const full = $derived(limit !== null && used >= limit);
	$effect(() => {
		reached = full;
	});

	// A larger plan makes room, except for a plan that was given or is the largest.
	const planHref = $derived(
		planPageHref({
			instanceAdmin: Boolean($auth.user?.is_admin),
			workspace: workspaceCtx.currentWorkspace,
			workspaceLoading: workspaceCtx.loading,
			workspaces: workspaceCtx.workspaces
		})
	);
	const standing = $derived(allowanceQuery.data?.standing);
	const wayOut = $derived.by(() => {
		if (!planHref || !standing?.on_sale || allowanceQuery.data?.planId === 'agency') return '';
		if (standing.state === 'none' || standing.state === 'ended') return 'choose';
		return standing.state === 'gift' ? '' : 'change';
	});
</script>

{#if full && limit !== null}
	<div class="mb-4" data-testid="account-limit-notice">
		<InlineNotice tone="warning" message={m.accounts_limit_reached({ used, limit })}>
			{#if paused > 0}
				<p class="mt-1" data-testid="account-limit-paused">
					{m.accounts_limit_paused({ count: paused })}
				</p>
			{:else}
				<p class="mt-1">
					{wayOut ? m.accounts_limit_plan() : m.accounts_limit_remove()}
				</p>
			{/if}
			<p class="mt-1">{m.accounts_limit_reconnect()}</p>
			{#snippet actions()}
				{#if wayOut === 'choose'}
					<Button variant="outline" size="sm" onclick={() => planDialog.show()}>
						{m.plan_pick_title()}
					</Button>
				{:else if wayOut === 'change' && planHref}
					<Button variant="outline" size="sm" href={resolveAppPath(planHref)}>
						{m.settings_instance_change_plan()}
					</Button>
				{/if}
			{/snippet}
		</InlineNotice>
	</div>
{/if}
