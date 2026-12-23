<!--
	The Library's collections, shown as groups beside the media: All media,
	then each collection. Choosing one filters the Library to it. People who can
	edit create, rename and delete collections here; deleting keeps the media.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { Button } from '@openpost/ui/components/button';
	import * as DropdownMenu from '@openpost/ui/components/dropdown-menu';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import CollectionEditorDialog from '#lib/collections/collection-editor-dialog.svelte';
	import DestructiveConfirmDialog from '#lib/components/destructive-confirm-dialog.svelte';
	import type { DestructiveActionOutcome } from '#lib/destructive-action-outcome.ts';
	import { toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import {
		collectionListQuery,
		DEFAULT_COLLECTION_COLOR,
		deleteCollection,
		type Collection
	} from '#lib/query/collections.ts';
	import { cn } from '#lib/utils.ts';

	let {
		workspaceId,
		selectedID,
		canEdit,
		onSelect
	}: {
		workspaceId: string;
		selectedID: string;
		canEdit: boolean;
		onSelect: (collectionID: string) => void;
	} = $props();

	const list = createQuery(() => collectionListQuery(workspaceId));
	const collections = $derived(list.data?.collections ?? []);

	let editorOpen = $state(false);
	let editing = $state.raw<Collection>();
	let deleting = $state.raw<Collection>();
	let deleteOpen = $state(false);

	// A deleted or unknown collection falls back to All media.
	$effect(() => {
		if (selectedID && list.data && !collections.some((item) => item.id === selectedID)) {
			onSelect('');
		}
	});

	function openEditor(item?: Collection) {
		editing = item;
		editorOpen = true;
	}

	function requestDelete(item: Collection) {
		deleting = item;
		deleteOpen = true;
	}

	async function remove(): Promise<DestructiveActionOutcome> {
		const target = deleting;
		if (!target) return { ok: false };
		try {
			await deleteCollection(workspaceId, target.id);
			if (selectedID === target.id) onSelect('');
			return { ok: true };
		} catch (error) {
			return { ok: false, message: toUserMessage(error, m.collections_change_failed()) };
		}
	}

	function itemClass(active: boolean) {
		return cn(
			'flex min-h-11 w-full items-center gap-2.5 rounded-lg px-3 py-2 text-start text-sm transition-colors',
			active
				? 'bg-navigation-active font-medium text-navigation-active-foreground'
				: 'hover:bg-navigation-hover'
		);
	}
</script>

<nav aria-label={m.collections_title()} data-testid="media-groups">
	<ul
		class="no-scrollbar flex gap-1.5 overflow-x-auto pb-1 lg:flex-col lg:gap-0.5 lg:overflow-visible lg:pb-0"
	>
		<li class="shrink-0 lg:shrink">
			<button
				type="button"
				class={itemClass(!selectedID)}
				aria-current={!selectedID ? 'true' : undefined}
				onclick={() => onSelect('')}
			>
				<ThemeIcon role="image" class="size-4 shrink-0" />
				<span class="min-w-0 flex-1 truncate">{m.common_all_media()}</span>
			</button>
		</li>
		{#each collections as item (item.id)}
			{@const active = item.id === selectedID}
			<li class="flex shrink-0 items-center lg:shrink">
				<button
					type="button"
					class={itemClass(active)}
					aria-current={active ? 'true' : undefined}
					onclick={() => onSelect(item.id)}
				>
					<span
						class="size-3 shrink-0 rounded-full border"
						style:background-color={item.color || DEFAULT_COLLECTION_COLOR}
						aria-hidden="true"
					></span>
					<span class="min-w-0 flex-1 truncate"><bdi>{item.name}</bdi></span>
					<span class="text-xs text-muted-foreground tabular-nums">{item.media_count}</span>
				</button>
				{#if canEdit && active}
					<DropdownMenu.Root>
						<DropdownMenu.Trigger>
							{#snippet child({ props })}
								<Button
									{...props}
									variant="ghost"
									size="icon-sm"
									class="ms-0.5 min-h-11 min-w-11 shrink-0 lg:min-h-9 lg:min-w-9"
									aria-label={m.common_actions_for({ name: item.name })}
								>
									<ThemeIcon role="more-horizontal" class="size-4" />
								</Button>
							{/snippet}
						</DropdownMenu.Trigger>
						<DropdownMenu.Content align="end" class="w-48">
							<DropdownMenu.Item onSelect={() => openEditor(item)}>
								<ThemeIcon role="edit" class="size-4" />
								{m.common_edit()}
							</DropdownMenu.Item>
							<DropdownMenu.Item variant="destructive" onSelect={() => requestDelete(item)}>
								<ThemeIcon role="delete" class="size-4" />
								{m.common_delete()}
							</DropdownMenu.Item>
						</DropdownMenu.Content>
					</DropdownMenu.Root>
				{/if}
			</li>
		{/each}
		{#if canEdit}
			<li class="shrink-0 lg:mt-1 lg:shrink">
				<button
					type="button"
					class={cn(itemClass(false), 'text-muted-foreground hover:text-foreground')}
					onclick={() => openEditor()}
				>
					<ThemeIcon role="add" class="size-4 shrink-0" />
					<span class="truncate">{m.collections_new()}</span>
				</button>
			</li>
		{/if}
	</ul>
	{#if list.isError}
		<p class="mt-2 text-xs text-destructive" role="alert">
			{toUserMessage(list.error, m.collections_load_failed())}
		</p>
	{/if}
</nav>

<CollectionEditorDialog
	bind:open={editorOpen}
	{workspaceId}
	collection={editing}
	onSaved={(saved) => onSelect(saved.id)}
/>

<DestructiveConfirmDialog
	bind:open={deleteOpen}
	title={m.collections_delete_title()}
	description={m.collections_delete_description()}
	onConfirm={remove}
/>
