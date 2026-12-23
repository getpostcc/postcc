<script lang="ts">
	// One draft per selected file, all for the same accounts. The titles and
	// the text are written afterwards, draft by draft.
	import { createQuery } from '@tanstack/svelte-query';
	import { mediaQueryKeys, workspaceAccountsQueryOptions } from '@openpost/query-catalog';
	import { Button } from '@openpost/ui/components/button';
	import * as Dialog from '@openpost/ui/components/dialog';
	import AccountPickerList from '#lib/components/account-picker/list.svelte';
	import AccountPickerRow from '#lib/components/account-picker/row.svelte';
	import AsyncActionButton from '#lib/components/async-action-button.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { client } from '#lib/api/client.ts';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import {
		createBatchDrafts,
		type BatchDraftFile,
		type BatchDraftOutcome
	} from '#lib/publications/batch-drafts.ts';
	import { queryAPI } from '#lib/query/api.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { lastChoicesQuery } from '#lib/query/last-choices.ts';
	import { auth } from '#lib/stores/auth.ts';
	import { ui } from '#lib/stores/ui.svelte.ts';
	import { formatSocialAccountName, getPlatformName } from '#lib/utils.ts';

	interface Props {
		open?: boolean;
		workspaceId: string;
		files: BatchDraftFile[];
		/** Called once at least one draft exists, so the page can leave selection. */
		onCreated?: () => void;
	}

	let { open = $bindable(false), workspaceId, files, onCreated }: Props = $props();

	const accountsQuery = createQuery(() => ({
		...workspaceAccountsQueryOptions(queryAPI, workspaceId),
		enabled: open && Boolean(workspaceId)
	}));
	const lastChoices = createQuery(() => lastChoicesQuery(workspaceId, open));
	const accounts = $derived((accountsQuery.data ?? []).filter((account) => account.is_active));

	let selected = $state<string[]>([]);
	let selectionReady = $state(false);
	let running = $state(false);
	let done = $state(0);
	let total = $state(0);
	let outcomes = $state.raw<BatchDraftOutcome<{ id: string }>[]>([]);
	// The files of this run and their keys. A retry sends a failed file under
	// the key it had, so an answer that was lost cannot leave two drafts.
	let runFiles = $state.raw<BatchDraftFile[]>([]);
	let keys = new Map<string, string>();

	const created = $derived(outcomes.filter((outcome) => outcome.status === 'created'));
	const failed = $derived(outcomes.filter((outcome) => outcome.status === 'failed'));
	const finished = $derived(outcomes.length > 0 && !running);

	const rememberKey = (id: string) => `postcc_batch_draft_accounts:${id}`;

	function remembered(id: string): string[] | undefined {
		try {
			const stored: unknown = JSON.parse(localStorage.getItem(rememberKey(id)) ?? 'null');
			if (Array.isArray(stored)) return stored.filter((item) => String(item) === item);
		} catch {
			// Storage is a convenience; the default below stands in.
		}
		return undefined;
	}

	function remember(id: string, accountIds: string[]) {
		try {
			localStorage.setItem(rememberKey(id), JSON.stringify(accountIds));
		} catch {
			// Nothing to do: the choice simply is not remembered.
		}
	}

	// Each opening starts over.
	$effect(() => {
		if (!open) return;
		selectionReady = false;
		outcomes = [];
		runFiles = [];
		keys = new Map();
		done = 0;
		total = 0;
	});

	// The accounts of last time; the first time, all of a short list.
	$effect(() => {
		if (!open || selectionReady || !accountsQuery.isSuccess) return;
		const ids = accounts.map((account) => account.id);
		const earlier = remembered(workspaceId);
		selected = earlier ? earlier.filter((id) => ids.includes(id)) : ids.length <= 3 ? ids : [];
		selectionReady = true;
	});

	function toggle(id: string) {
		selected = selected.includes(id) ? selected.filter((item) => item !== id) : [...selected, id];
	}

	function accountName(account: (typeof accounts)[number]) {
		return (
			formatSocialAccountName(account.account_username, account.platform, account.alias) ||
			getPlatformName(account.platform)
		);
	}

	async function run(batch: BatchDraftFile[]) {
		if (running || batch.length === 0 || !workspaceId) return;
		const identity = auth.captureIdentity();
		const workspace = workspaceId;
		const accountIds = [...selected];
		for (const file of batch) if (!keys.has(file.id)) keys.set(file.id, crypto.randomUUID());
		const kept = outcomes.filter((outcome) => outcome.status === 'created');
		running = true;
		done = 0;
		total = batch.length;
		try {
			const next = await createBatchDrafts({
				workspaceId: workspace,
				files: batch,
				accountIds,
				lastChoices: lastChoices.data ?? {},
				fallbackTitle: m.common_post(),
				keyFor: (file) => keys.get(file.id) ?? file.id,
				create: async (body, idempotencyKey) => {
					const { data, error } = await client.POST('/publications', {
						params: { header: { 'Idempotency-Key': idempotencyKey } },
						body
					});
					if (error || !data) throw new Error('create draft', { cause: error });
					return { id: data.id };
				},
				failureMessage: (cause) => toUserMessage(cause, m.media_batch_drafts_item_failed()),
				onProgress: (count) => (done = count),
				isCurrent: () => auth.isIdentityCurrent(identity) && workspaceId === workspace
			});
			if (!auth.isIdentityCurrent(identity) || workspaceId !== workspace) return;
			outcomes = [...kept, ...next];
			remember(workspace, accountIds);
			if (next.some((outcome) => outcome.status === 'created')) {
				ui.invalidatePublications(
					{ workspaceId: workspace, scopes: ['drafts', 'activity'] },
					{ immediate: true }
				);
				void queryClient.invalidateQueries({ queryKey: mediaQueryKeys.lists(workspace) });
				onCreated?.();
			}
		} finally {
			running = false;
		}
	}

	function start() {
		runFiles = files;
		return run(files);
	}

	function retry() {
		return run(failed.map((outcome) => outcome.file));
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content
		class="flex max-h-[calc(100dvh-2rem)] flex-col overflow-hidden sm:max-w-lg"
		data-testid="media-batch-drafts"
	>
		<Dialog.Header>
			<Dialog.Title>{m.media_batch_drafts_title()}</Dialog.Title>
			<Dialog.Description>
				{m.media_batch_drafts_description({
					count: finished || running ? runFiles.length : files.length
				})}
			</Dialog.Description>
		</Dialog.Header>

		{#if finished}
			<div class="min-h-0 flex-1 space-y-3 overflow-y-auto pe-1" role="status">
				{#if failed.length === 0}
					<InlineNotice
						tone="success"
						message={m.media_batch_drafts_done({ count: created.length })}
					/>
				{:else}
					<InlineNotice
						tone="warning"
						message={m.media_batch_drafts_partial({
							created: created.length,
							failed: failed.length
						})}
					/>
					<ul class="space-y-1 text-sm">
						{#each failed as outcome (outcome.file.id)}
							<li class="rounded-md border px-3 py-2">
								<span class="block font-medium break-all">{outcome.file.name}</span>
								{#if outcome.status === 'failed'}
									<span class="block text-muted-foreground">{outcome.message}</span>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
			</div>
			<Dialog.Footer>
				{#if failed.length > 0}
					<AsyncActionButton
						variant="outline"
						label={m.media_batch_drafts_retry()}
						onclick={retry}
					/>
				{:else}
					<Button type="button" variant="outline" onclick={() => (open = false)}>
						{m.common_close()}
					</Button>
				{/if}
				{#if created.length > 0}
					<Button href={resolveAppPath('/publications?tab=drafts')}>
						{m.media_batch_drafts_open()}
					</Button>
				{/if}
			</Dialog.Footer>
		{:else}
			<div class="min-h-0 flex-1 space-y-3 overflow-y-auto pe-1">
				{#if accountsQuery.isError}
					<InlineNotice tone="error" message={m.media_batch_drafts_accounts_failed()}>
						{#snippet actions()}
							<Button variant="outline" size="sm" onclick={() => void accountsQuery.refetch()}>
								{m.common_retry()}
							</Button>
						{/snippet}
					</InlineNotice>
				{:else if !accountsQuery.isSuccess}
					<p class="text-sm text-muted-foreground" role="status">{m.common_loading()}</p>
				{:else if accounts.length === 0}
					<p class="text-sm text-muted-foreground">{m.media_batch_drafts_no_accounts()}</p>
				{:else}
					<fieldset class="min-w-0 space-y-2" disabled={running}>
						<legend class="text-sm font-medium">{m.common_accounts()}</legend>
						<AccountPickerList
							{accounts}
							searchText={(account) =>
								`${accountName(account)} ${account.account_username} ${getPlatformName(account.platform)}`}
						>
							{#snippet children(account)}
								<AccountPickerRow
									name={accountName(account)}
									platform={account.platform}
									avatarUrl={account.account_avatar_url}
									selected={selected.includes(account.id)}
									disabled={running}
									onToggle={() => toggle(account.id)}
									class="rounded-md border px-3 py-2"
								/>
							{/snippet}
						</AccountPickerList>
						<p class="text-xs leading-5 text-muted-foreground">
							{selected.length === 0
								? m.media_batch_drafts_none_selected()
								: m.media_batch_drafts_last_choices()}
						</p>
					</fieldset>
				{/if}
			</div>
			<Dialog.Footer>
				<Button type="button" variant="outline" disabled={running} onclick={() => (open = false)}>
					{m.common_cancel()}
				</Button>
				<AsyncActionButton
					label={m.media_batch_drafts_confirm({ count: files.length })}
					pendingLabel={m.media_batch_drafts_running({ done, total })}
					icon="compose"
					disabled={files.length === 0 || !accountsQuery.isSuccess}
					onclick={start}
					data-testid="media-batch-drafts-confirm"
				/>
			</Dialog.Footer>
		{/if}
	</Dialog.Content>
</Dialog.Root>
