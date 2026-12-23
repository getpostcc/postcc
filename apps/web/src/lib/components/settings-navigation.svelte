<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolveAppPath } from '#lib/app-path.ts';
	import * as Select from '@openpost/ui/components/select';
	import { m } from '#lib/paraglide/messages.js';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import {
		getSettingsDestinations,
		isSettingsTabInMode,
		settingsDestinationIcons,
		simpleSettingsGroup,
		type SettingsAccess,
		type SettingsDestination,
		type SettingsDestinationID,
		type SettingsDestinationGroup
	} from '#lib/settings-navigation.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { interfaceMode } from '#lib/stores/interface-mode.svelte.ts';

	interface Props {
		active: SettingsDestinationID;
		access: SettingsAccess;
	}

	let { active, access }: Props = $props();

	// Simple mode lists the everyday destinations, plus the open one so a link to
	// any other still shows where it landed.
	const allDestinations = $derived(
		getSettingsDestinations(access).filter(
			(destination) =>
				destination.id === active || isSettingsTabInMode(destination.id, interfaceMode.mode)
		)
	);
	const interfaceModeLabel = $derived(
		interfaceMode.mode === 'full' ? m.nav_fewer_features() : m.nav_all_features()
	);
	const activeDestination = $derived(
		allDestinations.find((destination) => destination.id === active) ?? allDestinations[0]
	);
	const activeLabel = $derived(activeDestination?.label ?? m.common_general());
	// Simple mode groups the rail the way a solo founder thinks of it.
	const simpleGroups = $derived(
		(
			[
				{ id: 'account', label: m.settings_group_account() },
				{ id: 'preferences', label: m.common_preferences() },
				{ id: 'team', label: m.common_team() },
				{ id: 'publishing', label: m.notifications_group_publishing() },
				{ id: 'plan', label: m.common_plan() },
				{ id: 'instance', label: m.settings_instance() }
			] as const
		)
			.map((group) => ({
				...group,
				destinations: allDestinations.filter(
					(destination) => simpleSettingsGroup(destination) === group.id
				)
			}))
			.filter((group) => group.destinations.length > 0)
	);
	const fullGroups = $derived(
		(
			[
				{ id: 'you', label: m.settings_group_you() },
				{
					id: 'workspace',
					label: workspaceCtx.currentWorkspace?.name || m.settings_workspace()
				},
				{ id: 'organization', label: m.settings_audit_organization() },
				{ id: 'instance', label: m.settings_instance() }
			] as const
		)
			.map((group) => ({
				...group,
				destinations: destinationsInGroup(group.id)
			}))
			.filter((group) => group.destinations.length > 0)
	);
	const visibleGroups = $derived(interfaceMode.mode === 'simple' ? simpleGroups : fullGroups);

	function destinationsInGroup(group: SettingsDestinationGroup) {
		return allDestinations.filter((destination) => destination.group === group);
	}

	function destinationHref(destination: SettingsDestinationID): string {
		return `/settings?tab=${destination}`;
	}

	function openDestination(destination: SettingsDestinationID) {
		void goto(resolveAppPath(destinationHref(destination)));
	}
</script>

{#snippet destinationLink(destination: SettingsDestination)}
	<a
		href={resolveAppPath(destinationHref(destination.id))}
		data-settings-tab={destination.id}
		data-cuelume-toggle="toggle"
		class={[
			'flex min-h-9 items-center gap-2.5 rounded-md px-2.5 text-sm focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none [@media(pointer:coarse)]:min-h-11',
			active === destination.id
				? 'bg-navigation-active font-medium text-navigation-active-foreground'
				: 'text-muted-foreground hover:bg-navigation-hover/50 hover:text-foreground'
		]}
		aria-current={active === destination.id ? 'page' : undefined}
	>
		<ThemeIcon role={settingsDestinationIcons[destination.id]} class="size-4 shrink-0" />
		<span class="min-w-0 truncate">{destination.label}</span>
	</a>
{/snippet}

<div class="min-w-0" data-testid="settings-navigation">
	<div class="xl:hidden">
		<Select.Root
			type="single"
			value={active}
			onValueChange={(value) => value && openDestination(value as SettingsDestinationID)}
		>
			<Select.Trigger class="min-h-11 w-full" aria-label={m.common_settings()}>
				{activeLabel}
			</Select.Trigger>
			<Select.Content>
				{#each visibleGroups as group, index (group.id)}
					{#if index > 0}<Select.Separator />{/if}
					<Select.Group>
						<Select.GroupHeading>{group.label}</Select.GroupHeading>
						{#each group.destinations as destination (destination.id)}
							<Select.Item value={destination.id}>{destination.label}</Select.Item>
						{/each}
					</Select.Group>
				{/each}
			</Select.Content>
		</Select.Root>
	</div>

	<nav class="hidden xl:block" aria-label={m.settings_groups_label()}>
		<p class="mt-3.5 mb-4 px-2.5 text-sm font-semibold">{m.common_settings()}</p>
		{#each visibleGroups as group, index (group.id)}
			<div class={index > 0 ? 'mt-4 border-t pt-4' : ''}>
				<p class="mb-1 truncate px-2.5 text-xs font-medium text-muted-foreground/80">
					{group.label}
				</p>
				<div class="space-y-0.5">
					{#each group.destinations as destination (destination.id)}
						{@render destinationLink(destination)}
					{/each}
				</div>
			</div>
		{/each}
		<div class="mt-4 border-t pt-4">
			<button
				type="button"
				class="flex min-h-9 w-full items-center gap-2.5 rounded-md px-2.5 text-start text-sm text-muted-foreground hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none [@media(pointer:coarse)]:min-h-11"
				aria-pressed={interfaceMode.mode === 'full'}
				data-testid="settings-interface-mode"
				onclick={() => interfaceMode.toggle()}
			>
				<ThemeIcon
					role={interfaceMode.mode === 'full' ? 'chevron-up' : 'more-horizontal'}
					class="size-4 shrink-0"
				/>
				{interfaceModeLabel}
			</button>
		</div>
	</nav>
</div>
