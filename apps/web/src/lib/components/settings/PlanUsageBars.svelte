<!--
	PostCC: every limit of the current plan with what is used, as one list of
	bars. The paid plan's page shows it; the free plan's page draws its own.
-->
<script lang="ts">
	import type { WorkspaceAllowance } from '#lib/query/allowance.ts';
	import { createAIAvailability } from '#lib/ai-availability.ts';
	import { planUsageRow } from '#lib/settings/plan-usage.ts';

	let { allowance }: { allowance: WorkspaceAllowance } = $props();
	const aiWriting = createAIAvailability();
	const rows = $derived(
		allowance.items
			.filter((item) => item.key !== 'ai_actions_monthly' || aiWriting.available)
			.map(planUsageRow)
	);
</script>

<ul class="grid gap-x-8 gap-y-4 sm:grid-cols-2" data-testid="plan-usage-bars">
	{#each rows as row (row.item.key)}
		<li class="min-w-0" data-limit={row.item.key}>
			<div class="mb-1.5 flex flex-wrap items-baseline justify-between gap-x-2 text-sm">
				<span id={`plan-usage-bar-${row.item.key}`}>{row.label}</span>
				<span class="text-muted-foreground tabular-nums">{row.text}</span>
			</div>
			{#if !row.item.unlimited}
				<div
					class="h-2 overflow-hidden rounded-full bg-muted"
					role="progressbar"
					aria-labelledby={`plan-usage-bar-${row.item.key}`}
					aria-valuemin={0}
					aria-valuemax={row.item.limit}
					aria-valuenow={Math.min(row.taken, row.item.limit)}
				>
					<div
						class={['h-full rounded-full', row.full ? 'bg-destructive' : 'bg-primary']}
						style:width={`${row.share * 100}%`}
					></div>
				</div>
			{/if}
		</li>
	{/each}
</ul>
