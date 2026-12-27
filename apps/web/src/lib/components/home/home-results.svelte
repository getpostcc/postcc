<!-- Home's latest results: up to three recent posts with their views, likes and comments, added up over the accounts each went to. -->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import { formatCount, type RecentPost } from '#lib/analytics/post-performance.ts';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { getPlatformName } from '#lib/utils.ts';

	let { posts }: { posts: RecentPost[] } = $props();

	function count(value: number | undefined) {
		return formatCount(value, getLocaleTag());
	}
</script>

<section
	class="rounded-xl border bg-card p-4 md:p-5"
	aria-labelledby="home-results-title"
	data-testid="home-results"
>
	<div class="flex flex-wrap items-center justify-between gap-2">
		<h2 id="home-results-title" class="font-semibold">{m.home_results_title()}</h2>
		<Button
			variant="ghost"
			size="sm"
			class="min-h-11 md:min-h-9"
			href={resolveAppPath('/analytics')}
		>
			{m.sidebar_view_all()}
		</Button>
	</div>
	<ul class="mt-1 divide-y">
		{#each posts as post (post.key)}
			{@const title = post.title || m.common_untitled_post()}
			<li class="py-2.5">
				{#if post.publicationId}
					<a
						class="block truncate font-medium hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
						href={resolveAppPath(`/publications/${encodeURIComponent(post.publicationId)}`)}
						>{title}</a
					>
				{:else}
					<p class="truncate font-medium">{title}</p>
				{/if}
				<p class="mt-0.5 text-xs text-muted-foreground">
					{post.platforms.map(getPlatformName).join(', ')} ·
					<span class="tabular-nums">
						{m.home_results_counts({
							views: count(post.performance.views),
							likes: count(post.performance.likes),
							comments: count(post.performance.comments)
						})}
						{#if post.performance.without}· {m.analytics_total_without({
								platforms: post.performance.without.map(getPlatformName).join(', ')
							})}{/if}
					</span>
				</p>
			</li>
		{/each}
	</ul>
</section>
