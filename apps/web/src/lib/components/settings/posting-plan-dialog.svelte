<script lang="ts">
	import * as Dialog from '@openpost/ui/components/dialog';
	import * as Select from '@openpost/ui/components/select';
	import { Button } from '@openpost/ui/components/button';
	import { Input } from '@openpost/ui/components/input';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import type { PostingPlan, PostingPlans } from '@openpost/query-catalog';
	import AsyncActionButton from '#lib/components/async-action-button.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { client, type SocialAccount } from '#lib/api/client.ts';
	import { destinationAccountLabel } from '#lib/components/account-presentation.ts';
	import { toUserMessage } from '#lib/errors.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { formatWallClockTime } from '#lib/relative-time.ts';
	import {
		addRow,
		EVERY_DAY,
		ownTimeAccounts,
		replaceScope,
		rowsFromTimes,
		timesFromRows,
		toggleRowDay,
		type PlanRow
	} from '#lib/posting-plan-rows.ts';

	interface Props {
		open?: boolean;
		workspaceId: string;
		/** The plan being edited, or null for a new one. */
		plan: PostingPlan | null;
		suggestions: PostingPlans['suggestions'];
		accounts: SocialAccount[];
		timezoneLabel: string;
		weekStart: number;
		onSaved: (plan: PostingPlan) => void;
	}

	let {
		open = $bindable(false),
		workspaceId,
		plan,
		suggestions,
		accounts,
		timezoneLabel,
		weekStart,
		onSaved
	}: Props = $props();

	let name = $state('');
	let rows = $state<PlanRow[]>([]);
	// '' edits the times every account uses; an account ID edits that account's own times.
	let scope = $state('');
	// Accounts picked for their own times that have no time yet.
	let addedScopes = $state<string[]>([]);
	let newTime = $state('09:00');
	let postsPerDay = $state(3);
	let failure = $state('');
	let nameError = $state('');

	// The dialog starts from the stored plan each time it opens.
	let openedFor = $state<string | null>(null);
	$effect(() => {
		const key = open ? (plan?.id ?? 'new') : null;
		if (key === openedFor) return;
		openedFor = key;
		if (!open) return;
		name = plan?.default ? '' : (plan?.name ?? '');
		rows = rowsFromTimes(plan?.times ?? []);
		scope = '';
		addedScopes = [];
		newTime = '09:00';
		failure = '';
		nameError = '';
	});

	const dayOrder = $derived(weekStart === 0 ? [...EVERY_DAY] : [1, 2, 3, 4, 5, 6, 0]);
	const shortDay = $derived(
		new Intl.DateTimeFormat(getLocaleTag(), { weekday: 'short', timeZone: 'UTC' })
	);
	const longDay = $derived(
		new Intl.DateTimeFormat(getLocaleTag(), { weekday: 'long', timeZone: 'UTC' })
	);
	function weekday(day: number, format: 'short' | 'long' = 'short') {
		return (format === 'long' ? longDay : shortDay).format(new Date(Date.UTC(2026, 6, 5 + day)));
	}
	function clock(hour: number, minute: number) {
		return formatWallClockTime(
			`${String(hour).padStart(2, '0')}:${String(minute).padStart(2, '0')}`
		);
	}

	const accountById = $derived(new Map(accounts.map((account) => [account.id, account])));
	function accountLabel(id: string) {
		const account = accountById.get(id);
		return account ? destinationAccountLabel(account) : m.posting_plan_removed_account();
	}
	const scopes = $derived([...new Set([...ownTimeAccounts(rows), ...addedScopes])]);
	const addableAccounts = $derived(accounts.filter((account) => !scopes.includes(account.id)));
	const scopeRows = $derived(rows.filter((row) => row.accountId === scope));

	function chooseAccountScope(accountId: string) {
		if (!accountId) return;
		addedScopes = [...addedScopes, accountId];
		scope = accountId;
	}

	function dropAccountScope() {
		const accountId = scope;
		rows = rows.filter((row) => row.accountId !== accountId);
		addedScopes = addedScopes.filter((id) => id !== accountId);
		scope = '';
	}

	function addTime() {
		const match = /^(\d{1,2}):(\d{2})$/.exec(newTime.trim());
		if (!match) return;
		rows = addRow(rows, scope, Number(match[1]), Number(match[2]), EVERY_DAY);
	}

	function fillSuggested() {
		const suggestion = suggestions?.find((entry) => entry.posts_per_day === postsPerDay);
		if (suggestion) rows = replaceScope(rows, scope, suggestion.times ?? []);
	}

	async function save() {
		failure = '';
		nameError = '';
		const trimmed = name.trim();
		if (!plan?.default && !trimmed) {
			nameError = m.posting_plan_name_required();
			return;
		}
		const body = {
			workspace_id: workspaceId,
			times: timesFromRows(rows),
			name: plan?.default ? undefined : trimmed
		};
		try {
			const result = plan
				? await client.PATCH('/posting-plans/{id}', { params: { path: { id: plan.id } }, body })
				: await client.POST('/posting-plans', { body });
			if (result.error || !result.data) throw result.error;
			onSaved(result.data);
			open = false;
		} catch (cause) {
			failure = toUserMessage(cause, m.posting_plan_save_failed());
		}
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content class="flex max-h-[calc(100dvh-2rem)] flex-col overflow-hidden sm:max-w-2xl">
		<Dialog.Header>
			<Dialog.Title>
				{plan
					? m.image_editor_image_edit_title({
							name: plan.default ? m.posting_plan_default_name() : plan.name
						})
					: m.posting_plan_new_title()}
			</Dialog.Title>
			<Dialog.Description>
				{m.posting_plan_timezone({ timezone: timezoneLabel })}
			</Dialog.Description>
		</Dialog.Header>

		<div class="-mx-6 min-h-0 flex-1 space-y-6 overflow-y-auto px-6 pb-1">
			{#if !plan?.default}
				<div class="grid gap-2">
					<label class="text-sm font-medium" for="posting-plan-name">{m.media_sort_name()}</label>
					<Input
						id="posting-plan-name"
						bind:value={name}
						maxlength={80}
						placeholder={m.posting_plan_name_placeholder()}
						aria-invalid={nameError ? true : undefined}
					/>
					{#if nameError}
						<p class="text-xs text-destructive" role="status">{nameError}</p>
					{/if}
				</div>
			{/if}

			<div class="space-y-3">
				<div
					class="flex flex-wrap items-center gap-2"
					role="group"
					aria-label={m.posting_plan_whose_times()}
				>
					{#each ['', ...scopes] as id (id)}
						<Button
							type="button"
							size="sm"
							variant="outline"
							class={scope === id
								? 'border-primary bg-primary/10 font-medium text-foreground'
								: undefined}
							aria-pressed={scope === id}
							onclick={() => (scope = id)}
						>
							{id ? accountLabel(id) : m.common_all_accounts()}
						</Button>
					{/each}
					{#if addableAccounts.length > 0}
						<Select.Root type="single" value="" onValueChange={chooseAccountScope}>
							<Select.Trigger
								class="h-9 w-auto gap-1.5 text-sm"
								aria-label={m.posting_plan_add_account()}
							>
								<ThemeIcon role="add" class="size-4" />
								{m.posting_plan_add_account()}
							</Select.Trigger>
							<Select.Content>
								{#each addableAccounts as account (account.id)}
									<Select.Item value={account.id}>{destinationAccountLabel(account)}</Select.Item>
								{/each}
							</Select.Content>
						</Select.Root>
					{/if}
				</div>
				<p class="text-xs text-muted-foreground">
					{scope
						? m.posting_plan_account_scope_hint({ account: accountLabel(scope) })
						: scopes.length > 0
							? m.posting_plan_all_scope_hint_others()
							: m.posting_plan_all_scope_hint()}
				</p>
			</div>

			<div class="flex flex-wrap items-end gap-3 rounded-xl border bg-muted/30 p-3">
				<div class="grid gap-1.5">
					<span id="posting-plan-per-day" class="text-sm font-medium"
						>{m.posting_plan_posts_per_day()}</span
					>
					<Select.Root
						type="single"
						value={String(postsPerDay)}
						onValueChange={(value) => (postsPerDay = Number(value))}
					>
						<Select.Trigger class="w-24" aria-labelledby="posting-plan-per-day"
							>{postsPerDay}</Select.Trigger
						>
						<Select.Content class="max-h-60 overflow-y-auto">
							{#each suggestions ?? [] as suggestion (suggestion.posts_per_day)}
								<Select.Item value={String(suggestion.posts_per_day)}
									>{suggestion.posts_per_day}</Select.Item
								>
							{/each}
						</Select.Content>
					</Select.Root>
				</div>
				<Button type="button" variant="outline" onclick={fillSuggested}>
					{m.posting_plan_fill()}
				</Button>
				<p class="basis-full text-xs text-muted-foreground">{m.posting_plan_fill_hint()}</p>
			</div>

			<div class="space-y-2">
				{#if scopeRows.length === 0}
					<p class="rounded-xl border border-dashed p-4 text-sm text-muted-foreground">
						{scope ? m.posting_plan_account_no_times() : m.posting_plan_no_times_yet()}
					</p>
				{:else}
					<ul class="divide-y rounded-xl border" aria-label={m.posting_plan_times()}>
						{#each scopeRows as row (row.key)}
							<li class="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2">
								<span class="w-16 shrink-0 font-medium tabular-nums"
									>{clock(row.hour, row.minute)}</span
								>
								<div
									class="order-last flex basis-full gap-1 sm:order-none sm:basis-auto"
									role="group"
									aria-label={clock(row.hour, row.minute)}
								>
									{#each dayOrder as day (day)}
										<button
											type="button"
											class={[
												'flex size-9 items-center justify-center rounded-md border text-xs focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none [@media(pointer:coarse)]:size-11',
												row.days.includes(day)
													? 'border-transparent bg-primary/15 font-medium text-foreground'
													: 'text-muted-foreground hover:bg-muted'
											]}
											aria-pressed={row.days.includes(day)}
											aria-label={m.settings_toggle_schedule_cell({
												day: weekday(day, 'long'),
												time: clock(row.hour, row.minute)
											})}
											onclick={() => (rows = toggleRowDay(rows, row.key, day))}
										>
											{weekday(day)}
										</button>
									{/each}
								</div>
								<Button
									type="button"
									variant="ghost"
									size="icon-sm"
									class="ms-auto"
									aria-label={m.settings_remove_time_row({ time: clock(row.hour, row.minute) })}
									onclick={() => (rows = rows.filter((candidate) => candidate.key !== row.key))}
								>
									<ThemeIcon role="delete" class="size-4" />
								</Button>
							</li>
						{/each}
					</ul>
				{/if}
				<div class="flex flex-wrap items-center gap-2">
					<Input
						type="time"
						step="900"
						class="w-36"
						bind:value={newTime}
						aria-label={m.settings_add_time_row()}
					/>
					<Button type="button" variant="outline" onclick={addTime}>
						<ThemeIcon role="add" class="size-4" />
						{m.settings_add_time()}
					</Button>
					{#if scope}
						<Button type="button" variant="ghost" class="ms-auto" onclick={dropAccountScope}>
							{m.posting_plan_use_shared_times()}
						</Button>
					{/if}
				</div>
			</div>

			{#if failure}
				<InlineNotice tone="error" message={failure} />
			{/if}
		</div>

		<Dialog.Footer>
			<Button type="button" variant="outline" onclick={() => (open = false)}>
				{m.common_cancel()}
			</Button>
			<AsyncActionButton label={m.common_save()} onclick={save} />
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
