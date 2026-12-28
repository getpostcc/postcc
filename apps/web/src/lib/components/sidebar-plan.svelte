<!--
	A plan with an end in sight, at the foot of the sidebar: the free trial, a
	canceled plan, or one that is over. It leads to the plan page for those who
	can open it. Any other plan has nothing to say here.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { planName } from '#lib/instance-user-plan.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { dayLabel } from '#lib/plan/plans.ts';
	import { workspaceAllowanceQuery } from '#lib/query/allowance.ts';

	let {
		workspaceId,
		planHref,
		onNavigate
	}: {
		workspaceId: string;
		/** The plan page, or nothing when this person cannot open it. */
		planHref: string | undefined;
		onNavigate: () => void;
	} = $props();

	const allowanceQuery = createQuery(() => workspaceAllowanceQuery(workspaceId));
	const label = $derived.by(() => {
		const allowance = allowanceQuery.data;
		if (!allowance) return '';
		const { state, ends_at: endsAt, cancel_at_period_end: canceled } = allowance.standing;
		if (state === 'ended') return m.plan_page_ended();
		if (!endsAt || (state !== 'trialing' && !canceled)) return '';
		const words = { plan: planName(allowance.planId), date: dayLabel(endsAt) };
		return canceled ? m.sidebar_plan_ends(words) : m.sidebar_plan_trial(words);
	});
	const look =
		'mb-1 block rounded-md border border-sidebar-border px-3 py-2 text-xs leading-5 font-medium text-sidebar-foreground';
</script>

{#if label && planHref}
	<a
		href={resolveAppPath(planHref)}
		class={[
			look,
			'hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:outline-none'
		]}
		data-testid="sidebar-plan"
		onclick={onNavigate}>{label}</a
	>
{:else if label}
	<p class={look} data-testid="sidebar-plan">{label}</p>
{/if}
