<!--
	The Workspace's quick replies: the list to change or delete, and the form
	that adds one. Opened with text, it goes straight to saving that text.
-->
<script lang="ts">
	import { untrack } from 'svelte';
	import { createQuery } from '@tanstack/svelte-query';
	import type { SavedReply } from '@openpost/query-catalog';
	import * as Dialog from '@openpost/ui/components/dialog';
	import { Button } from '@openpost/ui/components/button';
	import { Input } from '@openpost/ui/components/input';
	import { Label } from '@openpost/ui/components/label';
	import { Textarea } from '@openpost/ui/components/textarea';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { queryClient } from '#lib/query/client.ts';
	import { deleteSavedReply, savedRepliesQuery, saveSavedReply } from '#lib/query/saved-replies.ts';
	import { toUserMessage } from '#lib/errors.ts';
	import { showToast } from '#lib/toast.ts';
	import { m } from '#lib/paraglide/messages.js';

	const titleLimit = 60;
	const bodyLimit = 2000;

	let {
		workspaceId,
		startWith = '',
		onClose
	}: {
		workspaceId: string;
		/** Text to save as a new quick reply. Empty opens the list. */
		startWith?: string;
		onClose: () => void;
	} = $props();

	const fieldId = $props.id();
	const repliesQuery = createQuery(
		() => savedRepliesQuery(workspaceId),
		() => queryClient
	);
	const replies = $derived(repliesQuery.data ?? []);

	// Saving the reply being written returns to it; the list stays open after its own edits.
	const savingWritten = untrack(() => startWith.trim() !== '');
	let editing = $state<{ id?: string; title: string; body: string } | null>(
		untrack(() => (savingWritten ? { title: '', body: startWith.trim() } : null))
	);
	let confirmDeleteId = $state('');
	let busy = $state(false);
	let error = $state('');

	// The server counts characters, so one emoji or one Chinese character is one.
	const bodyLength = $derived(editing ? [...editing.body.trim()].length : 0);
	const canSave = $derived(
		Boolean(editing?.title.trim()) && bodyLength > 0 && bodyLength <= bodyLimit
	);

	function edit(reply?: SavedReply) {
		editing = { id: reply?.id, title: reply?.title ?? '', body: reply?.body ?? '' };
		confirmDeleteId = '';
		error = '';
	}

	function leaveForm() {
		if (savingWritten) onClose();
		else editing = null;
		error = '';
	}

	async function save() {
		if (!editing || !canSave || busy) return;
		busy = true;
		error = '';
		try {
			await saveSavedReply(workspaceId, {
				id: editing.id,
				title: editing.title.trim(),
				body: editing.body.trim()
			});
			if (savingWritten) showToast(m.quick_replies_saved(), 'success');
			leaveForm();
		} catch (cause) {
			error = toUserMessage(cause, m.quick_replies_save_failed());
		} finally {
			busy = false;
		}
	}

	async function remove(reply: SavedReply) {
		if (busy) return;
		busy = true;
		error = '';
		try {
			await deleteSavedReply(workspaceId, reply.id);
			confirmDeleteId = '';
		} catch (cause) {
			error = toUserMessage(cause, m.quick_replies_delete_failed());
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root
	open
	onOpenChange={(open) => {
		if (!open) onClose();
	}}
>
	<Dialog.Content class="flex max-h-[85dvh] max-w-lg flex-col" data-testid="quick-replies-dialog">
		<Dialog.Header>
			<Dialog.Title>
				{editing
					? editing.id
						? m.quick_replies_edit_title()
						: m.quick_replies_new()
					: m.quick_replies_title()}
			</Dialog.Title>
			<Dialog.Description>{m.quick_replies_description()}</Dialog.Description>
		</Dialog.Header>

		{#if editing}
			<form
				class="flex min-h-0 flex-col gap-4"
				onsubmit={(event) => {
					event.preventDefault();
					void save();
				}}
			>
				<div class="min-h-0 space-y-4 overflow-y-auto p-px pe-1">
					<div class="space-y-2">
						<Label for="{fieldId}-title">{m.media_sort_name()}</Label>
						<Input
							id="{fieldId}-title"
							bind:value={editing.title}
							maxlength={titleLimit}
							autocomplete="off"
							disabled={busy}
							aria-describedby="{fieldId}-title-hint"
							autofocus
						/>
						<p id="{fieldId}-title-hint" class="text-xs text-muted-foreground">
							{m.quick_replies_name_hint()}
						</p>
					</div>
					<div class="space-y-2">
						<div class="flex items-baseline justify-between gap-2">
							<Label for="{fieldId}-body">{m.quick_replies_text()}</Label>
							<span
								class={[
									'text-xs tabular-nums',
									bodyLength > bodyLimit ? 'text-destructive' : 'text-muted-foreground'
								]}>{bodyLength}/{bodyLimit}</span
							>
						</div>
						<Textarea
							id="{fieldId}-body"
							bind:value={editing.body}
							rows={5}
							disabled={busy}
							aria-invalid={bodyLength > bodyLimit || undefined}
						/>
					</div>
					{#if error}<InlineNotice tone="error" message={error} />{/if}
				</div>
				<Dialog.Footer class="shrink-0">
					<Button type="button" variant="outline" disabled={busy} onclick={leaveForm}>
						{m.common_cancel()}
					</Button>
					<Button type="submit" disabled={busy || !canSave}>{m.common_save()}</Button>
				</Dialog.Footer>
			</form>
		{:else}
			<div class="min-h-0 space-y-3 overflow-y-auto p-px pe-1">
				{#if repliesQuery.isPending}
					<p class="text-sm text-muted-foreground" role="status">{m.common_loading()}</p>
				{:else if repliesQuery.isError && replies.length === 0}
					<InlineNotice tone="error" message={m.quick_replies_load_failed()} />
				{:else if replies.length === 0}
					<p class="text-sm text-muted-foreground">{m.quick_replies_empty()}</p>
				{:else}
					<ul class="divide-y rounded-md border" data-testid="quick-replies-list">
						{#each replies as reply (reply.id)}
							<li class="flex items-start gap-2 p-3">
								{#if confirmDeleteId === reply.id}
									<p class="min-w-0 flex-1 self-center text-sm font-medium break-words">
										{m.quick_replies_delete_confirm({ name: reply.title })}
									</p>
									<Button
										variant="ghost"
										size="sm"
										disabled={busy}
										onclick={() => (confirmDeleteId = '')}>{m.common_cancel()}</Button
									>
									<Button
										variant="destructive"
										size="sm"
										disabled={busy}
										onclick={() => void remove(reply)}>{m.common_delete()}</Button
									>
								{:else}
									<div class="min-w-0 flex-1">
										<p class="text-sm font-medium break-words">{reply.title}</p>
										<p class="line-clamp-2 text-sm break-words text-muted-foreground">
											{reply.body}
										</p>
									</div>
									<Button
										variant="ghost"
										size="icon-sm"
										class="[@media(pointer:coarse)]:size-11"
										disabled={busy}
										aria-label={m.image_editor_image_edit_title({ name: reply.title })}
										title={m.common_edit()}
										onclick={() => edit(reply)}
									>
										<ThemeIcon role="edit" class="size-4" />
									</Button>
									<Button
										variant="ghost"
										size="icon-sm"
										class="[@media(pointer:coarse)]:size-11"
										disabled={busy}
										aria-label={m.templates_delete_named({ name: reply.title })}
										title={m.common_delete()}
										onclick={() => {
											confirmDeleteId = reply.id;
											error = '';
										}}
									>
										<ThemeIcon role="delete" class="size-4" />
									</Button>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
				{#if error}<InlineNotice tone="error" message={error} />{/if}
			</div>
			<Dialog.Footer class="shrink-0">
				<Button variant="outline" onclick={onClose}>{m.common_done()}</Button>
				<Button disabled={busy || repliesQuery.isPending} onclick={() => edit()}>
					<ThemeIcon role="add" class="size-4" />{m.quick_replies_new()}
				</Button>
			</Dialog.Footer>
		{/if}
	</Dialog.Content>
</Dialog.Root>
