<!--
	The instance overview for operators. The wide column says what needs a look
	now (recent failures, accounts to reconnect) and the last 30 days of sign-ups
	or posts, and how far new users come; the narrow column holds today's totals,
	posts per platform and the running version. Every number but the steps of new
	users comes from the admin overview read.
-->
<script lang="ts">
	import { readQueryErrorMessage } from '#lib/query/error-message.ts';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import InstanceAdminSteps from '#lib/components/instance-admin-steps.svelte';
	import InstanceAdminTrend from '#lib/components/instance-admin-trend.svelte';
	import PageLoading from '#lib/components/page-loading.svelte';
	import { Button } from '@openpost/ui/components/button';
	import { Tabs, TabsList, TabsTrigger } from '@openpost/ui/components/tabs';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { getPlatformName } from '#lib/utils.ts';
	import { createQuery } from '@tanstack/svelte-query';
	import {
		adminQueryKeys,
		instanceOverviewQueryOptions,
		OpenPostQueryError,
		type UpdateStatus
	} from '@openpost/query-catalog';
	import { adminQueryAPI } from '#lib/query/admin.ts';
	import { queryClient } from '#lib/query/client.ts';
	import {
		registerSettingsInitialLoad,
		SETTINGS_INITIAL_LOAD_PARTICIPANT
	} from '#lib/settings-initial-load.svelte.ts';

	let { status = null }: { status?: UpdateStatus | null } = $props();

	let authorizationError = $state('');
	const overviewQuery = createQuery(() => ({
		...instanceOverviewQueryOptions(adminQueryAPI),
		enabled: !authorizationError
	}));
	const overview = $derived(authorizationError ? null : (overviewQuery.data ?? null));
	const overviewLoading = $derived(!authorizationError && overviewQuery.isPending);
	const overviewError = $derived(
		authorizationError || readQueryErrorMessage(overviewQuery.error) || ''
	);
	const reportInitialLoad = registerSettingsInitialLoad(
		SETTINGS_INITIAL_LOAD_PARTICIPANT.instanceOverview
	);
	$effect(() => reportInitialLoad(overviewLoading && !overview));
	$effect(() => {
		const cause = overviewQuery.error;
		if (!(cause instanceof OpenPostQueryError) || (cause.status !== 401 && cause.status !== 403))
			return;
		authorizationError = cause.message;
		queryClient.removeQueries({
			queryKey: adminQueryKeys.overview(),
			exact: true
		});
	});
	async function retryOverview() {
		authorizationError = '';
		await overviewQuery.refetch();
	}

	let trend = $state<'signups' | 'posts'>('signups');
	const attentionCount = $derived(
		overview ? Number(overview.failed_last_7_days > 0) + Number(overview.reconnect_accounts > 0) : 0
	);
	const platformMax = $derived(
		Math.max(1, ...(overview?.platform_publications ?? []).map((item) => item.count))
	);

	function formatNumber(value: number) {
		return new Intl.NumberFormat(getLocaleTag()).format(value);
	}
</script>

