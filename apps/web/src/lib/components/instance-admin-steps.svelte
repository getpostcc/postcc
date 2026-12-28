<!--
	How far new users come: one row per sign-up week and client with the number of
	people who reached each step since. It has its own read, so the overview above
	shows without waiting for it.
-->
<script lang="ts">
	import { readQueryErrorMessage } from '#lib/query/error-message.ts';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { Button } from '@openpost/ui/components/button';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { adminQueryAPI } from '#lib/query/admin.ts';
	import { instanceMilestonesQueryOptions, type InstanceMilestones } from '@openpost/query-catalog';
	import { createQuery } from '@tanstack/svelte-query';

	type Cohort = NonNullable<InstanceMilestones['cohorts']>[number];

	const query = createQuery(() => instanceMilestonesQueryOptions(adminQueryAPI));
	const cohorts = $derived(query.data?.cohorts ?? []);
	const error = $derived(readQueryErrorMessage(query.error) || '');

	const steps = [
		{ key: 'signed_up', label: m.instance_overview_signups },
		{ key: 'connected_account', label: m.instance_steps_connected },
		{ key: 'wrote_post', label: m.instance_steps_wrote },
		{ key: 'started_trial', label: m.instance_steps_trial },
		{ key: 'published', label: m.instance_steps_published }
	] as const;

	const clients = {
		web: m.instance_steps_client_web,
		ios: m.instance_steps_client_ios,
		android: m.instance_steps_client_android,
		other: m.instance_steps_client_other
	} satisfies Record<Cohort['client'], () => string>;

	function formatWeek(monday: string) {
		return new Date(`${monday}T00:00:00Z`).toLocaleDateString(getLocaleTag(), {
			month: 'short',
			day: 'numeric',
			timeZone: 'UTC'
		});
	}

	function formatNumber(value: number) {
		return new Intl.NumberFormat(getLocaleTag()).format(value);
	}
</script>

<section
	class="min-w-0 rounded-xl border bg-card p-4 sm:p-5"
	aria-labelledby="instance-steps-title"
	data-testid="instance-steps"
>
	<h2 id="instance-steps-title" class="font-semibold">{m.instance_steps_title()}</h2>
	<p class="text-sm text-muted-foreground">{m.instance_steps_description()}</p>
	{#if error}
		<div class="mt-3">
			<InlineNotice tone="error" message={error}>
				{#snippet actions()}
					<Button variant="outline" size="sm" onclick={() => query.refetch()}>
						{m.common_retry()}
					</Button>
				{/snippet}
			</InlineNotice>
		</div>
	{:else if query.isPending}
		<p class="mt-3 text-sm text-muted-foreground">{m.common_loading()}</p>
	{:else if cohorts.length === 0}
		<p class="mt-3 text-sm text-muted-foreground">{m.instance_steps_empty()}</p>
	{:else}
		<div class="mt-3 overflow-x-auto">
			<table class="w-full min-w-[36rem] text-sm">
				<thead>
					<tr class="border-b text-start text-muted-foreground">
						<th scope="col" class="py-2 pe-3 text-start font-medium">{m.instance_steps_week()}</th>
						<th scope="col" class="py-2 pe-3 text-start font-medium">{m.instance_steps_client()}</th
						>
						{#each steps as step (step.key)}
							<th scope="col" class="py-2 ps-3 text-end font-medium">{step.label()}</th>
						{/each}
					</tr>
				</thead>
				<tbody class="divide-y">
					{#each cohorts as cohort (`${cohort.week_start} ${cohort.client}`)}
						<tr>
							<th scope="row" class="py-2 pe-3 text-start font-normal whitespace-nowrap"
								>{formatWeek(cohort.week_start)}</th
							>
							<td class="py-2 pe-3">{clients[cohort.client]()}</td>
							{#each steps as step (step.key)}
								<td class="py-2 ps-3 text-end tabular-nums">{formatNumber(cohort[step.key])}</td>
							{/each}
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</section>
