<script lang="ts">
	import { page } from '$app/state';
	import { interfaceMode } from '#lib/stores/interface-mode.svelte.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import AnalyticsDashboard from './analytics-dashboard.svelte';
	import SimpleAnalytics from './simple-analytics.svelte';

	const workspaceId = $derived(workspaceCtx.currentWorkspace?.id ?? '');
	// Repurpose links land here in either mode; the full page owns that handoff.
	const simple = $derived(
		interfaceMode.mode === 'simple' && !page.url.searchParams.has('repurpose_type')
	);
</script>

<!-- Account selection, expanded rows and refreshes belong to one Workspace; a switch remounts them together. -->
{#key workspaceId}
	{#if simple}
		<SimpleAnalytics />
	{:else}
		<AnalyticsDashboard />
	{/if}
{/key}
