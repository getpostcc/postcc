<script lang="ts">
	import { createAIAvailability } from '#lib/ai-availability.ts';
	import { appBranding } from '#lib/app-branding.svelte.ts';
	import EmptyState from '#lib/components/empty-state.svelte';
	import PageContainer from '#lib/components/page-container.svelte';
	import { m } from '#lib/paraglide/messages.js';

	let { children } = $props();

	// Prompts are ideas to write from. Without AI writing they have no entry, and the address says so.
	const aiWriting = createAIAvailability();
</script>

<svelte:head>
	<title>{appBranding.title(m.prompts_page_title())}</title>
</svelte:head>

{#if aiWriting.off}
	<PageContainer title={m.sidebar_prompts()} themeIconRole="idea">
		<EmptyState themeIconRole="sparkles" title={m.ideate_unavailable_title()} variant="muted" />
	</PageContainer>
{:else}
	{@render children()}
{/if}
