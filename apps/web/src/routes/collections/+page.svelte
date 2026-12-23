<script lang="ts">
	import CollectionLibrary from '#lib/collections/collection-library.svelte';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';

	const workspaceId = $derived(workspaceCtx.currentWorkspace?.id ?? '');
</script>

<!-- The selection and open dialogs belong to one Workspace. -->
{#key workspaceId}
	<CollectionLibrary {workspaceId} />
{/key}
