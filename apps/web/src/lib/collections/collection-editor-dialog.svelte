<!--
	Creates a collection, or renames and recolors one. The Collections page and
	the Media Library groups share it.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import * as Dialog from '@openpost/ui/components/dialog';
	import { Input } from '@openpost/ui/components/input';
	import { Textarea } from '@openpost/ui/components/textarea';
	import ColorPicker from '@openpost/ui/components/color-picker';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import {
		createCollection,
		DEFAULT_COLLECTION_COLOR,
		updateCollection,
		type Collection
	} from '#lib/query/collections.ts';

	let {
		open = $bindable(false),
		workspaceId,
		collection,
		onSaved
	}: {
		open?: boolean;
		workspaceId: string;
		/** The collection to edit; a new one is created when absent. */
		collection?: Collection;
		onSaved: (saved: Collection) => void;
	} = $props();

	let name = $state('');
	let description = $state('');
	let color = $state('');
	let saving = $state(false);
	let saveError = $state('');

	// Each opening starts from the collection being edited.
	$effect.pre(() => {
		if (!open) return;
		name = collection?.name ?? '';
		description = collection?.description ?? '';
		color = collection?.color ?? '';
		saveError = '';
	});

	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (saving || !name.trim()) return;
		saving = true;
		saveError = '';
		try {
			const fields = { name: name.trim(), description: description.trim(), color };
			const saved = collection
				? await updateCollection(workspaceId, collection.id, fields)
				: await createCollection(workspaceId, fields);
			open = false;
			onSaved(saved);
		} catch (error) {
			saveError = toUserMessage(error, m.collections_save_failed());
		} finally {
			saving = false;
		}
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content class="sm:max-w-md">
		<form class="space-y-4" onsubmit={save}>
			<Dialog.Header>
				<Dialog.Title>{collection ? m.collections_edit() : m.collections_new()}</Dialog.Title>
				<Dialog.Description>{m.collections_intro()}</Dialog.Description>
			</Dialog.Header>
			<div>
				<label class="text-sm font-medium" for="collection-name">{m.collections_name()}</label>
				<Input
					id="collection-name"
					class="mt-1 h-11"
					maxlength={80}
					required
					placeholder={m.collections_name_placeholder()}
					bind:value={name}
				/>
			</div>
			<div>
				<label class="text-sm font-medium" for="collection-description">
					{m.common_description()}
				</label>
				<Textarea
					id="collection-description"
					class="mt-1 min-h-20"
					maxlength={500}
					bind:value={description}
				/>
			</div>
			<ColorPicker
				id="collection-color"
				label={m.collections_color()}
				value={color || DEFAULT_COLLECTION_COLOR}
				onChange={(next) => (color = next.slice(0, 7).toLowerCase())}
			/>
			{#if saveError}
				<InlineNotice tone="error" size="compact" message={saveError} />
			{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (open = false)}>
					{m.common_cancel()}
				</Button>
				<Button type="submit" intent="primary" disabled={saving || !name.trim()}>
					{m.common_save()}
				</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
