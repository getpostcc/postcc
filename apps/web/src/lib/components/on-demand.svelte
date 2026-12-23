<!--
	A part of the page that most visits never open, such as a dialog. Its files
	load the first time `when` turns true; from then on it stays mounted, so it
	keeps its state and opens again at once.

	When the files cannot be loaded the person is told and can refresh. `onfailed`
	lets the caller put its open flag back, so pressing again tries again.
-->
<script lang="ts" generics="Part">
	import { onDestroy, type Snippet } from 'svelte';
	import PartLoading from '#lib/components/part-loading.svelte';
	import { partRefresh, reportPartLoadFailure } from '#lib/part-load-failed.ts';

	interface Props {
		/** The part is wanted now. */
		when?: boolean;
		load: () => Promise<Part>;
		onfailed?: () => void;
		children: Snippet<[Part]>;
	}

	let { when = true, load, onfailed, children }: Props = $props();

	const refresh = partRefresh();
	let part = $state.raw<Part>();
	let loading = $state(false);
	let requested = false;
	let destroyed = false;
	onDestroy(() => (destroyed = true));

	$effect(() => {
		if (!when || requested) return;
		requested = true;
		loading = true;
		void load()
			.then((loaded) => {
				part = loaded;
			})
			.catch((error) => {
				requested = false;
				if (destroyed) return;
				onfailed?.();
				reportPartLoadFailure(error, 'on_demand_part', refresh);
			})
			.finally(() => {
				loading = false;
			});
	});
</script>

{#if part}
	{@render children(part)}
{:else if loading}
	<PartLoading />
{/if}
