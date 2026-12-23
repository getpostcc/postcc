<!--
	Files the post being edited under collections. Changes save at once, like the
	Collections page; a new post is saved as a draft first so it has an ID.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { Checkbox } from '@openpost/ui/components/checkbox';
	import { resolveAppPath } from '#lib/app-path.ts';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import {
		collectionListQuery,
		postCollectionsQuery,
		setPostCollections
	} from '#lib/query/collections.ts';

	let {
		workspaceId,
		publicationId,
		ensurePublication,
		disabled = false
	}: {
		workspaceId: string;
		publicationId: string;
		/** Saves the draft when needed and returns the post's ID. */
		ensurePublication: () => Promise<string>;
		disabled?: boolean;
	} = $props();

	const DEFAULT_COLOR = '#b74c05';

	const list = createQuery(() => collectionListQuery(workspaceId));
	const membership = createQuery(() => postCollectionsQuery(workspaceId, publicationId));
	const collections = $derived(list.data?.collections ?? []);
	const canEdit = $derived(list.data?.canEdit ?? false);
	const inherited = $derived(new Set(membership.data?.inherited ?? []));
	const direct = $derived(
		(membership.data?.all ?? []).filter((id) => !(membership.data?.inherited ?? []).includes(id))
	);
	const member = $derived(new Set(membership.data?.all ?? []));
	// A post without an ID has no collections yet; there is nothing to wait for.
	const loading = $derived(Boolean(publicationId) && membership.isPending);

	let saving = $state(false);
	let error = $state('');

	async function toggle(id: string, checked: boolean) {
		if (saving) return;
		saving = true;
		error = '';
		try {
			const next = checked ? [...direct, id] : direct.filter((item) => item !== id);
			const postId = publicationId || (await ensurePublication());
			await setPostCollections(workspaceId, postId, next);
		} catch (cause) {
			error = toUserMessage(cause, m.collections_change_failed());
		} finally {
			saving = false;
		}
	}
</script>

<section class="space-y-3" aria-labelledby="post-collections-title" data-testid="post-collections">
	<h3 id="post-collections-title" class="text-sm font-medium">{m.collections_title()}</h3>
	{#if list.isError}
		<InlineNotice
			tone="error"
			size="compact"
			message={toUserMessage(list.error, m.collections_load_failed())}
		/>
	{:else if list.data && collections.length === 0}
		<p class="text-sm text-muted-foreground">
			{m.collections_empty_title()} ·
			<a class="underline underline-offset-4" href={resolveAppPath('/collections')}>
				{m.collections_new()}
			</a>
		</p>
	{:else}
		<ul class="divide-y rounded-lg border">
			{#each collections as item (item.id)}
				{@const viaMedia = inherited.has(item.id)}
				<li>
					<label
						class="flex min-h-11 items-center gap-3 px-3 py-2 text-sm"
						class:cursor-pointer={canEdit && !viaMedia}
					>
						<Checkbox
							class="size-5"
							checked={member.has(item.id)}
							disabled={disabled || saving || !canEdit || viaMedia || loading}
							onCheckedChange={(checked) => void toggle(item.id, checked === true)}
						/>
						<span
							class="size-3 shrink-0 rounded-full border"
							style:background-color={item.color || DEFAULT_COLOR}
							aria-hidden="true"
						></span>
						<span class="min-w-0 flex-1 truncate"><bdi>{item.name}</bdi></span>
						{#if viaMedia}
							<span class="text-xs text-muted-foreground">{m.collections_via_media()}</span>
						{/if}
					</label>
				</li>
			{/each}
		</ul>
	{/if}
	{#if error}
		<InlineNotice tone="error" size="compact" message={error} />
	{/if}
</section>
