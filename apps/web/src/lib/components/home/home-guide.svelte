<!--
	The first-week tasks as one card on Home: at the top until the first post
	is out, then folded below the week. On the free plan a task unlocks each day
	and a finished one raises a limit for good; elsewhere the same list is a
	plain guide. Folded, the card keeps its progress line and the next task.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { m } from '#lib/paraglide/messages.js';

	export interface GuideTask {
		key: string;
		state: 'locked' | 'open' | 'done' | 'skipped';
		title: string;
		why: string;
		/** What finishing gives, when rewards apply. */
		reward: string;
		rewarded: boolean;
		/** When a locked task opens, in words. */
		unlocks: string;
		/** False when only someone else can do the task. */
		actionable: boolean;
	}

	let {
		tasks,
		day,
		collapsed,
		canSkip,
		busy,
		ontoggle,
		onopen,
		onskip,
		ondismiss
	}: {
		tasks: GuideTask[];
		/** The day to show beside the progress, or nothing outside the first week. */
		day: number | undefined;
		collapsed: boolean;
		canSkip: boolean;
		busy: boolean;
		ontoggle: () => void;
		onopen: (task: GuideTask) => void;
		onskip: (task: GuideTask, skipped: boolean) => void;
		/** Hides the card on this device; offered only where no rewards are lost. */
		ondismiss: (() => void) | undefined;
	} = $props();

	const doneCount = $derived(tasks.filter((task) => task.state === 'done').length);
	const current = $derived(tasks.find((task) => task.state === 'open'));
	// With nothing to do today, the header says what comes next and when.
	const upcoming = $derived(current ? undefined : tasks.find((task) => task.state === 'locked'));
	const progress = $derived(
		day === undefined
			? m.home_guide_progress({ done: doneCount, total: tasks.length })
			: m.home_tasks_day_progress({ day, done: doneCount, total: tasks.length })
	);
</script>

<section
	class="rounded-xl border border-primary/50 bg-card"
	aria-labelledby="home-guide-title"
	data-testid="home-guide"
