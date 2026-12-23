<script lang="ts">
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { interfaceMode } from '#lib/stores/interface-mode.svelte.ts';
	import { tick } from 'svelte';
	import {
		isConfinedApprover,
		isNavigationItemAvailable,
		mobileNavigationFor,
		primaryNavigation,
		sidebarNavigationGroups
	} from '#lib/app-navigation.ts';
	import {
		navigationDestinationIcon,
		navigationDestinationLabel,
		navigationGroupLabel
	} from '#lib/navigation-presentation.ts';
	import { goto } from '$app/navigation';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { helpURL } from '#lib/product-site.ts';
	import { createFeatureDestinations } from '#lib/query/feature-destinations.svelte.ts';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import * as DropdownMenu from '@openpost/ui/components/dropdown-menu';
	import WorkspaceMenuItems from './workspace-menu-items.svelte';
	import AccountPreferencesMenu from './account-preferences-menu.svelte';
	import { commandPalette } from './command-palette/palette-store.svelte';
	const featureDestinations = createFeatureDestinations();
	// The sidebar's groups, without the destinations the tab bar already holds.
	const groups = $derived(
		sidebarNavigationGroups(interfaceMode.mode, workspaceCtx.currentWorkspace)
			.map((group) => ({
				id: group.id,
				items: group.items.filter(
					(item) =>
						!mobileNavigationFor(interfaceMode.mode, featureDestinations.current).some(
							(tab) => tab.id === item.id
						)
				)
			}))
			.filter((group) => group.items.length > 0)
	);
	const settings = $derived(
		primaryNavigation.filter(
			(item) =>
				item.id === 'settings' && isNavigationItemAvailable(item, workspaceCtx.currentWorkspace)
		)
	);
	const confined = $derived(isConfinedApprover(workspaceCtx.currentWorkspace));
	let { onNavigate }: { onNavigate: () => void } = $props();

	let section = $state<'main' | 'workspace' | 'profile'>('main');
	let backItem = $state<HTMLDivElement | null>(null);
	let workspaceItem = $state<HTMLDivElement | null>(null);
	let profileItem = $state<HTMLDivElement | null>(null);

	async function openSection(next: 'workspace' | 'profile') {
		section = next;
		await tick();
		backItem?.focus();
	}

	async function goBack() {
		const previous = section;
		section = 'main';
		await tick();
		(previous === 'workspace' ? workspaceItem : profileItem)?.focus();
	}
</script>

{#if section !== 'main'}
	<DropdownMenu.Item
		class="min-h-11 gap-3"
		bind:ref={backItem}
		closeOnSelect={false}
		onSelect={goBack}
		><ThemeIcon role="chevron-left" class="size-4" />{m.common_back()}</DropdownMenu.Item
	>
	<DropdownMenu.Separator />
{/if}
{#if section === 'workspace'}
	<WorkspaceMenuItems touchSize onSelect={onNavigate} />
{:else if section === 'profile'}
	<AccountPreferencesMenu {onNavigate} />
{:else}
	{#if !confined}
		<DropdownMenu.Item
			class="min-h-11 gap-3"
			onSelect={() => {
				onNavigate();
				commandPalette.open();
			}}><ThemeIcon role="search" class="size-4" />{m.command_palette_open()}</DropdownMenu.Item
		>
		<DropdownMenu.Separator />
	{/if}
	{#each groups as group (group.id)}
		<!-- More features names each group; the short list tells them apart by a rule. -->
		<DropdownMenu.Group>
			{#if interfaceMode.mode === 'full'}
				<DropdownMenu.GroupHeading class="text-xs font-normal text-muted-foreground"
					>{navigationGroupLabel(group.id)}</DropdownMenu.GroupHeading
				>
			{/if}
			{#each group.items as item (item.id)}
				<DropdownMenu.Item
					class="min-h-11 gap-3"
					onclick={() => {
						onNavigate();
						goto(resolveAppPath(item.href));
					}}
					><ThemeIcon
						role={navigationDestinationIcon(item.id)}
						class="size-4"
					/>{navigationDestinationLabel(item.id)}</DropdownMenu.Item
				>
			{/each}
		</DropdownMenu.Group>
		<DropdownMenu.Separator />
	{/each}
	{#each settings as item (item.id)}
		<DropdownMenu.Item
			class="min-h-11 gap-3"
			onclick={() => {
				onNavigate();
				goto(resolveAppPath(item.href));
			}}
			><ThemeIcon
				role={navigationDestinationIcon(item.id)}
				class="size-4"
			/>{navigationDestinationLabel(item.id)}</DropdownMenu.Item
		>
	{/each}
	<DropdownMenu.Item class="min-h-11 gap-3">
		{#snippet child({ props })}
			<a {...props} href={helpURL()} target="_blank" rel="noreferrer" onclick={onNavigate}>
				<ThemeIcon role="help" class="size-4" />{m.common_help()}<ThemeIcon
					role="external-link"
					class="ms-auto size-3.5 text-muted-foreground"
				/>
			</a>
		{/snippet}
	</DropdownMenu.Item>
	{#if !confined}
		<DropdownMenu.Item
			class="min-h-11 gap-3 text-muted-foreground"
			closeOnSelect={false}
			onSelect={() => interfaceMode.toggle()}
			><ThemeIcon
				role={interfaceMode.mode === 'full' ? 'chevron-up' : 'more-horizontal'}
				class="size-4"
			/>{interfaceMode.mode === 'full'
				? m.nav_fewer_features()
				: m.nav_all_features()}</DropdownMenu.Item
		>
	{/if}
	<DropdownMenu.Separator />
	<DropdownMenu.Item
		class="min-h-11 gap-3"
		bind:ref={workspaceItem}
		closeOnSelect={false}
		onSelect={() => openSection('workspace')}
		><ThemeIcon role="workspace" class="size-4" />{m.settings_workspace()}<ThemeIcon
			role="chevron-right"
			class="ms-auto size-4"
		/></DropdownMenu.Item
	>
	<DropdownMenu.Item
		class="min-h-11 gap-3"
		bind:ref={profileItem}
		closeOnSelect={false}
		onSelect={() => openSection('profile')}
		><ThemeIcon role="user" class="size-4" />{m.common_profile()}<ThemeIcon
			role="chevron-right"
			class="ms-auto size-4"
		/></DropdownMenu.Item
	>
{/if}
