<!--
	The next seven days, one row per day. A day with posts lists them by time; an
	empty day is an open slot that starts a post for that date.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import type { components } from '#lib/api/types.js';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { platformNames, type UpcomingDay } from '#lib/home/workbench.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import HomePostLink from './home-post-link.svelte';
	import { formatWorkspaceTime } from '#lib/workspace-time.ts';

	type Day = UpcomingDay<components['schemas']['PublicationResponse']>;

	let {
		days,
		canEdit,
		onadd
	}: {
		days: Day[];
		canEdit: boolean;
		/** Start a post for that day. */
		onadd: (day: Day) => void;
	} = $props();

	const locale = $derived(getLocaleTag());

	function dayName(day: Day) {
		if (day.offset === 0) return m.common_today();
		if (day.offset === 1) return m.common_tomorrow();
		return day.date.toLocaleDateString(locale, { weekday: 'short', timeZone: 'UTC' });
	}

	const shortDate = (day: Day) =>
		day.date.toLocaleDateString(locale, { month: 'short', day: 'numeric', timeZone: 'UTC' });
	const fullDate = (day: Day) =>
		day.date.toLocaleDateString(locale, {
			month: 'long',
			day: 'numeric',
			weekday: 'long',
			timeZone: 'UTC'
		});
</script>

<section
	class="rounded-xl border bg-card p-4 md:p-5"
	aria-labelledby="home-upcoming-title"
	data-testid="home-upcoming"
>
	<div class="flex flex-wrap items-center justify-between gap-2">
		<h2 id="home-upcoming-title" class="font-semibold">{m.home_upcoming_title()}</h2>
		<Button
			variant="ghost"
			size="sm"
			class="min-h-11 md:min-h-9"
			href={resolveAppPath('/publications?tab=scheduled')}
		>
			{m.sidebar_view_all()}
		</Button>
	</div>
	<ol class="mt-1">
		{#each days as day (day.key)}
			<li
				class="grid grid-cols-[4rem_minmax(0,1fr)] items-start gap-2 py-1 md:gap-4"
				data-day={day.key}
			>
				<h3 class="flex min-h-14 flex-col justify-center">
					<span class={['text-sm font-semibold', day.offset === 0 && 'text-primary']}
						>{dayName(day)}</span
					>
					<span class="text-xs text-muted-foreground tabular-nums">{shortDate(day)}</span>
				</h3>
				{#if day.posts.length > 0}
					<ul class="-mx-2 min-w-0">
						{#each day.posts as publication (publication.id)}
							<li>
								<HomePostLink
									{publication}
									time={formatWorkspaceTime(publication.scheduled_at, {
										hour: 'numeric',
										minute: '2-digit'
									})}
									note={platformNames(publication)}
								/>
							</li>
						{/each}
					</ul>
				{:else if canEdit}
					<div class="flex min-h-14 items-center">
						<button
							type="button"
							class="flex min-h-11 w-full items-center justify-center gap-1.5 rounded-lg border border-dashed text-sm text-muted-foreground transition-colors hover:border-primary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
							aria-label={m.home_week_add_on({ day: fullDate(day) })}
							onclick={() => onadd(day)}
						>
							<ThemeIcon role="add" class="size-4" />
							{m.common_new_post()}
						</button>
					</div>
				{:else}
					<p class="flex min-h-14 items-center text-sm text-muted-foreground">
						{m.calendar_no_posts_on_day()}
					</p>
				{/if}
			</li>
		{/each}
	</ol>
</section>
