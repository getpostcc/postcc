<!--
	The free plan's posts left this month and a running sign-up trial, at the foot
	of the sidebar. Absent on any other plan. It leads to the plan page for those
	who can open it.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { postsLeft } from '#lib/home/workbench.ts';
	import { m } from '#lib/paraglide/messages.js';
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
	const posts = $derived(
		allowanceQuery.data?.planId === 'free' ? allowanceQuery.data.posts : undefined
	);
	const left = $derived(posts ? postsLeft(posts) : undefined);
	const trial = $derived(allowanceQuery.data?.trial);
	const trialEnds = $derived(
		trial
			? new Date(trial.endsAt).toLocaleDateString(getLocaleTag(), {
					month: 'short',
					day: 'numeric'
				})
			: ''
	);
</script>

{#snippet card()}
	{#if trial}
		<span class="block text-xs leading-5 font-medium" data-testid="sidebar-trial">
			{m.sidebar_trial_until({ plan: trial.planName, date: trialEnds })}
		</span>
	{/if}
	{#if posts && left !== undefined}
		<span class={['block text-xs leading-5', trial ? 'text-sidebar-foreground/70' : 'font-medium']}>
			{#if trial}
				{left > 0 ? m.sidebar_trial_posts_left({ left }) : m.sidebar_trial_posts_none()}
			{:else}
				{left > 0 ? m.sidebar_allowance_left({ left }) : m.sidebar_allowance_none()}
			{/if}
		</span>
		<span
			class="mt-1.5 block h-1.5 overflow-hidden rounded-full bg-sidebar-border"
			aria-hidden="true"
		>
			<span
				class={['block h-full rounded-full', left > 0 ? 'bg-primary' : 'bg-destructive']}
				style:width={`${posts.limit > 0 ? ((posts.limit - left) / posts.limit) * 100 : 100}%`}
			></span>
		</span>
	{/if}
{/snippet}

<!-- A plan that counts no monthly posts has nothing to show here, unless a trial is running. -->
{#if (posts && left !== undefined) || trial}
	{#if planHref}
		<a
			href={resolveAppPath(planHref)}
			class="mb-1 block rounded-md border border-sidebar-border px-3 py-2 text-sidebar-foreground hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:outline-none"
			data-testid="sidebar-allowance"
			onclick={onNavigate}
		>
			{@render card()}
		</a>
	{:else}
		<div
			class="mb-1 rounded-md border border-sidebar-border px-3 py-2 text-sidebar-foreground"
			data-testid="sidebar-allowance"
		>
			{@render card()}
		</div>
	{/if}
{/if}
