<!-- What connecting a platform takes, step by step. A step may carry the button it is done with. -->
<script lang="ts">
	import type { Snippet } from 'svelte';

	export interface ConnectStep {
		text: string;
		action?: Snippet;
	}

	let { steps }: { steps: ConnectStep[] } = $props();
</script>

<ol class="space-y-3 text-sm">
	{#each steps as step, index (index)}
		<li class="flex gap-3">
			<span
				class="flex size-6 shrink-0 items-center justify-center rounded-full bg-primary/10 text-xs font-semibold text-primary"
				>{index + 1}</span
			>
			<div class="min-w-0 space-y-2">
				<p class="leading-6">{step.text}</p>
				{@render step.action?.()}
			</div>
		</li>
	{/each}
</ol>