<section data-testid="instance-admin-overview" aria-label={m.settings_instance_overview()}>
	{#if overviewError}
		<InlineNotice tone={overview ? 'warning' : 'error'} message={overviewError}>
			{#snippet actions()}
				<Button variant="outline" size="sm" onclick={retryOverview}>
					{m.common_retry()}
				</Button>
			{/snippet}
		</InlineNotice>
	{/if}
	{#if overviewLoading && !overview}
		<PageLoading layout="grid" label={m.common_loading()} items={4} />
	{:else if overview}
		<div class="grid items-start gap-4 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
			<div class="grid min-w-0 gap-4">
				{@render attention(overview)}
				{@render lastThirtyDays(overview)}
				<InstanceAdminSteps />
			</div>
			<div class="grid min-w-0 gap-4">
				{@render totals(overview)}
				{@render platforms(overview)}
				{#if status}{@render version(status)}{/if}
			</div>
		</div>
	{/if}
</section>

{#snippet attention(overview: NonNullable<typeof overviewQuery.data>)}
	<section class="rounded-xl border bg-card p-4 sm:p-5" aria-labelledby="instance-attention-title">
		<h2 id="instance-attention-title" class="flex items-center gap-2 font-semibold">
			{m.common_needs_attention()}
			{#if attentionCount > 0}
				<span
					class="rounded-full bg-primary/15 px-2 text-sm text-primary tabular-nums"
					data-testid="instance-attention-count">{attentionCount}</span
				>
			{/if}
		</h2>
		<ul class="mt-3 divide-y">
			{#if overview.failed_last_7_days > 0}
				<li class="flex items-start gap-3 py-3" data-attention="failed">
					<ThemeIcon role="notification" class="mt-0.5 size-5 shrink-0 text-destructive" />
					<div class="min-w-0">
						<p class="font-medium">
							{m.instance_overview_failed({ count: overview.failed_last_7_days })}
						</p>
						{#if overview.failed_top_platform}
							<p class="text-sm text-muted-foreground">
								{m.instance_overview_failed_most({
									platform: getPlatformName(overview.failed_top_platform)
								})}
							</p>
						{/if}
					</div>
				</li>
			{/if}
			{#if overview.reconnect_accounts > 0}
				<li class="flex items-start gap-3 py-3" data-attention="reconnect">
					<ThemeIcon role="link" class="mt-0.5 size-5 shrink-0 text-warning-foreground" />
					<div class="min-w-0">
						<p class="font-medium">
							{m.instance_overview_reconnect({ count: overview.reconnect_accounts })}
						</p>
						<p class="text-sm text-muted-foreground">
							{m.instance_overview_reconnect_teams({ count: overview.reconnect_workspaces })}
						</p>
					</div>
				</li>
			{/if}
			{#if attentionCount === 0}
				<li class="flex items-center gap-3 py-3 text-sm text-muted-foreground">
					<ThemeIcon role="check" class="size-5 shrink-0 text-success-foreground" />
					{m.instance_overview_all_clear()}
				</li>
			{/if}
		</ul>
	</section>
{/snippet}

{#snippet lastThirtyDays(overview: NonNullable<typeof overviewQuery.data>)}
	<section
		class="min-w-0 rounded-xl border bg-card p-4 sm:p-5"
		aria-labelledby="instance-trend-title"
	>
		<div class="flex flex-wrap items-center justify-between gap-2">
			<h2 id="instance-trend-title" class="font-semibold">{m.settings_instance_last_30_days()}</h2>
			<Tabs value={trend} onValueChange={(value) => (trend = value as typeof trend)}>
				<TabsList>
					<TabsTrigger value="signups">{m.instance_overview_signups()}</TabsTrigger>
					<TabsTrigger value="posts">{m.results_posts_out()}</TabsTrigger>
				</TabsList>
			</Tabs>
		</div>
		<p class="mt-3 flex items-baseline gap-2">
			<span
				class="text-3xl font-semibold tracking-tight tabular-nums"
				data-testid="instance-trend-total"
				>{formatNumber(
					trend === 'signups' ? overview.new_users_last_30_days : overview.published_last_30_days
				)}</span
			>
			<span class="text-sm text-muted-foreground"
				>{trend === 'signups'
					? m.settings_instance_new_users()
					: m.settings_instance_successful_publications()}</span
			>
		</p>
		<div class="mt-4">
			<InstanceAdminTrend
				points={(trend === 'signups'
					? overview.user_registration_trend
					: overview.publication_trend) ?? []}
				label={trend === 'signups'
					? m.settings_instance_registration_trend()
					: m.common_publishing_activity()}
				seriesLabel={trend === 'signups'
					? m.settings_instance_new_accounts()
					: m.settings_instance_successful_publications()}
				emptyLabel={m.settings_instance_chart_no_activity()}
			/>
		</div>
	</section>
{/snippet}

{#snippet totals(overview: NonNullable<typeof overviewQuery.data>)}
	<section class="rounded-xl border bg-card p-4 sm:p-5" aria-labelledby="instance-now-title">
		<h2 id="instance-now-title" class="font-semibold">{m.instance_overview_now()}</h2>
		<dl class="mt-2 divide-y">
			{#each [{ label: m.settings_instance_total_users(), value: overview.total_users }, { label: m.common_workspaces(), value: overview.total_workspaces }, { label: m.instance_overview_paying_teams(), value: overview.paying_organizations }, { label: m.instance_overview_posts(), value: overview.published_this_month }] as row (row.label)}
				<div class="flex items-baseline justify-between gap-3 py-2.5">
					<dt class="text-sm text-muted-foreground">{row.label}</dt>
					<dd class="text-xl font-semibold tabular-nums">{formatNumber(row.value)}</dd>
				</div>
			{/each}
		</dl>
	</section>
{/snippet}

{#snippet platforms(overview: NonNullable<typeof overviewQuery.data>)}
	{#if (overview.platform_publications ?? []).length > 0}
		<section
			class="rounded-xl border bg-card p-4 sm:p-5"
			aria-labelledby="instance-platforms-title"
		>
			<h2 id="instance-platforms-title" class="font-semibold">{m.instance_overview_platforms()}</h2>
			<p class="text-xs text-muted-foreground">{m.settings_instance_last_30_days()}</p>
			<ul class="mt-3 grid gap-2.5" data-testid="instance-platforms">
				{#each overview.platform_publications ?? [] as item (item.platform)}
					<li class="grid grid-cols-[6.5rem_minmax(0,1fr)_auto] items-center gap-3 text-sm">
						<span class="truncate">{getPlatformName(item.platform)}</span>
						<span class="h-2.5 overflow-hidden rounded-full bg-muted" aria-hidden="true">
							<span
								class="block h-full rounded-full bg-foreground"
								style:width={`${(item.count / platformMax) * 100}%`}
							></span>
						</span>
						<span class="text-end tabular-nums">{formatNumber(item.count)}</span>
					</li>
				{/each}
			</ul>
		</section>
	{/if}
{/snippet}

{#snippet version(status: UpdateStatus)}
	<section class="rounded-xl border bg-card p-4 sm:p-5" aria-labelledby="instance-version-title">
		<h2 id="instance-version-title" class="font-semibold">{m.instance_overview_version()}</h2>
		<div class="mt-2 flex flex-wrap items-center justify-between gap-2">
			<span class="text-2xl font-semibold tabular-nums">{status.running_version}</span>
			<span class="flex items-center gap-1.5 text-sm text-muted-foreground">
				<span
					class={[
						'size-2 rounded-full',
						status.state === 'update_available' ? 'bg-warning-foreground' : 'bg-success-foreground'
					]}
					aria-hidden="true"
				></span>
				{status.state === 'update_available'
					? m.settings_instance_update_available({ version: status.latest_version ?? '' })
					: status.state === 'current'
						? m.instance_overview_up_to_date()
						: m.workflows_running()}
			</span>
		</div>
	</section>
{/snippet}
