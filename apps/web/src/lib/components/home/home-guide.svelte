<!--
	The first tasks as one card on Home: at the top until the first post is out,
	then folded below the week. Folded, the card keeps its progress line and the
	next task.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { m } from '#lib/paraglide/messages.js';
	import type { StarterTasks } from '#lib/query/starter-tasks.ts';

	export interface GuideTask {
		key: string;
		state: NonNullable<StarterTasks['tasks']>[number]['state'];
		title: string;
		why: string;
		/** False when only someone else can do the task. */
		actionable: boolean;
	}

	let {
		tasks,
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
		collapsed: boolean;
		canSkip: boolean;
		/** False while a card above asks for something first; its button is then the prominent one. */
		leading: boolean;
		busy: boolean;
		ontoggle: () => void;
		onopen: (task: GuideTask) => void;
		onskip: (task: GuideTask, skipped: boolean) => void;
		/** Hides the card on this device. */
		ondismiss: () => void;
	} = $props();

	const doneCount = $derived(tasks.filter((task) => task.state === 'done').length);
	const current = $derived(tasks.find((task) => task.state === 'open'));
	const progress = $derived(m.home_guide_progress({ done: doneCount, total: tasks.length }));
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
				{/if}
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
				{@const done = task.state === 'done'}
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
							{#if done}<span class="sr-only">{m.common_done()}</span>{/if}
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
							'flex flex-wrap items-center gap-x-3 gap-y-2 sm:col-start-3 sm:justify-end',
							done ? 'col-start-3' : 'col-start-2'
						]}
					>
						{#if task.state === 'skipped'}
							<span class="text-sm text-muted-foreground">{m.workflows_skipped()}</span>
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
	</div>
</section>
