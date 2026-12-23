<script lang="ts">
	import { page } from '$app/state';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { publicationView, type PublicationView } from '#lib/stores/publication-view.svelte.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { interfaceMode } from '#lib/stores/interface-mode.svelte.ts';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { Button } from '@openpost/ui/components/button';
	let { view }: { view: PublicationView } = $props();
	// The short navigation offers the list and the calendar; the grid stays reachable by address.
	const simple = $derived(interfaceMode.mode === 'simple');
	$effect(() => publicationView.remember(view));
	function viewHref(target: PublicationView) {
		const href =
			target === 'calendar'
				? '/calendar'
				: target === 'grid'
					? publicationView.gridHref
					: publicationView.listHref;
		// The open workspace and the chosen account follow from one view to the next.
		const [path, query = ''] = href.split('?');
		const params = new URLSearchParams(query);
		for (const name of ['workspace_id', 'account']) {
			const value = page.url.searchParams.get(name);
			if (value) params.set(name, value);
		}
		const kept = params.toString();
		return resolveAppPath(kept ? `${path}?${kept}` : path);
	}
</script>

<nav
	aria-label={m.publication_view_label()}
	class="inline-flex w-full items-center gap-1 rounded-lg bg-muted p-1 sm:w-auto"
>
	<Button
		href={viewHref('list')}
		variant="ghost"
		size="sm"
		class={`min-h-11 flex-1 gap-1.5 px-2 sm:min-h-9 sm:gap-2 sm:px-4 ${view === 'list' ? 'bg-background text-foreground' : ''}`}
		aria-current={view === 'list' ? 'page' : undefined}
		><ThemeIcon role="publications" class="size-4" />{m.common_list()}</Button
	>
	{#if !simple || view === 'grid'}<Button
			href={viewHref('grid')}
			variant="ghost"
			size="sm"
			class={`min-h-11 flex-1 gap-1.5 px-2 sm:min-h-9 sm:gap-2 sm:px-4 ${view === 'grid' ? 'bg-background text-foreground' : ''}`}
			aria-current={view === 'grid' ? 'page' : undefined}
			><ThemeIcon role="layout" class="size-4" />{m.publication_view_grid()}</Button
		>{/if}

	<Button
		href={viewHref('calendar')}
		variant="ghost"
		size="sm"
		class={`min-h-11 flex-1 gap-1.5 px-2 sm:min-h-9 sm:gap-2 sm:px-4 ${view === 'calendar' ? 'bg-background text-foreground' : ''}`}
		aria-current={view === 'calendar' ? 'page' : undefined}
		><ThemeIcon role="calendar" class="size-4" />{m.common_calendar()}</Button
	>
</nav>
