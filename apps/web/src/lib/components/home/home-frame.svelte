<!--
	Home's heading, and the places of its cards until they can be shown. The
	entry route `/` shows the same frame while Home itself is still being
	fetched, so opening the app never shows an empty page.
-->
<script lang="ts">
	import type { Snippet } from 'svelte';
	import { Skeleton } from '@openpost/ui/components/skeleton';
	import PageContainer from '#lib/components/page-container.svelte';
	import { homeGreeting } from '#lib/home/greeting.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { auth } from '#lib/stores/auth.ts';

	let { loading = true, children }: { loading?: boolean; children?: Snippet } = $props();

	// The page is opened and left within a day; the greeting follows the clock at entry.
	const now = new Date();
	const greeting = $derived(homeGreeting($auth.user, now));
</script>

<PageContainer title={greeting.title} description={greeting.date} themeIconRole="home">
	{#if loading}
		<div
			class="mx-auto w-full max-w-5xl space-y-4 md:space-y-5"
			role="status"
			aria-busy="true"
			data-testid="home-frame"
		>
			<span class="sr-only">{m.common_loading()}</span>
			<div class="rounded-xl border bg-card p-4 md:p-5">
				<Skeleton class="h-6 w-28" />
				<Skeleton class="mt-3 h-4 w-52 max-w-full" />
				<Skeleton class="mt-5 h-2 w-full" />
				{#each ['first', 'second', 'third'] as row (row)}
					<div class="mt-5 flex items-center gap-3">
						<Skeleton class="size-8 shrink-0 rounded-full" />
						<Skeleton class="h-4 w-44 max-w-full" />
					</div>
				{/each}
			</div>
			<div class="grid grid-cols-2 gap-3 md:gap-5">
				<Skeleton class="h-28 rounded-xl" />
				<Skeleton class="h-28 rounded-xl" />
			</div>
			<Skeleton class="h-64 rounded-xl" />
		</div>
	{:else}
		{@render children?.()}
	{/if}
</PageContainer>