>
	<div class="p-4 md:p-5">
		<div class="flex items-start gap-3">
			<div class="min-w-0 flex-1">
				<h2 id="home-guide-title" class="text-lg font-semibold">{m.home_tasks_title()}</h2>
				{#if current}
					<p class="mt-1 text-sm text-muted-foreground">
						{m.home_guide_next({ step: current.title })}
					</p>
				{:else if upcoming}
					<p class="mt-1 text-sm text-muted-foreground">
						{m.home_guide_next({ step: upcoming.title })} · {upcoming.unlocks}
					</p>
				{/if}
			</div>
			{#if collapsed && current?.actionable}
				<!-- Folded, the card still starts the next task. -->
				<Button
					intent="primary"
					size="sm"
					class="min-h-11 shrink-0 md:min-h-9"
					onclick={() => onopen(current)}
				>
					{m.getting_started_go()}
				</Button>
			{/if}
			<Button
				variant="ghost"
				size="sm"
				class="min-h-11 shrink-0 gap-1.5 text-muted-foreground md:min-h-9"
				aria-expanded={!collapsed}
				aria-controls="home-guide-steps"
				onclick={ontoggle}
			>
				{collapsed ? m.home_guide_show() : m.home_guide_hide()}
				<ThemeIcon
					role="chevron-down"
					class={[
						'size-4 transition-transform motion-reduce:transition-none',
						!collapsed && 'rotate-180'
					]}
				/>
			</Button>
		</div>
		<div class="mt-3 flex items-center gap-3">
			<div
				class="h-2 flex-1 overflow-hidden rounded-full bg-muted"
				role="progressbar"
				aria-labelledby="home-guide-title"
				aria-valuemin={0}
				aria-valuemax={tasks.length}
				aria-valuenow={doneCount}
			>
				<div
					class="h-full rounded-full bg-primary transition-[width] duration-300 motion-reduce:transition-none"
					style:width={`${(doneCount / tasks.length) * 100}%`}
				></div>
			</div>
			<span class="text-sm text-muted-foreground tabular-nums">{progress}</span>
		</div>
	</div>

	<div id="home-guide-steps" hidden={collapsed}>
		<ol class="divide-y border-t">
			{#each tasks as task, index (task.key)}
				{@const settled = task.state === 'done' || task.state === 'skipped'}
				<!-- One line on wide screens. On a phone a finished task stays one line and the others
				     put what they give under the title. -->
				<li
					class={[
						'grid items-center gap-x-3 gap-y-1.5 px-4 py-2.5 md:gap-x-4 md:px-5',
						task.state === 'done'
							? 'grid-cols-[2rem_minmax(0,1fr)_auto]'
							: 'grid-cols-[2rem_minmax(0,1fr)] sm:grid-cols-[2rem_minmax(0,1fr)_auto]'
					]}
					data-step={task.key}
					data-state={task.state}
				>
					<span
						class={[
							'flex size-8 items-center justify-center rounded-full text-sm font-semibold tabular-nums',
							task.state === 'done'
								? 'bg-primary text-primary-foreground'
								: task === current
									? 'border-2 border-primary'
									: 'border text-muted-foreground'
						]}
						aria-hidden="true"
					>
						{#if task.state === 'done'}<ThemeIcon role="check" class="size-4" />{:else}{index +
								1}{/if}
					</span>
					<div class="min-w-0">
						<h3
							class={[
								'font-medium',
								(settled || task.state === 'locked') && 'text-muted-foreground'
							]}
						>
							{task.title}
							{#if task.state === 'done'}<span class="sr-only">{m.common_done()}</span>{/if}
						</h3>
						{#if task === current}
							<p class="mt-0.5 text-sm leading-6 text-muted-foreground">{task.why}</p>
							{#if !task.actionable}
								<p class="text-sm leading-6 text-muted-foreground">{m.home_task_admin_only()}</p>
							{/if}
						{/if}
					</div>
					<div
						class={[
							'flex flex-wrap items-center gap-x-3 gap-y-1 sm:col-start-3 sm:justify-end',
							task.state === 'done' ? 'col-start-3' : 'col-start-2'
						]}
					>
						{#if task.state === 'locked'}
							<span class="text-sm text-muted-foreground">{task.unlocks}</span>
						{:else if task.state === 'skipped'}
							<span class="text-sm text-muted-foreground">{m.workflows_skipped()}</span>
						{/if}
						{#if task.reward}
							<span
								class={[
									'inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium',
									task.rewarded
										? 'bg-primary/10 text-primary'
										: task.state === 'skipped'
											? 'bg-muted text-muted-foreground line-through'
											: 'bg-muted text-foreground'
								]}
								data-reward={task.rewarded ? 'paid' : 'offered'}
							>
								{#if task.rewarded}
									<ThemeIcon role="check" class="size-3" />
									<span class="sr-only">{m.home_task_rewarded()}</span>
								{/if}
								{task.reward}
							</span>
						{/if}
						{#if task.state === 'open'}
							<span class="flex items-center gap-1">
								{#if canSkip}
									<Button
										variant="ghost"
										class="min-h-11 text-muted-foreground md:min-h-9"
										disabled={busy}
										onclick={() => onskip(task, true)}
									>
										{m.common_skip()}
									</Button>
								{/if}
								{#if task.actionable}
									<Button
										intent={task === current ? 'primary' : undefined}
										variant={task === current ? undefined : 'ghost'}
										class="min-h-11 md:min-h-9"
										onclick={() => onopen(task)}
									>
										{m.getting_started_go()}
									</Button>
								{/if}
							</span>
						{:else if task.state === 'skipped' && canSkip}
							<Button
								variant="ghost"
								class="min-h-11 md:min-h-9"
								disabled={busy}
								onclick={() => onskip(task, false)}
							>
								{m.common_restore()}
							</Button>
						{/if}
					</div>
				</li>
			{/each}
		</ol>
		{#if ondismiss}
			<div class="flex justify-end border-t px-2 py-1.5 md:px-3">
				<Button
					variant="ghost"
					size="sm"
					class="min-h-11 text-muted-foreground md:min-h-9"
					onclick={ondismiss}
				>
					{m.home_guide_skip()}
				</Button>
			</div>
		{/if}
	</div>
</section>
