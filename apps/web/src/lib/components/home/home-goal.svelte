<!--
	The team's weekly goal and how far this week has come. An admin sets it;
	everyone else reads it.
-->
<script lang="ts">
	import { untrack } from 'svelte';
	import { Button } from '@openpost/ui/components/button';
	import * as Dialog from '@openpost/ui/components/dialog';
	import { Input } from '@openpost/ui/components/input';
	import * as RadioGroup from '@openpost/ui/components/radio-group';
	import FormField from '#lib/components/form-field.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { goalChoice, goalFromChoice, GOAL_PRESETS } from '#lib/home/workbench.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { saveWeeklyGoal, type WorkspaceRhythm } from '#lib/query/rhythm.ts';

	let {
		rhythm,
		workspaceId,
		canManage,
		open = $bindable(false)
	}: {
		rhythm: WorkspaceRhythm;
		workspaceId: string;
		canManage: boolean;
		/** The goal dialog; the starter task opens it from outside. */
		open?: boolean;
	} = $props();

	const met = $derived(rhythm.goal > 0 && rhythm.published >= rhythm.goal);

	let choice = $state('3');
	let custom = $state('');
	let pending = $state(false);
	let error = $state('');
	let attempted = $state(false);

	const chosen = $derived(goalFromChoice(choice, custom));

	// Every opening starts from the stored goal, whoever opened the dialog.
	function handleOpenChange(next: boolean) {
		open = next;
		if (!next) return;
		const current = goalChoice(rhythm.goal);
		choice = current.choice;
		custom = current.custom;
		error = '';
		attempted = false;
	}
	const openDialog = () => handleOpenChange(true);
	$effect(() => {
		if (open) untrack(() => handleOpenChange(true));
	});

	async function save(posts: number | undefined) {
		attempted = true;
		if (pending || posts === undefined) return;
		pending = true;
		error = '';
		try {
			await saveWeeklyGoal(workspaceId, posts);
			open = false;
		} catch (cause) {
			error = toUserMessage(cause, m.common_save_failed());
		} finally {
			pending = false;
		}
	}
</script>

<section
	class="flex h-full flex-col rounded-xl border bg-card p-4 md:p-5"
	aria-labelledby="home-goal-title"
	data-testid="home-goal"
>
	{#if rhythm.goal > 0}
		<h2 id="home-goal-title" class="font-semibold">
			{m.home_goal_progress({ published: rhythm.published, goal: rhythm.goal })}
		</h2>
		<div
			class="mt-3 h-2 overflow-hidden rounded-full bg-muted"
			role="progressbar"
			aria-labelledby="home-goal-title"
			aria-valuemin={0}
			aria-valuemax={rhythm.goal}
			aria-valuenow={Math.min(rhythm.published, rhythm.goal)}
		>
			<div
				class="h-full rounded-full bg-primary"
				style:width={`${Math.min(1, rhythm.published / rhythm.goal) * 100}%`}
			></div>
		</div>
		<p class="mt-2 text-sm text-muted-foreground">
			{#if met}
				{m.home_goal_met()}
			{:else if rhythm.scheduled > 0}
				{m.home_goal_scheduled({ count: rhythm.scheduled })}
			{:else}
				{m.home_streak_state_none()}
			{/if}
		</p>
	{:else}
		<h2 id="home-goal-title" class="font-semibold">{m.home_goal_unset_title()}</h2>
		<p class="mt-1 text-sm text-muted-foreground">{m.home_goal_unset_hint()}</p>
	{/if}
	{#if canManage}
		<div class="mt-auto pt-2">
			{#if rhythm.goal > 0}
				<Button variant="ghost" size="sm" class="-ms-2 min-h-11 md:min-h-9" onclick={openDialog}>
					{m.home_goal_change()}
				</Button>
			{:else}
				<Button variant="outline" size="sm" class="min-h-11 md:min-h-9" onclick={openDialog}>
					{m.home_goal_set()}
				</Button>
			{/if}
		</div>
	{/if}
</section>

<Dialog.Root {open} onOpenChange={handleOpenChange}>
	<Dialog.Content aria-busy={pending} showCloseButton={false} class="sm:max-w-md">
		<form
			class="space-y-4"
			onsubmit={(event) => {
				event.preventDefault();
				void save(chosen);
			}}
		>
			<Dialog.Header>
				<Dialog.Title>{m.home_goal_dialog_title()}</Dialog.Title>
				<Dialog.Description>{m.home_goal_dialog_description()}</Dialog.Description>
			</Dialog.Header>
			<RadioGroup.Root
				bind:value={choice}
				class="grid gap-2"
				aria-label={m.home_goal_dialog_title()}
			>
				{#each GOAL_PRESETS as preset (preset)}
					{@const label = m.home_goal_option({ count: preset })}
					<label
						class={[
							'flex min-h-11 cursor-pointer items-center gap-3 rounded-lg border px-3 py-2 has-focus-visible:ring-2 has-focus-visible:ring-ring',
							choice === String(preset) ? 'border-primary bg-primary/5' : 'border-border'
						]}
					>
						<RadioGroup.Item value={String(preset)} aria-label={label} />
						<span class="text-sm">{label}</span>
					</label>
				{/each}
				<label
					class={[
						'flex min-h-11 cursor-pointer items-center gap-3 rounded-lg border px-3 py-2 has-focus-visible:ring-2 has-focus-visible:ring-ring',
						choice === 'custom' ? 'border-primary bg-primary/5' : 'border-border'
					]}
				>
					<RadioGroup.Item value="custom" aria-label={m.home_goal_custom()} />
					<span class="text-sm">{m.home_goal_custom()}</span>
				</label>
			</RadioGroup.Root>
			{#if choice === 'custom'}
				<FormField
					id="home-goal-custom"
					label={m.home_goal_custom_label()}
					error={chosen === undefined ? m.home_goal_range_error() : ''}
					touched={attempted}
					required
				>
					{#snippet children({ id, describedBy, invalid })}
						<Input
							{id}
							aria-describedby={describedBy}
							aria-invalid={invalid}
							bind:value={custom}
							inputmode="numeric"
							autocomplete="off"
							class="max-w-32"
							required
						/>
					{/snippet}
				</FormField>
			{/if}
			<p class="text-sm text-muted-foreground">{m.home_goal_plan_times_note()}</p>
			{#if error}
				<InlineNotice tone="error" message={error} />
			{/if}
			<Dialog.Footer class="sm:justify-between">
				<div>
					{#if rhythm.goal > 0}
						<Button
							type="button"
							variant="ghost"
							class="w-full sm:w-auto"
							disabled={pending}
							onclick={() => save(0)}
						>
							{m.home_goal_remove()}
						</Button>
					{/if}
				</div>
				<div class="flex flex-col-reverse gap-2 sm:flex-row">
					<Button
						type="button"
						variant="outline"
						class="w-full sm:w-auto"
						disabled={pending}
						onclick={() => (open = false)}
					>
						{m.common_cancel()}
					</Button>
					<Button type="submit" class="w-full sm:w-auto" disabled={pending}>
						{m.common_save()}
					</Button>
				</div>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
