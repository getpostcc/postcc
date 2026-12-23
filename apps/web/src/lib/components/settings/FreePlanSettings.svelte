<!--
	The plan page of an organization on the free plan. The plan card shows the
	three limits people meet first as gauges and the rest as bars; then where
	the paid plans and the starter tasks that raise a limit for good. The paid
	plans can be chosen here once the server can take payment; until then the
	page points to where they are described.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import {
		billingCheckoutConfigQueryOptions,
		billingStatusQueryOptions
	} from '@openpost/query-catalog';
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { resolveAppPath } from '#lib/app-path.ts';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { productSite } from '#lib/product-site.ts';
	import type { AllowanceItem, WorkspaceAllowance } from '#lib/query/allowance.ts';
	import { billingQueryAPI } from '#lib/query/billing.ts';
	import { starterTasksQuery } from '#lib/query/starter-tasks.ts';
	import { createAIAvailability } from '#lib/ai-availability.ts';
	import { planUsageAmount, planUsageRow, type PlanUsageRow } from '#lib/settings/plan-usage.ts';
	import PlanUpgrade from './PlanUpgrade.svelte';
	import { starterTaskTitle } from '#lib/starter-task-title.ts';

	let { allowance, workspaceId }: { allowance: WorkspaceAllowance; workspaceId: string } = $props();

	const renews = $derived(
		new Date(allowance.renewsAt).toLocaleDateString(getLocaleTag(), {
			month: 'long',
			day: 'numeric'
		})
	);

	const trialEnds = $derived(
		allowance.trial
			? new Date(allowance.trial.endsAt).toLocaleDateString(getLocaleTag(), {
					month: 'long',
					day: 'numeric'
				})
			: ''
	);

	type Row = PlanUsageRow;
	const amount = planUsageAmount;
	const gaugeKeys: AllowanceItem['key'][] = [
		'social_accounts',
		'publications_monthly',
		'team_members'
	];
	const aiWriting = createAIAvailability();
	const rows = $derived(
		allowance.items
			.filter((item) => item.key !== 'ai_actions_monthly' || aiWriting.available)
			.map(planUsageRow)
	);
	const gauges = $derived(gaugeKeys.flatMap((key) => rows.filter((row) => row.item.key === key)));
	const bars = $derived(rows.filter((row) => !gaugeKeys.includes(row.item.key)));

	// Paid plans are offered only where the server can take payment. A server
	// without it answers that it is not configured, which is not an error here.
	const checkoutQuery = createQuery(() => ({
		...billingCheckoutConfigQueryOptions(billingQueryAPI),
		retry: false
	}));
	const billingQuery = createQuery(() => billingStatusQueryOptions(billingQueryAPI, workspaceId));
	const canUpgrade = $derived(Boolean(checkoutQuery.data));

	// The tasks raise limits only while rewards apply.
	const tasksQuery = createQuery(() => starterTasksQuery(workspaceId, true));
	const tasks = $derived(
		tasksQuery.data?.rewards
			? (tasksQuery.data.tasks ?? []).filter((task) => task.state !== 'skipped')
			: []
	);
	const tasksDone = $derived(tasks.filter((task) => task.state === 'done').length);

	// The ring's circumference for a radius of 42 in a 100-unit box.
	const ring = 2 * Math.PI * 42;
</script>

