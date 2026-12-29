<!--
	Simple mode's Results page: one or two suggestions with an action, a period
	and an account, four totals against the period before, the trend, and the
	posts, newest first. YouTube's rules do not allow ranking its numbers, so the
	posts are not in order of views. Everything comes from the analytics overview
	the full page reads; a number a platform does not report shows a dash, never a
	zero.
-->
<script lang="ts">
	import { createInfiniteQuery, createQuery } from '@tanstack/svelte-query';
	import {
		analyticsOverviewQueryOptions,
		appendAnalyticsContentPage,
		recommendedTimesQueryOptions,
		type AnalyticsRangeDays
	} from '@openpost/query-catalog';
	import { Button } from '@openpost/ui/components/button';
	import { StatCard } from '@openpost/ui/components/dither';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { goto } from '$app/navigation';
	import type { components } from '#lib/api/types.js';
	import {
		changeFromPrevious,
		contentPerformance,
		newFollowers,
		postsChange,
		previousPeriod
	} from '#lib/analytics/post-performance.ts';
	import { resolveAppPath } from '#lib/app-path.ts';
	import AnalyticsExportDialog from '#lib/components/analytics-export-dialog.svelte';
	import AnalyticsPerformanceChart from '#lib/components/analytics-performance-chart.svelte';
	import ReportedOnlyNote from '#lib/components/analytics-reported-only-note.svelte';
	import AppSelect from '#lib/components/app-select.svelte';
	import EmptyState from '#lib/components/empty-state.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import PageContainer from '#lib/components/page-container.svelte';
	import PlatformIcon from '#lib/components/platform-icon.svelte';
	import SectionHeading from '#lib/components/section-heading.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { analyticsQueryAPI } from '#lib/query/analytics.ts';
	import { workspaceRhythmQuery } from '#lib/query/rhythm.ts';
	import { recommendedTimesQueryAPI } from '#lib/query/scheduling.ts';
	import { ui } from '#lib/stores/ui.svelte.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { formatSocialAccountLabel } from '#lib/utils.ts';
	import { formatWorkspaceTime } from '#lib/workspace-time.ts';

	type Overview = components['schemas']['Overview'];
	type MetricSummary = components['schemas']['MetricSummary'];
	type Content = components['schemas']['ContentOverview'];
	type ChartMetric = 'visibility' | 'engagement' | 'followers';

	const ranges = [7, 30, 90] as const satisfies readonly AnalyticsRangeDays[];
	let days = $state<(typeof ranges)[number]>(30);
	let accountId = $state('');
	let chartMetric = $state<ChartMetric>('visibility');
	let exportOpen = $state(false);

	const workspaceId = $derived(workspaceCtx.currentWorkspace?.id ?? '');
	const canEdit = $derived(Boolean(workspaceCtx.currentWorkspace?.can_edit));
	const timeZone = $derived(workspaceCtx.settings.timezone || 'UTC');
	const accountIds = $derived(accountId ? [accountId] : []);

	const overviewQuery = createInfiniteQuery(() =>
		analyticsOverviewQueryOptions(analyticsQueryAPI, workspaceId, {
			days,
			accountIds,
			sort: 'newest',
			limit: 20
		})
	);
	// The same filters over the days just before, for the comparison under each total.
	const previous = $derived(previousPeriod(days, new Date(), timeZone));
	const previousQuery = createInfiniteQuery(() =>
		analyticsOverviewQueryOptions(analyticsQueryAPI, workspaceId, {
			days: 0,
			from: previous.from,
			to: previous.to,
			accountIds,
			sort: 'newest',
			limit: 1
		})
	);
	const overview = $derived(
		(overviewQuery.data?.pages ?? []).reduce<Overview | null>(
			(combined, page) => (combined ? appendAnalyticsContentPage(combined, page) : page),
			null
		)
	);
	const previousOverview = $derived(previousQuery.data?.pages[0]);
	const previousSummary = $derived(previousOverview?.summary);
	const accounts = $derived(overview?.accounts ?? []);
	const summary = $derived(overview?.summary);
	const content = $derived(overview?.content ?? []);

	const rhythmQuery = createQuery(() => ({
		...workspaceRhythmQuery(workspaceId),
		enabled: Boolean(workspaceId) && canEdit
	}));
	const timesQuery = createQuery(() => ({
		...recommendedTimesQueryOptions(
			recommendedTimesQueryAPI,
			workspaceId,
			accountId ? [accountId] : accounts.map((account) => account.id)
		),
		enabled: Boolean(workspaceId) && canEdit && accounts.length > 0
	}));

	type Suggestion = { id: string; text: string; action: string; run: () => void };
	const suggestions = $derived.by(() => {
		const list: Suggestion[] = [];
		const rhythm = rhythmQuery.data;
		if (rhythm && rhythm.state === 'none' && !rhythm.paused_until) {
			list.push({
				id: 'schedule',
				text: m.results_suggest_nothing_planned(),
				action: m.results_suggest_nothing_planned_action(),
				run: startNewPost
			});
		}
		const best = timesQuery.data?.times?.find((time) => time.basis === 'own');
		if (best) {
			list.push({
				id: 'time',
				text: m.results_suggest_better_hour({ time: formatHour(best.at) }),
				action: m.results_suggest_better_hour_action(),
				run: () => void goto(resolveAppPath('/settings?tab=schedule'))
			});
		}
		return list.slice(0, 2);
	});

	type Total = {
		key: string;
		label: string;
		value: number | undefined;
		change: number | undefined;
		chart?: ChartMetric;
	};
	function measured(metric: MetricSummary | undefined) {
		return metric && metric.measured > 0 ? metric.value : undefined;
	}
	const totals = $derived.by((): Total[] => {
		if (!summary) return [];
		const before = previousSummary;
		return [
			{
				key: 'visibility',
				label: m.analytics_visibility(),
				value: measured(summary.visibility),
				change: changeFromPrevious(summary.visibility, before?.visibility),
				chart: 'visibility'
			},
			{
				key: 'engagement',
				label: m.analytics_summary_engagement(),
				value: measured(summary.engagement),
				change: changeFromPrevious(summary.engagement, before?.engagement),
				chart: 'engagement'
			},
			{
				key: 'followers',
				label: m.results_new_followers(),
				...newFollowers(summary.followers, before?.followers),
				chart: 'followers'
			},
			{
				// A post counts once, however many accounts it went to.
				key: 'published',
				label: m.results_posts_out(),
				value: overview?.publication_total,
				change: postsChange(overview?.publication_total, previousOverview?.publication_total)
			}
		];
	});

	const chartLabel = $derived(
		chartMetric === 'followers'
			? m.analytics_followers_over_time()
			: chartMetric === 'engagement'
				? m.analytics_daily_engagement()
				: m.analytics_visibility()
	);
	const loadError = $derived(
		overviewQuery.isError ? toUserMessage(overviewQuery.error, 'simple results') : ''
	);

	function startNewPost() {
		if (ui.startNewPost()) void goto(resolveAppPath('/'));
	}

	function formatNumber(value: number) {
		return new Intl.NumberFormat(getLocaleTag(), {
			notation: 'compact',
			maximumFractionDigits: 1
		}).format(value);
	}
	function formatValue(value: number | undefined) {
		return value === undefined ? '—' : formatNumber(value);
	}
	function formatChange(change: number) {
		const sign = change > 0 ? '+' : change < 0 ? '−' : '';
		return `${sign}${formatNumber(Math.abs(change))}`;
	}
	function formatHour(at: string) {
		return formatWorkspaceTime(at, { hour: 'numeric', minute: '2-digit' });
	}
	function formatShortDate(value: string) {
		return new Intl.DateTimeFormat(getLocaleTag(), {
			month: 'short',
			day: 'numeric',
			timeZone
		}).format(new Date(value));
	}
	function totalColor(key: string) {
		if (key === 'followers') return 'green';
		return key === 'engagement' ? 'purple' : 'ink';
	}
	function postTitle(item: Content) {
		return item.title || item.excerpt || m.common_untitled_post();
	}
