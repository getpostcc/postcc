<!--
	The two questions a new organization is asked once, at the top of Home: what
	it mostly posts and whether a team uses it. Either can be left out, and
	skipping answers neither. The answers set the platforms a first post starts
	with and whether the invite task is offered.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import * as RadioGroup from '@openpost/ui/components/radio-group';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { saveStarterProfile, type StarterTasks } from '#lib/query/starter-tasks.ts';

	type Profile = StarterTasks['profile'];

	let {
		workspaceId,
		seatNote
	}: {
		workspaceId: string;
		/** Whether choosing a team gives a member seat: the plan counts members. */
		seatNote: boolean;
	} = $props();

	let contentKind = $state<Profile['content_kind']>('');
	let teamUse = $state<Profile['team_use']>('');
	let pending = $state(false);
	let error = $state('');

	const contentChoices = $derived<{ value: Profile['content_kind']; label: string }[]>([
		{ value: 'short_video', label: m.home_content_short_video() },
		{ value: 'long_video', label: m.home_content_long_video() },
		{ value: 'images_text', label: m.home_content_images_text() }
	]);
	const teamChoices = $derived<{ value: Profile['team_use']; label: string }[]>([
		{ value: 'solo', label: m.home_team_solo() },
		{ value: 'team', label: m.home_team_team() }
	]);

	async function save(answers: Pick<Profile, 'content_kind' | 'team_use'>) {
		if (pending) return;
		pending = true;
		error = '';
		try {
			await saveStarterProfile(workspaceId, answers);
		} catch (cause) {
			error = toUserMessage(cause, m.common_save_failed());
		} finally {
			pending = false;
		}
	}
</script>

{#snippet choices(
	label: string,
	options: { value: string; label: string }[],
	value: string,
	onchange: (value: string) => void
)}
	<fieldset class="min-w-0">
		<legend class="text-sm font-medium">{label}</legend>
		<RadioGroup.Root
			{value}
			onValueChange={onchange}
			class="mt-2 flex flex-wrap gap-2"
			aria-label={label}
			disabled={pending}
		>
			{#each options as option (option.value)}
				<label
					class={[
						'flex min-h-11 cursor-pointer items-center gap-2 rounded-lg border px-3 py-2 text-sm has-focus-visible:ring-2 has-focus-visible:ring-ring md:min-h-9',
						value === option.value ? 'border-primary bg-primary/5' : 'border-border'
					]}
				>
					<RadioGroup.Item value={option.value} aria-label={option.label} />
					{option.label}
				</label>
			{/each}
		</RadioGroup.Root>
	</fieldset>
{/snippet}

<section
	class="rounded-xl border bg-card p-4 md:p-5"
	aria-labelledby="home-questions-title"
	aria-busy={pending}
	data-testid="home-questions"
>
	<h2 id="home-questions-title" class="text-lg font-semibold">{m.home_questions_title()}</h2>
	<p class="mt-1 text-sm text-muted-foreground">{m.home_questions_hint()}</p>
	<form
		class="mt-4 grid gap-4 md:grid-cols-2 md:gap-6"
		onsubmit={(event) => {
			event.preventDefault();
			void save({ content_kind: contentKind, team_use: teamUse });
		}}
	>
		{@render choices(m.home_question_content(), contentChoices, contentKind, (value) => {
			contentKind = contentChoices.find((choice) => choice.value === value)?.value ?? '';
		})}
		<div class="min-w-0">
			{@render choices(m.home_question_team(), teamChoices, teamUse, (value) => {
				teamUse = teamChoices.find((choice) => choice.value === value)?.value ?? '';
			})}
			{#if seatNote}
				<p class="mt-2 text-sm text-muted-foreground">{m.home_team_seat_note()}</p>
			{/if}
		</div>
		{#if error}
			<div class="md:col-span-2"><InlineNotice tone="error" message={error} /></div>
		{/if}
		<div class="flex items-center gap-2 md:col-span-2">
			<Button type="submit" class="min-h-11 md:min-h-9" disabled={pending}>
				{m.common_done()}
			</Button>
			<Button
				type="button"
				variant="ghost"
				class="min-h-11 text-muted-foreground md:min-h-9"
				disabled={pending}
				onclick={() => save({ content_kind: '', team_use: '' })}
			>
				{m.common_skip()}
			</Button>
		</div>
	</form>
</section>
