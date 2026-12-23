<!--
	Collections group a Workspace's media and posts under one name, such as a
	product, a client or a campaign. This page lists them and shows what one holds.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { Button } from '@openpost/ui/components/button';
	import { Checkbox } from '@openpost/ui/components/checkbox';
	import * as Dialog from '@openpost/ui/components/dialog';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { appBranding } from '#lib/app-branding.svelte.ts';
	import CollectionEditorDialog from '#lib/collections/collection-editor-dialog.svelte';
	import { resolveAppPath } from '#lib/app-path.ts';
	import DestructiveConfirmDialog from '#lib/components/destructive-confirm-dialog.svelte';
	import EmptyState from '#lib/components/empty-state.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import ListSearch from '#lib/components/list-search.svelte';
	import MediaThumbnail from '#lib/components/media-thumbnail.svelte';
	import PageContainer from '#lib/components/page-container.svelte';
	import type { DestructiveActionOutcome } from '#lib/destructive-action-outcome.ts';
	import { toUserMessage } from '#lib/errors.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { publicationStatusLabel, publicationStatusTextClass } from '#lib/publication-status.ts';
	import {
		changeCollectionItems,
		collectionListQuery,
		collectionMediaQuery,
		collectionPostsQuery,
		DEFAULT_COLLECTION_COLOR,
		deleteCollection,
		mediaChoicesQuery,
		postChoicesQuery,
		type Collection,
		type CollectionMedia,
		type CollectionPost
	} from '#lib/query/collections.ts';
	import { showToast } from '#lib/toast.ts';

	let { workspaceId }: { workspaceId: string } = $props();

	let selectedId = $state(new URL(location.href).searchParams.get('collection') ?? '');
	let editorOpen = $state(false);
	let editing = $state.raw<Collection>();
	let deleteOpen = $state(false);
	let busy = $state(false);
	let picker = $state<'media' | 'posts' | ''>('');
	let pickerSearch = $state('');
	let picked = $state<string[]>([]);

	const list = createQuery(() => collectionListQuery(workspaceId));
	const collections = $derived(list.data?.collections ?? []);
	const canEdit = $derived(list.data?.canEdit ?? false);
	const selected = $derived(collections.find((item) => item.id === selectedId) ?? collections[0]);
	const media = createQuery(() => collectionMediaQuery(workspaceId, selected?.id ?? ''));
	const posts = createQuery(() => collectionPostsQuery(workspaceId, selected?.id ?? ''));
	const mediaChoices = createQuery(() =>
		mediaChoicesQuery(workspaceId, pickerSearch.trim(), picker === 'media')
	);
	const postChoices = createQuery(() =>
		postChoicesQuery(workspaceId, pickerSearch.trim(), picker === 'posts')
	);
	const selectedMediaIds = $derived(new Set((media.data ?? []).map((item) => item.id)));
	const selectedPostIds = $derived(new Set((posts.data ?? []).map((item) => item.id)));
	const pickerItems = $derived.by(() => {
		if (picker === 'media')
			return (mediaChoices.data ?? [])
				.filter((item) => !selectedMediaIds.has(item.id))
				.map((item) => ({ id: item.id, label: item.original_filename, media: item }));
		if (picker === 'posts')
			return (postChoices.data ?? [])
				.filter((item) => !selectedPostIds.has(item.id))
				.map((item) => ({ id: item.id, label: postTitle(item), media: undefined }));
		return [];
	});
	const pickerLoading = $derived(
		picker === 'media' ? mediaChoices.isPending : picker === 'posts' && postChoices.isPending
	);

	function select(id: string) {
		selectedId = id;
		const url = new URL(location.href);
		url.searchParams.set('collection', id);
		history.replaceState(history.state, '', url);
	}

	function postTitle(post: CollectionPost): string {
		const text = (post.title || post.source_text || '').trim();
		return text ? text.split('\n')[0] : m.common_untitled_post();
	}

	function postTime(post: CollectionPost): string {
		const value = post.status === 'published' ? post.actual_run_at : post.scheduled_at;
		if (!value) return '';
		const date = new Date(value);
		if (Number.isNaN(date.getTime())) return '';
		return new Intl.DateTimeFormat(getLocaleTag(), {
			dateStyle: 'medium',
			timeStyle: 'short'
		}).format(date);
	}

	function platforms(post: CollectionPost): string {
		return [...new Set((post.renditions ?? []).map((rendition) => rendition.platform))].join(' · ');
	}

	function inherited(post: CollectionPost): boolean {
		return Boolean(selected && (post.inherited_collection_ids ?? []).includes(selected.id));
	}

	function direct(post: CollectionPost): boolean {
		// A post added directly can also belong through its media; only the direct
		// membership can be removed here.
		if (!selected) return false;
		const all = post.collection_ids ?? [];
		const viaMedia = post.inherited_collection_ids ?? [];
		return all.includes(selected.id) && !viaMedia.includes(selected.id);
	}

	function openEditor(item?: Collection) {
		editing = item;
		editorOpen = true;
	}

	async function remove(): Promise<DestructiveActionOutcome> {
		if (!selected) return { ok: false };
		try {
			await deleteCollection(workspaceId, selected.id);
			selectedId = '';
			return { ok: true };
		} catch (error) {
			return { ok: false, message: toUserMessage(error, m.collections_change_failed()) };
		}
	}

	async function change(change: Parameters<typeof changeCollectionItems>[2]) {
		if (!selected || busy) return;
		busy = true;
		try {
			await changeCollectionItems(workspaceId, selected.id, change);
		} catch (error) {
			showToast(toUserMessage(error, m.collections_change_failed()), 'error');
		} finally {
			busy = false;
		}
	}

	function openPicker(kind: 'media' | 'posts') {
		picked = [];
		pickerSearch = '';
		picker = kind;
	}

	function togglePicked(id: string, checked: boolean) {
		picked = checked ? [...picked, id] : picked.filter((item) => item !== id);
	}

	async function addPicked() {
		const ids = picked;
		const kind = picker;
		picker = '';
		if (ids.length === 0) return;
		await change(kind === 'media' ? { add_media_ids: ids } : { add_publication_ids: ids });
	}

	function composeHref(item: CollectionMedia): string {
		return resolveAppPath(
			`/?workspace_id=${encodeURIComponent(workspaceId)}&media_id=${encodeURIComponent(item.id)}`
		);
	}