</script>

<PageContainer
	title={m.common_analytics()}
	themeIconRole="analytics"
	{actions}
	headerActionLayout="inline"
	loading={overviewQuery.isPending && Boolean(workspaceId)}
	loadingMessage={m.common_loading()}
	loadingLayout="dashboard"
>
	{#if !loadError && accounts.length > 0}
		<div class="space-y-6" data-testid="simple-results">
			{#if suggestions.length}{@render suggestionList()}{/if}
			{@render filters()}
			{@render totalCards()}
			{@render trend()}
			{@render posts()}
		</div>
	{:else if loadError}
		<InlineNotice tone="error" message={loadError}>
			{#snippet actions()}
				<Button variant="outline" size="sm" onclick={() => overviewQuery.refetch()}>
					{m.common_retry()}
				</Button>
			{/snippet}
		</InlineNotice>
	{:else}
		<EmptyState
			themeIconRole="users"
			title={m.analytics_no_accounts_title()}
			actionHref="/settings?tab=accounts"
			actionLabel={m.common_connect_an_account()}
			size="lg"
		/>
	{/if}
</PageContainer>

<AnalyticsExportDialog
	bind:open={exportOpen}
	{workspaceId}
	{days}
	rangeLabel={m.results_last_days({ days })}
	{accountIds}
	{accounts}
	metrics={overview?.content_metric_keys ?? []}
/>

{#snippet actions()}
	{#if accounts.length > 0}
		<Button variant="outline" onclick={() => (exportOpen = true)}>
			<ThemeIcon role="download" class="size-4" />
			{m.common_export()}
		</Button>
	{/if}
{/snippet}

{#snippet suggestionList()}
	<ul class="grid gap-2" aria-label={m.results_suggestions()}>
		{#each suggestions as suggestion (suggestion.id)}
			<li
				class="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl border bg-card px-4 py-3"
				data-suggestion={suggestion.id}
			>
				<ThemeIcon role="sparkles" class="size-4 shrink-0 text-primary" />
				<p class="min-w-0 flex-1 basis-48 text-sm">{suggestion.text}</p>
				<Button variant="outline" size="sm" onclick={suggestion.run}>{suggestion.action}</Button>
			</li>
		{/each}
	</ul>
{/snippet}

{#snippet filters()}
	<div class="flex flex-wrap gap-2">
		<AppSelect
			class="h-11 w-full sm:h-9 sm:w-40"
			ariaLabel={m.results_period()}
			value={String(days)}
			options={ranges.map((range) => ({
				value: String(range),
				label: m.results_last_days({ days: range })
			}))}
			onValueChange={(value) => (days = Number(value) as typeof days)}
		/>
		<AppSelect
			class="h-11 w-full sm:h-9 sm:w-56"
			ariaLabel={m.common_account()}
			value={accountId}
			options={[
				{ value: '', label: m.common_all_accounts() },
				...accounts.map((account) => ({
					value: account.id,
					label: formatSocialAccountLabel(account.username, account.platform)
				}))
			]}
			onValueChange={(value) => (accountId = value)}
		/>
	</div>
{/snippet}

{#snippet trend()}
	<section
		class="min-w-0 rounded-xl border bg-card p-4 text-card-foreground sm:p-5"
		aria-labelledby="results-chart-heading"
	>
		<SectionHeading level={2} size="section" id="results-chart-heading" class="mb-4">
			{chartLabel}
		</SectionHeading>
		<AnalyticsPerformanceChart
			points={overview?.trends?.[chartMetric] ?? []}
			followerSeries={overview?.follower_series ?? []}
			metric={chartMetric}
			label={chartLabel}
			emptyLabel={m.analytics_no_daily_changes()}
			otherLabel={chartMetric === 'followers'
				? m.analytics_other_accounts()
				: m.analytics_other_networks()}
			formatValue={formatNumber}
			formatDate={formatShortDate}
		/>
	</section>
{/snippet}

{#snippet posts()}
	<section aria-labelledby="results-posts-heading">
		<SectionHeading level={2} size="section" id="results-posts-heading" class="mb-3">
			{m.common_posts()}
		</SectionHeading>
		{#if content.length === 0}
			<p class="rounded-xl border border-dashed p-6 text-center text-sm text-muted-foreground">
				{m.results_no_posts({ days })}
			</p>
		{:else}
			<div class="overflow-x-auto rounded-xl border">
				<!-- A phone has no room for five columns: the date moves under the title there. -->
				<table class="w-full text-sm sm:min-w-[34rem]" data-testid="results-posts">
					<thead class="bg-muted/40 text-xs text-muted-foreground">
						<tr>
							<th scope="col" class="px-3 py-2 text-start font-medium">{m.common_post()}</th>
							<th scope="col" class="px-3 py-2 text-start font-medium max-sm:hidden"
								>{m.analytics_table_published()}</th
							>
							<th scope="col" class="px-2 py-2 text-end font-medium whitespace-nowrap sm:px-3"
								>{m.analytics_views()}</th
							>
							<th scope="col" class="px-2 py-2 text-end font-medium whitespace-nowrap sm:px-3"
								>{m.analytics_likes()}</th
							>
							<th scope="col" class="px-2 py-2 text-end font-medium whitespace-nowrap sm:px-3"
								>{m.common_comments()}</th
							>
						</tr>
					</thead>
					<tbody class="divide-y">
						{#each content as item, index (item.reference.rendition_id || item.reference.publication_id || index)}
							{@render postRow(item)}
						{/each}
					</tbody>
				</table>
			</div>
			{#if overviewQuery.hasNextPage}
				<div class="mt-3 flex justify-center">
					<Button
						variant="outline"
						disabled={overviewQuery.isFetchingNextPage}
						onclick={() => overviewQuery.fetchNextPage()}>{m.common_load_more()}</Button
					>
				</div>
			{/if}
		{/if}
	</section>
{/snippet}

{#snippet postRow(item: Content)}
	{@const performance = contentPerformance(item)}
	<tr>
		<td class="px-3 py-2">
			<div class="flex min-w-0 items-center gap-2">
				{#if item.platform === 'youtube'}
					<span class="shrink-0 text-xs text-muted-foreground">YouTube</span>
				{:else}
					<PlatformIcon platform={item.platform} class="size-4 shrink-0" />
				{/if}
				<!-- A title can be one long web address; it wraps so the numbers stay on screen. -->
				<div class="min-w-0">
					{#if item.reference.publication_id}
						<a
							class="line-clamp-2 font-medium wrap-anywhere hover:underline"
							href={resolveAppPath(`/publications/${item.reference.publication_id}`)}
							>{postTitle(item)}</a
						>
					{:else}
						<span class="line-clamp-2 font-medium wrap-anywhere">{postTitle(item)}</span>
					{/if}
					{#if item.published_at}
						<span class="block text-xs text-muted-foreground sm:hidden"
							>{formatShortDate(item.published_at)}</span
						>
					{/if}
				</div>
			</div>
		</td>
		<td class="px-3 py-2 whitespace-nowrap text-muted-foreground max-sm:hidden">
			{item.published_at ? formatShortDate(item.published_at) : '—'}
		</td>
		<td class="px-2 py-2 text-end tabular-nums sm:px-3">{formatValue(performance.views)}</td>
		<td class="px-2 py-2 text-end tabular-nums sm:px-3">{formatValue(performance.likes)}</td>
		<td class="px-2 py-2 text-end tabular-nums sm:px-3">{formatValue(performance.comments)}</td>
	</tr>
{/snippet}

{#snippet totalCards()}
	<section aria-label={m.results_totals()}>
		<div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
			{#each totals as total (total.key)}
				<StatCard
					label={total.label}
					value={formatValue(total.value)}
					delta={total.change}
					deltaText={total.change === undefined ? undefined : formatChange(total.change)}
					deltaLabel={total.change === undefined ? undefined : m.results_than_before({ days })}
					color={totalColor(total.key)}
					pressed={total.chart !== undefined && chartMetric === total.chart}
					onclick={total.chart ? () => (chartMetric = total.chart!) : undefined}
					testId="results-total-{total.key}"
				/>
			{/each}
		</div>
		<ReportedOnlyNote
			accounts={accounts.filter((account) => !accountId || account.id === accountId)}
		/>
	</section>
{/snippet}
