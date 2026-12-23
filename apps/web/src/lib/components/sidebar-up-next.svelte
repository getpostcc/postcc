<script lang="ts">
	import TruncatedText from '#lib/components/truncated-text.svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { createQuery } from '@tanstack/svelte-query';
	import { schedulingPublicationsQueryOptions } from '@openpost/query-catalog';
	import { schedulingQueryAPI } from '#lib/query/scheduling.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { publicationInvalidationForWorkspace } from '#lib/publication-invalidation.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { ui } from '#lib/stores/ui.svelte.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { formatUpcomingTime } from '#lib/relative-time.ts';
	import { publicationListTitle } from '#lib/publication-title.ts';

	let { onNavigate }: { onNavigate: (href: string) => void } = $props();

	const visibleCount = 3;
	const workspaceId = $derived(workspaceCtx.currentWorkspace?.id ?? '');
	const scheduledQuery = createQuery(() =>
		schedulingPublicationsQueryOptions(schedulingQueryAPI, workspaceId, {
			status: 'scheduled',
			limit: 50,
			allPages: true
		})
	);
	const scheduled = $derived(
		(scheduledQuery.data ?? [])
			.filter((publication) => publication.scheduled_at)
			.toSorted((left, right) => left.scheduled_at!.localeCompare(right.scheduled_at!))
	);

	let handledInvalidationRevision = 0;
	$effect(() => {
		const batch = ui.publicationInvalidations;
		if (batch.revision === 0 || batch.revision === handledInvalidationRevision) return;
		handledInvalidationRevision = batch.revision;
		const invalidation = publicationInvalidationForWorkspace(batch, workspaceId);
		if (!invalidation) return;
		if (!invalidation.scopes.some((scope) => scope === 'activity' || scope === 'calendar')) return;
		void queryClient.invalidateQueries({
			queryKey: schedulingPublicationsQueryOptions(schedulingQueryAPI, workspaceId, {
				status: 'scheduled',
				limit: 50,
				allPages: true
			}).queryKey,
			exact: true
		});
	});
</script>

{#if scheduled.length > 0}
	<section class="shrink-0" aria-labelledby="sidebar-up-next-heading" data-testid="sidebar-up-next">
		<div class="mb-1 flex h-7 items-center justify-between px-2">
			<span
				id="sidebar-up-next-heading"
				class="flex items-center gap-1.5 text-xs font-medium text-sidebar-foreground/70"
			>
				{m.sidebar_up_next()}
				<span
					class="rounded-full bg-sidebar-accent px-1.5 text-xs leading-5 text-sidebar-foreground tabular-nums"
					aria-label={m.sidebar_scheduled_count({ count: scheduled.length })}
					>{scheduled.length}</span
				>
			</span>
			<button
				type="button"
				class="rounded-sm px-1.5 py-1 text-xs font-medium text-sidebar-foreground/70 hover:bg-sidebar-accent hover:text-sidebar-foreground focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:outline-none"
				onclick={() => onNavigate('/publications?tab=scheduled')}
			>
				{m.sidebar_view_all()}
			</button>
		</div>
		<ul class="space-y-0.5">
			{#each scheduled.slice(0, visibleCount) as publication (publication.id)}
				{@const href = `/publications/${encodeURIComponent(publication.id)}`}
				<li>
					<a
						href={resolve(href as '/')}
						class={[
							'flex min-h-10 items-center gap-2.5 rounded-md px-2 py-1 hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:outline-none',
							page.url.pathname === href && 'bg-sidebar-accent/60'
						]}
					>
						<span class="h-7 w-0.5 shrink-0 rounded-full bg-primary/70" aria-hidden="true"></span>
						<span class="min-w-0 flex-1">
							<TruncatedText
								text={publicationListTitle(publication)}
								side="right"
								class="text-xs leading-5 font-medium text-sidebar-foreground/88"
							/>
							<time
								datetime={publication.scheduled_at}
								class="block text-xs leading-4 text-sidebar-foreground/70 tabular-nums"
								>{formatUpcomingTime(publication.scheduled_at!)}</time
							>
						</span>
					</a>
				</li>
			{/each}
		</ul>
	</section>
{/if}
