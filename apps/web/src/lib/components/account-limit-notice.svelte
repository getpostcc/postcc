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
	import { workspaceAllowanceQuery } from '#lib/query/allowance.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { starterTasksQuery } from '#lib/query/starter-tasks.ts';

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

	// On the free plan, a starter task that is still to do can raise the limit.
	const onFreePlan = $derived(allowanceQuery.data?.planId === 'free');
	const tasksQuery = createQuery(
		() => starterTasksQuery(workspaceId, full && onFreePlan),
		() => queryClient
	);
	const taskAddsAccounts = $derived(
		Boolean(tasksQuery.data?.rewards) &&
			(tasksQuery.data?.tasks ?? []).some(
				(task) =>
					task.reward?.limit_key === 'social_accounts' &&
					!task.rewarded &&
					(task.state === 'open' || task.state === 'locked')
			)
	);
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
					{taskAddsAccounts ? m.accounts_limit_tasks() : m.accounts_limit_remove()}
				</p>
			{/if}
			<p class="mt-1">{m.accounts_limit_reconnect()}</p>
			{#snippet actions()}
				{#if taskAddsAccounts}
					<Button variant="outline" size="sm" href={resolveAppPath('/home')}>
						{m.plan_more_tasks_action()}
					</Button>
				{/if}
			{/snippet}
		</InlineNotice>
	</div>
{/if}
