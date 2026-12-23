<script lang="ts">
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { m } from '#lib/paraglide/messages.js';
	import type { LinkRow } from './link-tracking.svelte';

	let {
		rows,
		offered = true,
		disabled = false,
		onclick
	}: {
		rows: LinkRow[];
		/** False where no short link can be made; links that already are one stay listed. */
		offered?: boolean;
		disabled?: boolean;
		onclick: () => void;
	} = $props();

	const tracked = $derived(rows.filter((row) => row.accounts.some(({ link }) => link)).length);
	const total = $derived(
		rows.filter((row) => row.eligibility === 'ready' || row.accounts.some(({ link }) => link))
			.length
	);
</script>

{#if rows.length > 0 && (offered || tracked > 0)}
	<button
		type="button"
		class={[
			'-mx-2 flex min-h-11 items-center gap-1.5 rounded-md px-2 text-xs whitespace-nowrap transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none disabled:opacity-50 md:mx-0 md:min-h-7 md:px-1.5',
			tracked ? 'text-foreground' : 'text-muted-foreground'
		]}
		{disabled}
		{onclick}
		aria-haspopup="dialog"
		data-testid="composer-links"
	>
		<ThemeIcon role="link" class="size-3.5" />
		{#if !tracked}
			{m.compose_links_title()}
		{:else if tracked < total}
			{m.compose_links_tracked_partial({ count: tracked, total })}
		{:else}
			{m.compose_links_tracked_count({ count: tracked })}
		{/if}
	</button>
{/if}
