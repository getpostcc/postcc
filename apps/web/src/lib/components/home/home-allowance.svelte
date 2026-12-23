<!--
	How many posts the plan still lets out this month. Shown only on a plan that
	counts posts; posts already scheduled take their place in the count.
-->
<script lang="ts">
	import { postsLeft } from '#lib/home/workbench.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import type { AllowanceItem } from '#lib/query/allowance.ts';

	let { posts, renewsAt }: { posts: AllowanceItem; renewsAt: string } = $props();

	const left = $derived(postsLeft(posts) ?? 0);
	const taken = $derived(Math.min(posts.limit, posts.used + posts.queued));
	const renews = $derived(
		new Date(renewsAt).toLocaleDateString(getLocaleTag(), { month: 'long', day: 'numeric' })
	);
</script>

<section
	class="h-full rounded-xl border bg-card p-4 md:p-5"
	aria-labelledby="home-allowance-title"
	data-testid="home-allowance"
>
	<h2 id="home-allowance-title" class="font-semibold">
		{left > 0 ? m.home_allowance_left({ left, limit: posts.limit }) : m.home_allowance_none()}
	</h2>
	<div
		class="mt-3 h-2 overflow-hidden rounded-full bg-muted"
		role="progressbar"
		aria-labelledby="home-allowance-title"
		aria-valuemin={0}
		aria-valuemax={posts.limit}
		aria-valuenow={taken}
	>
		<div
			class={['h-full rounded-full', left > 0 ? 'bg-primary' : 'bg-destructive']}
			style:width={`${posts.limit > 0 ? (taken / posts.limit) * 100 : 100}%`}
		></div>
	</div>
	<p class="mt-2 text-sm text-muted-foreground">
		{m.home_allowance_detail({ used: posts.used, queued: posts.queued })}
	</p>
	<p class="text-sm text-muted-foreground">{m.home_allowance_renews({ date: renews })}</p>
</section>
