<!-- Home's comments waiting for an answer: up to three, each a tap from its reply box. -->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import type { components } from '#lib/api/types.js';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { formatActivityTime } from '#lib/relative-time.ts';

	let { items, canReply }: { items: components['schemas']['EngagementItem'][]; canReply: boolean } =
		$props();

	function replyHref(id: string) {
		return resolveAppPath(`/inbox/engagement?item=${encodeURIComponent(id)}`);
	}
</script>

<section
	class="rounded-xl border bg-card p-4 md:p-5"
	aria-labelledby="home-comments-title"
	data-testid="home-comments"
>
	<div class="flex flex-wrap items-center justify-between gap-2">
		<h2 id="home-comments-title" class="font-semibold">{m.home_comments_title()}</h2>
		<Button
			variant="ghost"
			size="sm"
			class="min-h-11 md:min-h-9"
			href={resolveAppPath('/inbox/engagement')}
		>
			{m.sidebar_view_all()}
		</Button>
	</div>
	{#if items.length === 0}
		<p class="mt-2 text-sm text-muted-foreground">{m.home_comments_done()}</p>
	{:else}
		<ul class="mt-1 divide-y">
			{#each items as item (item.id)}
				<li class="flex items-start gap-3 py-2.5">
					<div class="min-w-0 flex-1">
						<p class="text-xs text-muted-foreground">
							<bdi class="font-medium text-foreground">{item.author_name || item.author_handle}</bdi
							>
							· {formatActivityTime(item.remote_created_at || item.created_at)}
							{#if item.publication_title}· <bdi>{item.publication_title}</bdi>{/if}
						</p>
						<p dir="auto" class="mt-0.5 line-clamp-2 text-sm break-words">{item.body}</p>
					</div>
					{#if canReply && item.can_reply}
						<Button variant="outline" size="sm" class="shrink-0" href={replyHref(item.id)}>
							{m.engagement_reply()}
						</Button>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</section>
