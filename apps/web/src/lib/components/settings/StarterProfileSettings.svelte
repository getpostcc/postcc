<!--
	The answers to the two sign-up questions, for changing later: what the
	organization mostly posts and whether a team uses it. Home asks them once
	(home-questions.svelte); each change here saves at once.
-->
<script lang="ts">
	import * as Select from '@openpost/ui/components/select';
	import { Label } from '@openpost/ui/components/label';
	import { createQuery } from '@tanstack/svelte-query';
	import SectionHeader from '#lib/components/section-header.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { queryClient } from '#lib/query/client.ts';
	import {
		saveStarterProfile,
		starterTasksQuery,
		type StarterTasks
	} from '#lib/query/starter-tasks.ts';
	import { showToast } from '#lib/toast.ts';

	type Profile = StarterTasks['profile'];

	let { workspaceId }: { workspaceId: string } = $props();

	const tasksQuery = createQuery(
		() => starterTasksQuery(workspaceId, true),
		() => queryClient
	);
	const profile = $derived(tasksQuery.data?.profile);
	let saving = $state(false);

	const contentChoices = $derived<{ value: Profile['content_kind']; label: string }[]>([
		{ value: '', label: m.settings_starter_profile_unset() },
		{ value: 'short_video', label: m.home_content_short_video() },
		{ value: 'long_video', label: m.home_content_long_video() },
		{ value: 'images_text', label: m.home_content_images_text() }
	]);
	const teamChoices = $derived<{ value: Profile['team_use']; label: string }[]>([
		{ value: '', label: m.settings_starter_profile_unset() },
		{ value: 'solo', label: m.home_team_solo() },
		{ value: 'team', label: m.home_team_team() }
	]);
	const contentLabel = $derived(
		contentChoices.find((choice) => choice.value === (profile?.content_kind ?? ''))?.label ?? ''
	);
	const teamLabel = $derived(
		teamChoices.find((choice) => choice.value === (profile?.team_use ?? ''))?.label ?? ''
	);
	// A team's seat is paid once, on the free plan, when the answer first says team.
	const seatNote = $derived(Boolean(tasksQuery.data?.rewards) && profile?.team_use !== 'team');

	async function save(answers: Pick<Profile, 'content_kind' | 'team_use'>) {
		if (saving) return;
		saving = true;
		try {
			await saveStarterProfile(workspaceId, answers);
			showToast(m.settings_saved());
		} catch (cause) {
			showToast(toUserMessage(cause, m.workspace_settings_save_failed()), 'error');
		} finally {
			saving = false;
		}
	}
</script>

<section class="mt-10 space-y-4" data-testid="starter-profile-settings">
	<SectionHeader
		title={m.settings_starter_profile_title()}
		description={m.settings_starter_profile_hint()}
	/>
	{#if profile}
		<div class="grid gap-x-4 gap-y-5 sm:grid-cols-2">
			<div class="space-y-2">
				<Label for="starter-content-kind">{m.home_question_content()}</Label>
				<Select.Root
					type="single"
					value={profile.content_kind}
					disabled={saving}
					onValueChange={(value) => {
						const choice = contentChoices.find((option) => option.value === value);
						if (choice && choice.value !== profile.content_kind)
							void save({ content_kind: choice.value, team_use: profile.team_use });
					}}
				>
					<Select.Trigger id="starter-content-kind" class="w-full">{contentLabel}</Select.Trigger>
					<Select.Content>
						{#each contentChoices as choice (choice.value)}
							<Select.Item value={choice.value}>{choice.label}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</div>
			<div class="space-y-2">
				<Label for="starter-team-use">{m.home_question_team()}</Label>
				<Select.Root
					type="single"
					value={profile.team_use}
					disabled={saving}
					onValueChange={(value) => {
						const choice = teamChoices.find((option) => option.value === value);
						if (choice && choice.value !== profile.team_use)
							void save({ content_kind: profile.content_kind, team_use: choice.value });
					}}
				>
					<Select.Trigger
						id="starter-team-use"
						class="w-full"
						aria-describedby={seatNote ? 'starter-team-seat-note' : undefined}
					>
						{teamLabel}
					</Select.Trigger>
					<Select.Content>
						{#each teamChoices as choice (choice.value)}
							<Select.Item value={choice.value}>{choice.label}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
				{#if seatNote}
					<p id="starter-team-seat-note" class="text-sm text-muted-foreground">
						{m.home_team_seat_note()}
					</p>
				{/if}
			</div>
		</div>
	{:else if tasksQuery.isError}
		<p class="text-sm text-muted-foreground">{m.settings_workspace_load_failed()}</p>
	{:else}
		<p class="text-sm text-muted-foreground">{m.common_loading()}</p>
	{/if}
</section>
