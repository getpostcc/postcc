<!--
	One user on the instance Users page: who they are and their plan, then the
	usage of the organization they created against its limits, the extra
	allowance on record, and the Workspaces they belong to. Usage and allowance
	are read when the panel opens, since both move while people post.
-->
<script lang="ts">
	import { Badge } from '@openpost/ui/components/badge';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { createQuery } from '@tanstack/svelte-query';
	import {
		instanceUserSummaryQueryOptions,
		userAllowanceGrantsQueryOptions
	} from '@openpost/query-catalog';
	import type { ComponentProps } from 'svelte';
	import InstanceUserActionCell from '#lib/components/instance-user-action-cell.svelte';
	import InstanceUserAvatar from '#lib/components/instance-user-avatar.svelte';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { instancePlanLabel } from '#lib/instance-user-plan.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { adminQueryAPI } from '#lib/query/admin.ts';

	type Props = ComponentProps<typeof InstanceUserActionCell>;

	let props: Props = $props();
	const user = $derived(props.user);

	const summaryQuery = createQuery(() => instanceUserSummaryQueryOptions(adminQueryAPI, user.id));
	const grantsQuery = createQuery(() => ({
		...userAllowanceGrantsQueryOptions(adminQueryAPI, user.id),
		enabled: Boolean(props.onAdjustAllowance)
	}));

	const name = $derived(user.display_name.trim() || user.email);
	const shownUsage = ['social_accounts', 'publications_monthly', 'team_members'];
	const usage = $derived(
		shownUsage.flatMap(
			(key) => summaryQuery.data?.usage?.items?.filter((item) => item.key === key) ?? []
		)
	);
	const grants = $derived((grantsQuery.data?.grants ?? []).filter((grant) => grant.amount !== 0));

	function limitLabel(key: string) {
		if (key === 'publications_monthly') return m.plan_usage_posts();
		if (key === 'social_accounts') return m.common_accounts();
		if (key === 'team_members') return m.settings_members();
		if (key === 'workspaces') return m.common_workspaces();
		if (key === 'media_bytes_stored') return m.plan_usage_storage();
		return m.admin_allowance_uploads();
	}
	function grantSource(grant: { source: string; expires_at?: string | null }) {
		const source =
			grant.source === 'admin' ? m.instance_user_grant_admin() : m.instance_user_grant_task();
		if (!grant.expires_at) return source;
		return `${source} · ${m.instance_user_grant_until({ date: formatDate(grant.expires_at) })}`;
	}
	function formatNumber(value: number) {
		return new Intl.NumberFormat(getLocaleTag()).format(value);
	}
	function formatDate(value: string | undefined | null) {
		if (!value) return '—';
		const date = new Date(value);
		if (Number.isNaN(date.getTime())) return '—';
		return new Intl.DateTimeFormat(getLocaleTag(), { dateStyle: 'medium' }).format(date);
	}
</script>

<article class="min-w-0 rounded-xl border bg-card p-4 sm:p-5" data-testid="instance-user-detail">
	<header class="flex flex-wrap items-start gap-4">
		<InstanceUserAvatar {user} class="size-14" />
		<div class="min-w-0 flex-1">
			<h2 class="flex flex-wrap items-center gap-2 text-lg font-semibold">
				<span class="truncate">{name}</span>
				<Badge tone="info">{instancePlanLabel(user.plan_ids ?? [])}</Badge>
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
		</div>
	</header>
	<div class="mt-4">
		<InstanceUserActionCell {...props} />
	</div>

	{#if usage.length}{@render usageList()}{/if}

	{#if props.onAdjustAllowance}{@render grantList()}{/if}

	{@render workspaceList(summaryQuery.data?.workspaces ?? [])}
</article>

{#snippet usageList()}
	<section class="mt-5 border-t pt-4" aria-labelledby="user-usage-{user.id}">
		<h3 id="user-usage-{user.id}" class="font-semibold">{m.media_filter_usage()}</h3>
		<ul class="mt-2 divide-y" data-testid="instance-user-usage">
			{#each usage as item (item.key)}
				<li class="grid grid-cols-[7rem_6rem_minmax(0,1fr)] items-center gap-3 py-2.5 text-sm">
					<span>{limitLabel(item.key)}</span>
					<span class="tabular-nums"
						>{item.unlimited
							? formatNumber(item.used)
							: `${formatNumber(item.used)} / ${formatNumber(item.limit)}`}</span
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

{#snippet grantList()}
	<section class="mt-5 border-t pt-4" aria-labelledby="user-grants-{user.id}">
		<h3 id="user-grants-{user.id}" class="font-semibold">{m.instance_user_extra_allowance()}</h3>
		<ul class="mt-2 divide-y" data-testid="instance-user-grants">
			{#each grants as grant (`${grant.source}:${grant.source_key}:${grant.limit_key}`)}
				<li class="flex flex-wrap items-baseline gap-x-2 py-2.5 text-sm">
					<span class="w-28 shrink-0">{limitLabel(grant.limit_key)}</span>
					<span class="font-medium tabular-nums">+{formatNumber(grant.amount)}</span>
					<span class="text-muted-foreground">· {grantSource(grant)}</span>
				</li>
			{:else}
				<li class="py-2.5 text-sm text-muted-foreground">{m.common_none()}</li>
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
