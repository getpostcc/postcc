<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import {
		postingPlanQueryKeys,
		postingPlansQueryOptions,
		workspaceAccountsQueryOptions,
		type PostingPlan
	} from '@openpost/query-catalog';
	import { createQuery } from '@tanstack/svelte-query';
	import DestructiveConfirmDialog from '#lib/components/destructive-confirm-dialog.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import PageLoading from '#lib/components/page-loading.svelte';
	import SectionHeader from '#lib/components/section-header.svelte';
	import { client } from '#lib/api/client.ts';
	import { destinationAccountLabel } from '#lib/components/account-presentation.ts';
	import { postingPlanName } from '#lib/components/compose/posting-plan-choice.svelte.ts';
	import type { DestructiveActionOutcome } from '#lib/destructive-action-outcome.ts';
	import { toUserMessage } from '#lib/errors.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { queryAPI } from '#lib/query/api.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { postingPlanQueryAPI } from '#lib/query/scheduling.ts';
	import { formatWallClockTime } from '#lib/relative-time.ts';
	import { getTimezoneLabel } from '#lib/settings/settings-data.ts';
	import { showToast } from '#lib/toast.ts';
	import {
		ownTimeAccounts,
		rowsFromTimes,
		summarizeRows,
		type PlanRow
	} from '#lib/posting-plan-rows.ts';
	import PostingPlanDialog from './posting-plan-dialog.svelte';

	interface Props {
		workspaceId: string;
		timezone: string;
		weekStart: number;
		/** Called after a save or delete, so the weekly times below show the default plan again. */
		onChanged: () => void;
	}

	let { workspaceId, timezone, weekStart, onChanged }: Props = $props();

	const plansQuery = createQuery(() => postingPlansQueryOptions(postingPlanQueryAPI, workspaceId));
	const accountsQuery = createQuery(() => workspaceAccountsQueryOptions(queryAPI, workspaceId));
	const accounts = $derived(accountsQuery.data ?? []);
	const plans = $derived(plansQuery.data?.plans ?? []);
	const timezoneLabel = $derived(
		getTimezoneLabel(plansQuery.data?.timezone || timezone, getLocaleTag())
	);

	let dialogOpen = $state(false);
	let editing = $state<PostingPlan | null>(null);
	let deleteOpen = $state(false);
	let deleting = $state<PostingPlan | null>(null);

	function openEditor(plan: PostingPlan | null) {
		editing = plan;
		dialogOpen = true;
	}

	function clock(hour: number, minute: number) {
		return formatWallClockTime(
			`${String(hour).padStart(2, '0')}:${String(minute).padStart(2, '0')}`
		);
	}

	function summary(rows: PlanRow[], fallback: string) {
		const result = summarizeRows(rows);
		if (result.kind === 'none') return fallback;
		if (result.kind === 'daily') {
			return m.posting_plan_daily({
				times: result.clocks.map(({ hour, minute }) => clock(hour, minute)).join(' · ')
			});
		}
		return m.posting_plan_weekly({ count: result.count });
	}

	function accountLabel(id: string) {
		const account = accounts.find((candidate) => candidate.id === id);
		return account ? destinationAccountLabel(account) : m.posting_plan_removed_account();
	}

	async function refresh() {
		await queryClient.invalidateQueries({ queryKey: postingPlanQueryKeys.all(workspaceId) });
		onChanged();
	}

	function saved(plan: PostingPlan) {
		showToast(m.posting_plan_saved({ name: postingPlanName(plan) }), 'success');
		void refresh();
	}

	async function confirmDelete(): Promise<DestructiveActionOutcome> {
		const plan = deleting;
		if (!plan) return { ok: false };
		try {
			const { error, response } = await client.DELETE('/posting-plans/{id}', {
				params: { path: { id: plan.id }, query: { workspace_id: workspaceId } }
			});
			if (error || !response.ok) throw error;
		} catch (cause) {
			return { ok: false, message: toUserMessage(cause, m.posting_plan_delete_failed()) };
		}
		await refresh();
		return { ok: true, successMessage: m.posting_plan_deleted({ name: plan.name }) };
	}
</script>

<section id="posting-plans" class="scroll-mt-24">
	<SectionHeader title={m.posting_plans_title()} description={m.posting_plans_intro()} class="mb-4">
		{#snippet actions()}
			<Button variant="outline" size="sm" onclick={() => openEditor(null)}>
				<ThemeIcon role="add" class="size-4" />
				{m.posting_plans_new()}
			</Button>
		{/snippet}
	</SectionHeader>

	{#if plansQuery.error && !plansQuery.data}
		<InlineNotice
			tone="error"
			message={toUserMessage(plansQuery.error, m.posting_plans_load_failed())}
		>
			{#snippet actions()}
				<Button variant="outline" size="sm" onclick={() => void plansQuery.refetch()}>
					{m.common_retry()}
				</Button>
			{/snippet}
		</InlineNotice>
	{:else if !plansQuery.data}
		<PageLoading layout="list" label={m.common_loading()} items={2} />
	{:else}
		<ul class="divide-y rounded-xl border" data-testid="posting-plans">
			{#each plans as plan (plan.id)}
				{@const rows = rowsFromTimes(plan.times ?? [])}
				<li class="flex flex-wrap items-start gap-3 p-4">
					<div class="min-w-0 flex-1">
						<p class="font-medium">{postingPlanName(plan)}</p>
						<p class="text-sm text-muted-foreground">
							{summary(
								rows.filter((row) => !row.accountId),
								plan.default ? m.posting_plan_default_no_times() : m.posting_plan_no_times_yet()
							)}
						</p>
						{#each ownTimeAccounts(rows) as accountId (accountId)}
							<p class="text-xs text-muted-foreground">
								<span class="text-foreground">{accountLabel(accountId)}</span>
								· {summary(
									rows.filter((row) => row.accountId === accountId),
									''
								)}
							</p>
						{/each}
					</div>
					<div class="flex shrink-0 items-center gap-1">
						<Button variant="outline" size="sm" onclick={() => openEditor(plan)}>
							{m.common_edit()}
						</Button>
						{#if !plan.default}
							<Button
								variant="ghost"
								size="icon-sm"
								aria-label={m.templates_delete_named({ name: plan.name })}
								onclick={() => {
									deleting = plan;
									deleteOpen = true;
								}}
							>
								<ThemeIcon role="delete" class="size-4" />
							</Button>
						{/if}
					</div>
				</li>
			{/each}
		</ul>
	{/if}
</section>

<PostingPlanDialog
	bind:open={dialogOpen}
	{workspaceId}
	plan={editing}
	suggestions={plansQuery.data?.suggestions ?? []}
	{accounts}
	{timezoneLabel}
	{weekStart}
	onSaved={saved}
/>

<DestructiveConfirmDialog
	bind:open={deleteOpen}
	title={m.theme_library_delete_title({ name: deleting?.name ?? '' })}
	description={m.posting_plan_delete_description()}
	onConfirm={confirmDelete}
/>
