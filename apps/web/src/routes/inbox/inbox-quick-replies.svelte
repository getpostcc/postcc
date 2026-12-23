<!--
	Quick replies beside a reply box: pick a saved answer to put its text in,
	save the reply being written, or open the list to change it.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import * as DropdownMenu from '@openpost/ui/components/dropdown-menu';
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { queryClient } from '#lib/query/client.ts';
	import { savedRepliesQuery } from '#lib/query/saved-replies.ts';
	import { m } from '#lib/paraglide/messages.js';
	import InboxQuickRepliesDialog from './inbox-quick-replies-dialog.svelte';

	let {
		workspaceId,
		value = $bindable(),
		disabled = false
	}: {
		workspaceId: string;
		/** The reply being written. A chosen quick reply is put into it. */
		value: string;
		disabled?: boolean;
	} = $props();

	// A quick reply fills an empty box and follows on a new line what is already written.
	function insert(text: string) {
		const written = value.trimEnd();
		value = written ? `${written}\n${text}` : text;
	}

	const repliesQuery = createQuery(
		() => savedRepliesQuery(workspaceId),
		() => queryClient
	);
	const replies = $derived(repliesQuery.data ?? []);

	// Null while closed; the text to save, or '' for the list.
	let dialogStart = $state<string | null>(null);
</script>

<DropdownMenu.Root>
	<DropdownMenu.Trigger>
		{#snippet child({ props })}
			<Button {...props} variant="ghost" size="sm" {disabled} data-testid="quick-replies-trigger">
				{m.quick_replies_title()}<ThemeIcon role="chevron-down" class="size-3.5" />
			</Button>
		{/snippet}
	</DropdownMenu.Trigger>
	<DropdownMenu.Content align="end" class="max-h-80 w-72 overflow-y-auto">
		{#if repliesQuery.isPending}
			<p class="px-2 py-1.5 text-sm text-muted-foreground" role="status">{m.common_loading()}</p>
		{:else if repliesQuery.isError && replies.length === 0}
			<p class="px-2 py-1.5 text-sm text-destructive" role="alert">
				{m.quick_replies_load_failed()}
			</p>
		{:else if replies.length === 0}
			<p class="px-2 py-1.5 text-sm text-muted-foreground">{m.quick_replies_empty()}</p>
		{:else}
			<DropdownMenu.Group aria-label={m.quick_replies_title()}>
				{#each replies as reply (reply.id)}
					<DropdownMenu.Item
						class="min-h-11"
						data-testid="quick-reply-option"
						onSelect={() => insert(reply.body)}
					>
						<span class="grid min-w-0">
							<span class="truncate font-medium">{reply.title}</span>
							<span class="truncate text-xs text-muted-foreground">{reply.body}</span>
						</span>
					</DropdownMenu.Item>
				{/each}
			</DropdownMenu.Group>
		{/if}
		<DropdownMenu.Separator />
		<DropdownMenu.Item
			class="min-h-11"
			disabled={!value.trim()}
			reason={m.quick_replies_save_written_reason()}
			onSelect={() => (dialogStart = value)}
		>
			{m.quick_replies_save_written()}
		</DropdownMenu.Item>
		<DropdownMenu.Item class="min-h-11" onSelect={() => (dialogStart = '')}>
			{m.quick_replies_manage()}
		</DropdownMenu.Item>
	</DropdownMenu.Content>
</DropdownMenu.Root>

{#if dialogStart !== null}
	<InboxQuickRepliesDialog
		{workspaceId}
		startWith={dialogStart}
		onClose={() => (dialogStart = null)}
	/>
{/if}
