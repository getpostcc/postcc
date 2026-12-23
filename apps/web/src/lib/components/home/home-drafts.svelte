<!-- The drafts someone touched last, so unfinished work is one tap away. -->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import type { components } from '#lib/api/types.js';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { platformNames } from '#lib/home/workbench.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { formatActivityTime } from '#lib/relative-time.ts';
	import HomePostLink from './home-post-link.svelte';

	let { drafts }: { drafts: components['schemas']['PublicationResponse'][] } = $props();
</script>

<section
	class="rounded-xl border bg-card p-4 md:p-5"
	aria-labelledby="home-drafts-title"
	data-testid="home-drafts"
>
	<div class="flex flex-wrap items-center justify-between gap-2">
		<h2 id="home-drafts-title" class="font-semibold">{m.command_palette_group_drafts()}</h2>
		<Button
			variant="ghost"
			size="sm"
			class="min-h-11 md:min-h-9"
			href={resolveAppPath('/publications?tab=drafts')}
		>
			{m.sidebar_view_all()}
		</Button>
	</div>
	<ul class="-mx-2 mt-1">
		{#each drafts as publication (publication.id)}
			<li>
				<HomePostLink
					{publication}
					note={[
						m.links_updated({ time: formatActivityTime(publication.updated_at) }),
						platformNames(publication)
					]
						.filter(Boolean)
						.join(' · ')}
				/>
			</li>
		{/each}
	</ul>
</section>
