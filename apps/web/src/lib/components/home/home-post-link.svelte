<!-- One post on Home as a link: its picture, its title, and a second line that can start with a clock time. -->
<script lang="ts">
	import type { components } from '#lib/api/types.js';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { publicationListTitle } from '#lib/publication-title.ts';
	import PostThumb from '#lib/components/post-thumb.svelte';

	let {
		publication,
		time = '',
		note = ''
	}: {
		publication: components['schemas']['PublicationResponse'];
		/** For posts listed under their day. */
		time?: string;
		note?: string;
	} = $props();
</script>

<a
	href={resolveAppPath(`/publications/${encodeURIComponent(publication.id)}`)}
	class="flex min-h-14 items-center gap-3 rounded-lg px-2 py-2 hover:bg-navigation-hover focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
>
	<PostThumb {publication} />
	<span class="min-w-0 flex-1">
		<span class="block truncate font-medium">{publicationListTitle(publication)}</span>
		{#if time || note}
			<span class="block truncate text-xs text-muted-foreground">
				{#if time}
					<time
						datetime={publication.scheduled_at}
						class="font-semibold text-foreground tabular-nums">{time}</time
					>{note ? ' · ' : ''}
				{/if}{note}
			</span>
		{/if}
	</span>
</a>