</script>

<svelte:head>
	<title>{m.collections_title()} · {appBranding.profile.display_name}</title>
</svelte:head>

<PageContainer
	title={m.collections_title()}
	themeIconRole="folder"
	headerActionLayout="inline"
	loading={Boolean(workspaceId) && list.isPending}
	loadingItems={4}
>
	{#snippet actions()}
		{#if canEdit && collections.length > 0}
			<Button intent="primary" onclick={() => openEditor()}>
				<ThemeIcon role="add" class="size-4" />
				{m.collections_new()}
			</Button>
		{/if}
	{/snippet}

	{#if list.isError}
		<InlineNotice
			tone="error"
			class="mb-4"
			message={toUserMessage(list.error, m.collections_load_failed())}
		>
			{#snippet actions()}
				<Button size="sm" variant="outline" onclick={() => void list.refetch()}>
					{m.common_retry()}
				</Button>
			{/snippet}
		</InlineNotice>
	{:else if list.data && collections.length === 0}
		<EmptyState
			themeIconRole="folder"
			title={m.collections_empty_title()}
			description={m.collections_empty_description()}
			actionLabel={canEdit ? m.collections_new() : undefined}
			onAction={canEdit ? () => openEditor() : undefined}
		/>
	{:else if selected}
		<div class="grid gap-6 lg:grid-cols-[16rem_minmax(0,1fr)]">
			<nav aria-label={m.collections_title()}>
				<ul class="flex gap-2 overflow-x-auto pb-1 lg:flex-col lg:overflow-visible lg:pb-0">
					{#each collections as item (item.id)}
						<li class="shrink-0 lg:shrink">
							<button
								type="button"
								class={[
									'flex min-h-11 w-full items-center gap-3 rounded-lg border px-3 py-2 text-start text-sm transition-colors',
									item.id === selected.id
										? 'border-primary bg-accent font-medium text-accent-foreground'
										: 'bg-card hover:border-foreground/20'
								]}
								aria-current={item.id === selected.id ? 'true' : undefined}
								onclick={() => select(item.id)}
							>
								<span
									class="size-3 shrink-0 rounded-full border"
									style:background-color={item.color || DEFAULT_COLLECTION_COLOR}
									aria-hidden="true"
								></span>
								<span class="min-w-0 flex-1">
									<span class="block truncate"><bdi>{item.name}</bdi></span>
									<span class="block text-xs font-normal text-muted-foreground tabular-nums">
										{m.collections_counts({ media: item.media_count, posts: item.post_count })}
									</span>
								</span>
							</button>
						</li>
					{/each}
				</ul>
			</nav>

			<div class="min-w-0 space-y-8" data-testid="collection-detail">
				<header class="flex flex-wrap items-start justify-between gap-3">
					<div class="min-w-0">
						<h2 class="truncate text-lg font-semibold"><bdi>{selected.name}</bdi></h2>
						{#if selected.description}
							<p class="mt-1 text-sm text-muted-foreground">{selected.description}</p>
						{/if}
					</div>
					{#if canEdit}
						<div class="flex gap-2">
							<Button variant="outline" onclick={() => openEditor(selected)}>
								<ThemeIcon role="edit" class="size-4" />
								{m.common_edit()}
							</Button>
							<Button variant="outline" onclick={() => (deleteOpen = true)}>
								<ThemeIcon role="delete" class="size-4" />
								{m.common_delete()}
							</Button>
						</div>
					{/if}
				</header>

				<section aria-labelledby="collection-media-heading" class="space-y-3">
					<div class="flex items-center justify-between gap-3">
						<h3 id="collection-media-heading" class="text-sm font-semibold">
							{m.common_media()}
						</h3>
						{#if canEdit}
							<Button variant="outline" size="sm" onclick={() => openPicker('media')}>
								<ThemeIcon role="add" class="size-4" />
								{m.media_picker_add_media()}
							</Button>
						{/if}
					</div>
					{#if media.isError}
						<InlineNotice
							tone="error"
							message={toUserMessage(media.error, m.collections_load_failed())}
						/>
					{:else if media.data && media.data.length === 0}
						<p class="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">
							{m.collections_media_empty()}
						</p>
					{:else}
						<ul class="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-4">
							{#each media.data ?? [] as item (item.id)}
								<li
									class="overflow-hidden rounded-lg border bg-card"
									data-testid="collection-media"
								>
									<div class="aspect-video bg-muted/30">
										<MediaThumbnail
											{item}
											fallbackAlt={item.original_filename}
											class="size-full object-cover"
										/>
									</div>
									<div class="space-y-2 p-2">
										<p class="truncate text-xs font-medium" title={item.original_filename}>
											<bdi>{item.original_filename}</bdi>
										</p>
										{#if canEdit}
											<div class="flex flex-wrap gap-1.5">
												<Button size="sm" variant="outline" href={composeHref(item)}>
													{m.common_create_post()}
												</Button>
												<Button
													size="sm"
													variant="ghost"
													disabled={busy}
													aria-label={`${m.collections_remove_from()}: ${item.original_filename}`}
													title={m.collections_remove_from()}
													onclick={() => void change({ remove_media_ids: [item.id] })}
												>
													<ThemeIcon role="remove" class="size-4" />
												</Button>
											</div>
										{/if}
									</div>
								</li>
							{/each}
						</ul>
					{/if}
				</section>

				<section aria-labelledby="collection-posts-heading" class="space-y-3">
					<div class="flex items-center justify-between gap-3">
						<h3 id="collection-posts-heading" class="text-sm font-semibold">
							{m.common_posts()}
						</h3>
						{#if canEdit}
							<Button variant="outline" size="sm" onclick={() => openPicker('posts')}>
								<ThemeIcon role="add" class="size-4" />
								{m.collections_add_posts()}
							</Button>
						{/if}
					</div>
					{#if posts.isError}
						<InlineNotice
							tone="error"
							message={toUserMessage(posts.error, m.collections_load_failed())}
						/>
					{:else if posts.data && posts.data.length === 0}
						<p class="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">
							{m.collections_posts_empty()}
						</p>
					{:else}
						<ul class="divide-y rounded-lg border bg-card">
							{#each posts.data ?? [] as post (post.id)}
								<li class="flex items-center gap-3 p-3" data-testid="collection-post">
									<div class="min-w-0 flex-1">
										<a
											class="block truncate text-sm font-medium hover:underline"
											href={resolveAppPath(`/publications/${encodeURIComponent(post.id)}`)}
										>
											<bdi>{postTitle(post)}</bdi>
										</a>
										<p class="mt-0.5 flex flex-wrap gap-x-2 text-xs text-muted-foreground">
											<span class={publicationStatusTextClass(post.status)}>
												{publicationStatusLabel(post.status)}
											</span>
											{#if postTime(post)}<span>{postTime(post)}</span>{/if}
											{#if platforms(post)}<span>{platforms(post)}</span>{/if}
											{#if inherited(post)}<span>{m.collections_via_media()}</span>{/if}
										</p>
									</div>
									{#if canEdit && direct(post)}
										<Button
											size="sm"
											variant="ghost"
											disabled={busy}
											aria-label={`${m.collections_remove_from()}: ${postTitle(post)}`}
											title={m.collections_remove_from()}
											onclick={() => void change({ remove_publication_ids: [post.id] })}
										>
											<ThemeIcon role="remove" class="size-4" />
										</Button>
									{/if}
								</li>
							{/each}
						</ul>
					{/if}
				</section>
			</div>
		</div>
	{/if}
</PageContainer>

<CollectionEditorDialog
	bind:open={editorOpen}
	{workspaceId}
	collection={editing}
	onSaved={(saved) => select(saved.id)}
/>

<Dialog.Root open={picker !== ''} onOpenChange={(open) => !open && (picker = '')}>
	<Dialog.Content class="sm:max-w-lg">
		<Dialog.Header>
			<Dialog.Title>
				{picker === 'posts' ? m.collections_choose_posts() : m.collections_choose_media()}
			</Dialog.Title>
		</Dialog.Header>
		<ListSearch label={m.common_search()} bind:value={pickerSearch} />
		<div class="max-h-80 overflow-y-auto rounded-lg border" data-testid="collection-picker">
			{#if pickerLoading}
				<p class="p-4 text-sm text-muted-foreground">{m.common_loading()}</p>
			{:else if pickerItems.length === 0}
				<p class="p-4 text-sm text-muted-foreground">{m.collections_nothing_to_add()}</p>
			{:else}
				<ul class="divide-y">
					{#each pickerItems as item (item.id)}
						<li>
							<label class="flex min-h-11 cursor-pointer items-center gap-3 px-3 py-2 text-sm">
								<Checkbox
									class="size-5"
									checked={picked.includes(item.id)}
									onCheckedChange={(checked) => togglePicked(item.id, checked === true)}
								/>
								{#if item.media}
									<span class="size-10 shrink-0 overflow-hidden rounded bg-muted/30">
										<MediaThumbnail
											item={item.media}
											fallbackAlt={item.label}
											class="size-full object-cover"
										/>
									</span>
								{/if}
								<span class="min-w-0 flex-1 truncate"><bdi>{item.label}</bdi></span>
							</label>
						</li>
					{/each}
				</ul>
			{/if}
		</div>
		<Dialog.Footer>
			<Button type="button" variant="outline" onclick={() => (picker = '')}>
				{m.common_cancel()}
			</Button>
			<Button intent="primary" disabled={picked.length === 0} onclick={() => void addPicked()}>
				{m.common_add()}
			</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>

<DestructiveConfirmDialog
	bind:open={deleteOpen}
	title={m.collections_delete_title()}
	description={m.collections_delete_description()}
	onConfirm={remove}
/>
