<!--
	The first-week tasks as one card on Home: at the top until the first post
	is out, then folded below the week. On the free plan a finished task raises a
	limit for good, each from its own day on; elsewhere the same list is a plain
	guide. A task can be done before its day: it is ticked at once and says when
	its reward comes. Folded, the card keeps its progress line and the next task.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { m } from '#lib/paraglide/messages.js';
	import { isStarterTaskFinished, type StarterTaskState } from '#lib/starter-progress.ts';

	export interface GuideTask {
		key: string;
		state: StarterTaskState;
		title: string;
		why: string;
		/** What finishing gives, when rewards apply. */
		reward: string;
		rewarded: boolean;
		/** When a reward that cannot be had today comes, in words. */
		rewardDay: string;
		/** False when only someone else can do the task. */
		actionable: boolean;
	}

	let {
		tasks,
		day,
		collapsed,
		canSkip,
		leading,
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
		/** False while a card above asks for something first; its button is then the prominent one. */
		leading: boolean;
		busy: boolean;
		ontoggle: () => void;
		onopen: (task: GuideTask) => void;
		onskip: (task: GuideTask, skipped: boolean) => void;
		/** Hides the card on this device; offered only where no rewards are lost. */
		ondismiss: (() => void) | undefined;
	} = $props();

	const doneCount = $derived(tasks.filter((task) => isStarterTaskFinished(task.state)).length);
	// The first task without a tick is next, also when its reward has to wait for another day.
	const current = $derived(tasks.find((task) => task.state === 'open' || task.state === 'locked'));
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
				<p class="mt-1 text-sm text-muted-foreground">
					{current ? m.home_guide_next({ step: current.title }) : m.home_guide_rewards_waiting()}
				</p>
			</div>
			{#if collapsed && current?.actionable}
				<!-- Folded, the card still starts the next task. -->
				<Button
					intent={leading ? 'primary' : 'ordinary'}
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
				{@const done = isStarterTaskFinished(task.state)}
				<!-- One line on wide screens. On a phone a finished task keeps its reward beside the title
				     and the others put it below. -->
				<li
					class={[
						'grid items-center gap-x-3 gap-y-1.5 px-4 py-2.5 md:gap-x-4 md:px-5',
						done
							? 'grid-cols-[2rem_minmax(0,1fr)_auto]'
							: 'grid-cols-[2rem_minmax(0,1fr)] sm:grid-cols-[2rem_minmax(0,1fr)_auto]'
					]}
					data-step={task.key}
					data-state={task.state}
				>
					<span
						class={[
							'flex size-8 items-center justify-center rounded-full text-sm font-semibold tabular-nums',
							done
								? 'bg-primary text-primary-foreground'
								: task === current
									? 'border-2 border-primary'
									: 'border text-muted-foreground'
						]}
						aria-hidden="true"
					>
						{#if done}<ThemeIcon role="check" class="size-4" />{:else}{index + 1}{/if}
					</span>
					<div class="min-w-0">
						<h3
							class={[
								'font-medium',
								task !== current && task.state !== 'open' && 'text-muted-foreground'
							]}
						>
							{task.title}
							{#if task.state === 'done'}<span class="sr-only">{m.common_done()}</span>{/if}
						</h3>
						{#if task.state === 'waiting'}
							<p class="mt-0.5 text-sm text-muted-foreground">{task.rewardDay}</p>
						{:else if task === current}
							<p class="mt-0.5 text-sm leading-6 text-muted-foreground">{task.why}</p>
							{#if !task.actionable}
								<p class="text-sm leading-6 text-muted-foreground">{m.home_task_admin_only()}</p>
							{/if}
						{/if}
					</div>
					<div
						class={[
							'flex flex-wrap items-center gap-x-3 gap-y-2 sm:col-start-3 sm:justify-end',
							done ? 'col-start-3' : 'col-start-2'
						]}
					>
						{#if task.state === 'skipped'}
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
						{#if task.state === 'locked'}
							<span class="text-sm text-muted-foreground">{task.rewardDay}</span>
						{/if}
						{#if task.state === 'open' || task === current}
							<span class="flex items-center gap-1">
								{#if canSkip && task.state === 'open'}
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
										intent={task !== current ? 'quiet' : leading ? 'primary' : 'ordinary'}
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