<div class="grid gap-5" data-testid="plan-usage">
	<section class="rounded-xl border bg-card" aria-labelledby="plan-current-title">
		<div
			class="grid gap-5 p-4 md:p-6 lg:grid-cols-[minmax(13rem,1fr)_minmax(0,1.3fr)] lg:items-center"
		>
			<div class="min-w-0">
				<p class="text-sm text-muted-foreground">{m.settings_current_plan()}</p>
				<h2 id="plan-current-title" class="mt-1 text-2xl font-semibold tracking-tight">
					{m.plan_free_title()}
				</h2>
				<p class="mt-2 text-sm text-muted-foreground">{m.plan_free_summary({ date: renews })}</p>
				{#if allowance.trial}
					<div class="mt-3" data-testid="plan-trial">
						<InlineNotice
							tone="info"
							message={m.plan_trial_running({ plan: allowance.trial.planName, date: trialEnds })}
						>
							<p class="mt-1">{m.plan_trial_after()}</p>
						</InlineNotice>
					</div>
				{/if}
				{@render gaugeNotes()}
			</div>
			<ul class="grid grid-cols-3 gap-3">
				{#each gauges as row (row.item.key)}
					<li data-limit={row.item.key}>{@render gauge(row)}</li>
				{/each}
			</ul>
		</div>
		{#if bars.length}
			<ul class="divide-y border-t">
				{#each bars as row (row.item.key)}
					<li class="px-4 py-3 md:px-6" data-limit={row.item.key}>{@render bar(row)}</li>
				{/each}
			</ul>
		{/if}
	</section>

	{#if canUpgrade}
		<PlanUpgrade
			canManage={billingQuery.data?.can_manage_billing ?? false}
			trialRunning={Boolean(allowance.trial)}
		/>
	{:else if !checkoutQuery.isPending}
		<section class="rounded-xl border bg-card p-4 md:p-6" aria-labelledby="plan-more-title">
			<h3 id="plan-more-title" class="font-semibold">{m.plan_more_title()}</h3>
			<div class="mt-2 flex flex-wrap items-center justify-between gap-3">
				<p class="text-sm text-muted-foreground">{m.plan_more_paid()}</p>
				<Button
					variant="outline"
					class="min-h-11 md:min-h-9"
					href={productSite.pricing}
					target="_blank"
					rel="noopener noreferrer"
				>
					{m.plan_see_prices()}
					<ThemeIcon role="external-link" class="size-3.5" />
				</Button>
			</div>
		</section>
	{/if}

	{#if tasks.length}
		{@render starterTasks()}
	{/if}
</div>

{#snippet gauge(row: Row)}
	<div class="flex flex-col items-center gap-1.5 text-center">
		<div
			class="relative size-20 md:size-24"
			role="progressbar"
			aria-labelledby={`plan-usage-${row.item.key}`}
			aria-valuemin={0}
			aria-valuemax={row.item.unlimited ? undefined : row.item.limit}
			aria-valuenow={row.item.unlimited ? undefined : Math.min(row.taken, row.item.limit)}
			aria-valuetext={row.text}
		>
			<svg viewBox="0 0 100 100" class="size-full -rotate-90" aria-hidden="true">
				<circle cx="50" cy="50" r="42" fill="none" stroke-width="8" class="stroke-muted" />
				<circle
					cx="50"
					cy="50"
					r="42"
					fill="none"
					stroke-width="8"
					stroke-linecap="round"
					stroke-dasharray={ring}
					stroke-dashoffset={ring * (1 - (row.item.unlimited ? 0 : row.share))}
					class={row.full && row.item.key === 'publications_monthly'
						? 'stroke-destructive'
						: 'stroke-foreground'}
				/>
			</svg>
			<span
				class="absolute inset-0 flex items-center justify-center px-2 text-sm font-semibold tabular-nums md:text-base"
				>{row.item.unlimited && row.item.key === 'publications_monthly'
					? m.plan_usage_unlimited()
					: row.item.unlimited
						? amount(row.item.key, row.taken)
						: `${amount(row.item.key, row.taken)} / ${amount(row.item.key, row.item.limit)}`}</span
			>
		</div>
		<span id={`plan-usage-${row.item.key}`} class="text-sm">{row.label}</span>
		<!-- Posts are not counted while they are unlimited, so there is no number to show. -->
		{#if row.item.unlimited && row.item.key !== 'publications_monthly'}
			<span class="-mt-1 text-xs text-muted-foreground">{m.plan_usage_unlimited()}</span>
		{/if}
		<span class="sr-only">{row.text}</span>
	</div>
{/snippet}

{#snippet gaugeNotes()}
	<ul class="mt-3 grid gap-1 text-xs text-muted-foreground" data-testid="plan-usage-notes">
		{#each gauges as row (row.item.key)}
			{#if row.item.key === 'publications_monthly' && !row.item.unlimited}
				<li>
					{row.label} · {m.home_allowance_detail({
						used: row.item.used,
						queued: row.item.queued
					})}
				</li>
			{/if}
			{#if row.item.granted > 0 && !allowance.trial}
				<li>
					{row.label} · {m.plan_usage_granted({
						amount: amount(row.item.key, row.item.granted)
					})}
				</li>
			{/if}
		{/each}
	</ul>
{/snippet}

{#snippet bar(row: Row)}
	<div class="flex items-baseline justify-between gap-3">
		<span id={`plan-usage-${row.item.key}`} class="text-sm font-medium">{row.label}</span>
		<span class="text-sm text-muted-foreground tabular-nums">{row.text}</span>
	</div>
	{#if !row.item.unlimited}
		<div
			class="mt-2 h-2 overflow-hidden rounded-full bg-muted"
			role="progressbar"
			aria-labelledby={`plan-usage-${row.item.key}`}
			aria-valuemin={0}
			aria-valuemax={row.item.limit}
			aria-valuenow={Math.min(row.taken, row.item.limit)}
		>
			<div
				class={['h-full rounded-full', row.full ? 'bg-destructive' : 'bg-foreground']}
				style:width={`${row.share * 100}%`}
			></div>
		</div>
	{/if}
	{#if row.item.key === 'media_bytes_stored' && allowance.publishedVideoDays > 0}
		<p class="mt-1.5 text-sm text-muted-foreground" data-testid="plan-video-period">
			{m.plan_video_period({ days: allowance.publishedVideoDays })}
		</p>
	{/if}
	{@render granted(row)}
{/snippet}

{#snippet granted(row: Row)}
	{#if row.item.granted > 0 && !allowance.trial}
		<span class="block text-xs text-muted-foreground">
			{m.plan_usage_granted({ amount: amount(row.item.key, row.item.granted) })}
		</span>
	{/if}
{/snippet}

{#snippet starterTasks()}
	<section class="rounded-xl border bg-card p-4 md:p-6" aria-labelledby="plan-tasks-title">
		<div class="flex flex-wrap items-start justify-between gap-2">
			<div>
				<h3 id="plan-tasks-title" class="font-semibold">{m.home_tasks_title()}</h3>
				<p class="text-sm text-muted-foreground">{m.plan_more_tasks()}</p>
			</div>
			<span class="text-sm text-muted-foreground tabular-nums">
				{m.home_guide_progress({ done: tasksDone, total: tasks.length })}
			</span>
		</div>
		<ul class="mt-4 grid gap-x-6 gap-y-3 sm:grid-cols-2 xl:grid-cols-4" data-testid="plan-tasks">
			{#each tasks as task (task.key)}
				<li class="flex items-center gap-2.5 text-sm" data-state={task.state}>
					{#if task.state === 'done'}
						<span
							class="flex size-5 shrink-0 items-center justify-center rounded-full bg-foreground text-background"
						>
							<ThemeIcon role="check" class="size-3.5" />
							<span class="sr-only">{m.common_completed()}</span>
						</span>
					{:else}
						<span class="size-5 shrink-0 rounded-full border-2" aria-hidden="true"></span>
					{/if}
					<span class={task.state === 'done' ? 'text-muted-foreground' : ''}>
						{starterTaskTitle(task.key)}
					</span>
				</li>
			{/each}
		</ul>
		{#if tasksDone < tasks.length}
			<Button variant="outline" class="mt-4 min-h-11 md:min-h-9" href={resolveAppPath('/home')}>
				{m.plan_more_tasks_action()}
			</Button>
		{/if}
	</section>
{/snippet}
