<!--
	The run of weeks with a post sent, and where this week stands. An admin can
	make the streak wait for up to four weeks, for a holiday or a quiet spell.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import * as Dialog from '@openpost/ui/components/dialog';
	import * as RadioGroup from '@openpost/ui/components/radio-group';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { MAX_PAUSE_WEEKS, saveStreakPause, type WorkspaceRhythm } from '#lib/query/rhythm.ts';

	let {
		rhythm,
		workspaceId,
		canManage
	}: { rhythm: WorkspaceRhythm; workspaceId: string; canManage: boolean } = $props();

	// A pause can also lie ahead: it begins next week when this week already has a post.
	const paused = $derived(Boolean(rhythm.paused_until));
	const pausedLine = $derived.by(() => {
		if (!rhythm.paused_until) return '';
		// A calendar day from the server, shown as that same day everywhere.
		const date = new Date(`${rhythm.paused_until}T00:00:00Z`).toLocaleDateString(getLocaleTag(), {
			month: 'long',
			day: 'numeric',
			timeZone: 'UTC'
		});
		return m.home_streak_state_paused({ date });
	});
	const stateLine = $derived.by(() => {
		if (rhythm.state === 'published') return m.home_streak_state_published();
		if (rhythm.state === 'scheduled') return m.home_streak_state_scheduled();
		if (rhythm.state === 'paused') return pausedLine;
		return m.home_streak_state_none();
	});

	const weekChoices = Array.from({ length: MAX_PAUSE_WEEKS }, (_, index) => index + 1);
	let open = $state(false);
	let weeks = $state('1');
	let pending = $state(false);
	let error = $state('');

	function openDialog() {
		weeks = '1';
		error = '';
		open = true;
	}

	async function save(nextWeeks: number) {
		if (pending) return;
		pending = true;
		error = '';
		try {
			await saveStreakPause(workspaceId, nextWeeks);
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
	aria-labelledby="home-streak-title"
	data-testid="home-streak"
	data-state={rhythm.state}
>
	<h2 id="home-streak-title" class="font-semibold">
		{rhythm.streak_weeks > 0
			? m.home_streak_weeks({ count: rhythm.streak_weeks })
			: m.home_streak_empty()}
	</h2>
	<p class="mt-1 flex items-center gap-1.5 text-sm text-muted-foreground">
		<span
			class={[
				'size-2 shrink-0 rounded-full',
				rhythm.state === 'published'
					? 'bg-primary'
					: rhythm.state === 'scheduled'
						? 'border-2 border-primary'
						: 'bg-muted-foreground/40'
			]}
			aria-hidden="true"
		></span>
		{stateLine}
	</p>
	{#if paused && rhythm.state !== 'paused'}
		<p class="mt-1 text-sm text-muted-foreground">{pausedLine}</p>
	{:else if rhythm.streak_weeks === 0 && !paused}
		<p class="mt-1 text-sm text-muted-foreground">{m.home_streak_hint()}</p>
	{/if}
	{#if error && !open}
		<InlineNotice tone="error" message={error} class="mt-2" />
	{/if}
	{#if canManage && (paused || rhythm.streak_weeks > 0)}
		<div class="mt-auto pt-2">
			<Button
				variant="ghost"
				size="sm"
				class="-ms-2 min-h-11 md:min-h-9"
				disabled={pending}
				onclick={() => (paused ? save(0) : openDialog())}
			>
				{paused ? m.home_streak_resume() : m.home_streak_pause()}
			</Button>
		</div>
	{/if}
</section>

<Dialog.Root bind:open>
	<Dialog.Content aria-busy={pending} showCloseButton={false} class="sm:max-w-md">
		<form
			class="space-y-4"
			onsubmit={(event) => {
				event.preventDefault();
				void save(Number(weeks));
			}}
		>
			<Dialog.Header>
				<Dialog.Title>{m.home_streak_pause_title()}</Dialog.Title>
				<Dialog.Description>{m.home_streak_pause_description()}</Dialog.Description>
			</Dialog.Header>
			<RadioGroup.Root
				bind:value={weeks}
				class="grid gap-2"
				aria-label={m.home_streak_pause_title()}
			>
				{#each weekChoices as choice (choice)}
					{@const label =
						choice === 1 ? m.notifications_mute_for_week() : m.home_week_count({ count: choice })}
					<label
						class={[
							'flex min-h-11 cursor-pointer items-center gap-3 rounded-lg border px-3 py-2 has-focus-visible:ring-2 has-focus-visible:ring-ring',
							weeks === String(choice) ? 'border-primary bg-primary/5' : 'border-border'
						]}
					>
						<RadioGroup.Item value={String(choice)} aria-label={label} />
						<span class="text-sm">{label}</span>
					</label>
				{/each}
			</RadioGroup.Root>
			{#if error}
				<InlineNotice tone="error" message={error} />
			{/if}
			<Dialog.Footer>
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
					{m.home_streak_pause()}
				</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
