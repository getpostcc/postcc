<!--
	One user on the instance Users page: who they are and their plan, then the
	usage of the organization they created against its limits, and the
	Workspaces they belong to. Usage is read when the panel opens.
-->
<script lang="ts">
	import { Badge } from '@openpost/ui/components/badge';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { createQuery } from '@tanstack/svelte-query';
	import { instanceUserSummaryQueryOptions } from '@openpost/query-catalog';
	import type { ComponentProps } from 'svelte';
	import InstanceUserActionCell from '#lib/components/instance-user-action-cell.svelte';
	import InstanceUserAvatar from '#lib/components/instance-user-avatar.svelte';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { instancePlanLabel } from '#lib/instance-user-plan.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { adminQueryAPI } from '#lib/query/admin.ts';
	import { planUsageAmount } from '#lib/settings/plan-usage.ts';
	import { formatWorkspaceTime } from '#lib/workspace-time.ts';

	type Props = ComponentProps<typeof InstanceUserActionCell>;

	let props: Props = $props();
	const user = $derived(props.user);

	const summaryQuery = createQuery(() => instanceUserSummaryQueryOptions(adminQueryAPI, user.id));

	const name = $derived(user.display_name.trim() || user.email);
	const shownUsage = ['social_accounts', 'team_members', 'media_bytes_stored'];
	const usage = $derived(
		shownUsage.flatMap(
			(key) => summaryQuery.data?.usage?.items?.filter((item) => item.key === key) ?? []
		)
	);
	// How the person got here. Older accounts have nothing on record.
	const cameFrom = $derived.by(() => {
		const signUp = summaryQuery.data?.sign_up;
		if (signUp?.source === undefined) return m.instance_user_came_unknown();
		const parts = [
			signUp.source || m.instance_user_came_directly(),
			signUp.campaign,
			signUp.landing_page,
			signUp.country && new Intl.DisplayNames(getLocaleTag(), { type: 'region' }).of(signUp.country)
		];
		return parts.filter(Boolean).join(' · ');
	});

	/** How the plan runs, when it is not simply paid for. */
	const standing = $derived.by(() => {
		const plan = summaryQuery.data?.usage?.standing;
		if (plan?.state === 'gift') return m.plan_page_gift();
		if (plan?.state === 'past_due') return m.plan_page_past_due();
		if (plan?.cancel_at_period_end) return m.settings_billing_status_canceled();
		return plan?.state === 'trialing' ? m.plan_page_trialing() : '';
	});

	function limitLabel(key: string) {
		if (key === 'social_accounts') return m.common_accounts();
		if (key === 'team_members') return m.settings_members();
		return m.plan_usage_storage();
	}
	/** What is used of a limit; storage is in bytes, everything else a plain count. */
	function amount(key: string, value: number) {
		return key === 'media_bytes_stored' ? planUsageAmount(key, value) : formatNumber(value);
	}
	function formatNumber(value: number) {
		return new Intl.NumberFormat(getLocaleTag()).format(value);
	}
	function formatDate(value: string | undefined | null) {
		if (!value) return '—';
		const date = new Date(value);
		if (Number.isNaN(date.getTime())) return '—';
		return formatWorkspaceTime(date, { dateStyle: 'medium' });
	}
</script>

<article class="min-w-0 rounded-xl border bg-card p-4 sm:p-5" data-testid="instance-user-detail">
	<header class="flex flex-wrap items-start gap-4">
		<InstanceUserAvatar {user} class="size-14" />
		<div class="min-w-0 flex-1">
			<h2 class="flex flex-wrap items-center gap-2 text-lg font-semibold">
				<span class="truncate">{name}</span>
				<Badge tone="info">{instancePlanLabel(user.plan_ids ?? [])}</Badge>
				{#if standing}<Badge>{standing}</Badge>{/if}
				{#if user.is_admin}<Badge>{m.settings_instance_user_admin()}</Badge>{/if}
			</h2>
			{#if name !== user.email}
				<p class="truncate text-sm text-muted-foreground">{user.email}</p>
			{/if}
			<p class="mt-0.5 text-xs text-muted-foreground">
				{m.settings_instance_joined()}
				{formatDate(user.created_at)} · {m.settings_instance_last_active()}
				{formatDate(user.last_active_at)}
			</p>
			{#if summaryQuery.data}
				<p
					class="mt-0.5 text-xs break-words text-muted-foreground"
					data-testid="instance-user-came-from"
				>
					{m.instance_user_came_from()}
					{cameFrom}
				</p>
			{/if}
		</div>
	</header>
	<div class="mt-4">
		<InstanceUserActionCell {...props} />
	</div>

	{#if usage.length}{@render usageList()}{/if}

	{@render workspaceList(summaryQuery.data?.workspaces ?? [])}
</article>

{#snippet usageList()}
	<section class="mt-5 border-t pt-4" aria-labelledby="user-usage-{user.id}">
		<h3 id="user-usage-{user.id}" class="font-semibold">{m.media_filter_usage()}</h3>
		<ul class="mt-2 divide-y" data-testid="instance-user-usage">
			{#each usage as item (item.key)}
				<li class="grid grid-cols-[7rem_8rem_minmax(0,1fr)] items-center gap-3 py-2.5 text-sm">
					<span>{limitLabel(item.key)}</span>
					<span class="tabular-nums"
						>{item.unlimited
							? amount(item.key, item.used)
							: `${amount(item.key, item.used)} / ${amount(item.key, item.limit)}`}</span
					>
					{#if !item.unlimited && item.limit > 0}
						<span class="h-2 overflow-hidden rounded-full bg-muted" aria-hidden="true">
							<span
								class="block h-full rounded-full bg-foreground"
								style:width={`${Math.min(100, (item.used / item.limit) * 100)}%`}
							></span>
						</span>
					{/if}
				</li>
			{/each}
		</ul>
	</section>
{/snippet}

{#snippet workspaceList(workspaces: NonNullable<typeof summaryQuery.data>['workspaces'])}
	{#if workspaces?.length}
		<section class="mt-5 border-t pt-4" aria-labelledby="user-workspaces-{user.id}">
			<h3 id="user-workspaces-{user.id}" class="font-semibold">{m.common_workspaces()}</h3>
			<ul class="mt-2 divide-y" data-testid="instance-user-workspaces">
				{#each workspaces as workspace (workspace.id)}
					<li class="flex items-center gap-2 py-2.5 text-sm">
						<ThemeIcon role="workspace" class="size-4 shrink-0 text-muted-foreground" />
						<span class="min-w-0 flex-1 truncate">{workspace.name}</span>
					</li>
				{/each}
			</ul>
		</section>
	{/if}
{/snippet}
