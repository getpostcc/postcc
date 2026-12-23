<script lang="ts">
	import { personInitials } from '@openpost/ui/components/avatar/monogram.js';
	import { appBranding } from '#lib/app-branding.svelte.ts';
	import { sidebarPreferences } from '#lib/stores/sidebar-preferences.svelte.ts';
	import { interfaceMode } from '#lib/stores/interface-mode.svelte.ts';
	import { publicationView } from '#lib/stores/publication-view.svelte.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { auth } from '#lib/stores/auth.ts';
	import { composerIntent } from '#lib/composer/load-composer.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { getAuthenticatedMediaURL } from '#lib/media-url.ts';
	import { ui } from '#lib/stores/ui.svelte.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { helpURL } from '#lib/product-site.ts';
	import {
		isBrowserHandledClick,
		isNavigationItemActive,
		isSidebarDestinationActive,
		appEntryPath,
		canReviewInWorkspace,
		homeNavigation,
		isConfinedApprover,
		isNavigationItemAvailable,
		primaryNavigation,
		sidebarNavigationGroups,
		type SidebarDestination,
		type SidebarDestinationId
	} from '#lib/app-navigation.ts';
	import {
		navigationDestinationIcon,
		navigationDestinationLabel,
		navigationGroupLabel
	} from '#lib/navigation-presentation.ts';
	import * as Sidebar from '@openpost/ui/components/sidebar';
	import * as DropdownMenu from '@openpost/ui/components/dropdown-menu';
	import * as Avatar from '@openpost/ui/components/avatar';
	import Logo from './Logo.svelte';
	import SidebarPlanner from './sidebar-planner.svelte';
	import SidebarAccounts from './sidebar-accounts.svelte';
	import SidebarAllowance from './sidebar-allowance.svelte';
	import SidebarUpNext from './sidebar-up-next.svelte';
	import { planPageHref } from '#lib/plan-page.ts';
	import AccountPreferencesMenu from './account-preferences-menu.svelte';
	import WorkspaceMenuItems from './workspace-menu-items.svelte';
	import CreateWorkspaceDialog from './create-workspace-dialog.svelte';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import type { ThemeIconRole } from '@openpost/ui/themes/index';
	import type { Workspace } from '#lib/api/client.ts';
	import NotificationBell from './notification-bell.svelte';
	import { Button } from '@openpost/ui/components/button';
	import { Tip } from '@openpost/ui/components/tooltip';
	import { commandPalette } from '#lib/components/command-palette/palette-store.svelte.ts';
	import { formatShortcut, isApplePlatform } from '#lib/shortcuts.ts';
	import { createQuery } from '@tanstack/svelte-query';
	import {
		formatUnreadBadge,
		inboxUnreadQueryOptions,
		inboxUnreadTotal
	} from '#lib/query/inbox.ts';
	import {
		authConfigurationQueryOptions,
		publicationReviewInboxQueryOptions
	} from '@openpost/query-catalog';
	import { authQueryAPI } from '#lib/query/auth.ts';
	import { publicationReviewQueryAPI } from '#lib/query/publication-reviews.ts';

	let authState = $derived($auth);
	let createWorkspaceOpen = $state(false);
	let profileMenuOpen = $state(false);
	const sidebar = Sidebar.useSidebar();
	const currentPath = $derived(page.url.pathname);
	// The composer and post pages own the screen's one filled action, so New post steps back.
	const editingPost = $derived(currentPath === '/' || /^\/publications\/[^/]+$/.test(currentPath));

	const currentWorkspaceName = $derived(
		workspaceCtx.currentWorkspace?.name ?? m.common_select_workspace()
	);
	const currentWorkspaceAvatarURL = $derived(workspaceAvatarURL(workspaceCtx.currentWorkspace));
	const currentWorkspaceInitials = $derived(workspaceInitials(workspaceCtx.currentWorkspace));
	const userDisplayName = $derived(
		authState.user?.display_name || authState.user?.email?.split('@')[0] || m.common_untitled_user()
	);
	const userAvatarURL = $derived(authState.user?.avatar_url ?? '');
	const userInitials = $derived(
		personInitials(userDisplayName || authState.user?.email || 'User', 'O')
	);
	type NavigationId = SidebarDestinationId | typeof homeNavigation.id;
	const simple = $derived(interfaceMode.mode === 'simple');
	const confined = $derived(isConfinedApprover(workspaceCtx.currentWorkspace));
	const planHref = $derived(
		planPageHref({
			instanceAdmin: Boolean(authState.user?.is_admin),
			workspace: workspaceCtx.currentWorkspace,
			workspaceLoading: workspaceCtx.loading,
			workspaces: workspaceCtx.workspaces
		})
	);
	interface NavigationEntry extends Omit<SidebarDestination, 'id' | 'everyday'> {
		id: NavigationId;
		label: string;
		icon: ThemeIconRole;
	}
	const withPresentation = (
		item: Omit<SidebarDestination, 'id' | 'everyday'> & { id: NavigationId }
	): NavigationEntry => ({
		id: item.id,
		href: item.href,
		family: item.family,
		settingsTabs: item.settingsTabs,
		label: navigationLabel(item.id),
		icon: navigationIcon(item.id)
	});
	// Home holds the first-run guide and the day's work, so it leads the list.
	const homeItems = $derived(confined ? [] : [withPresentation(homeNavigation)]);
	// The same groups in both modes: the short navigation lists each group's
	// everyday pages, and More features lists them all under the group's name.
	const listedDestinations = $derived(
		sidebarNavigationGroups(interfaceMode.mode, workspaceCtx.currentWorkspace)
	);
	const navigationGroupList = $derived(
		listedDestinations.map((group) => ({
			id: group.id,
			label: navigationGroupLabel(group.id),
			items: group.items.map(withPresentation)
		}))
	);
	const listedItems = $derived(listedDestinations.flatMap((group) => group.items));
	const entryHref = $derived(
		resolveAppPath(appEntryPath(workspaceCtx.currentWorkspace, interfaceMode.mode))
	);
	const footerItems = $derived(
		primaryNavigation
			.filter((item) => item.id === 'settings')
			.filter((item) => isNavigationItemAvailable(item, workspaceCtx.currentWorkspace))
			.map(withPresentation)
	);
	const interfaceModeLabel = $derived(
		interfaceMode.mode === 'full' ? m.nav_fewer_features() : m.nav_all_features()
	);
	// Public instance facts; a preview instance says so beside the navigation.
	const authConfiguration = createQuery(() => authConfigurationQueryOptions(authQueryAPI));
	const inboxSummary = createQuery(() => {
		const options = inboxUnreadQueryOptions(workspaceCtx.currentWorkspace?.id ?? '');
		return confined ? { ...options, enabled: false } : options;
	});
	const inboxUnread = $derived(inboxUnreadTotal(inboxSummary.data));
	// Posts waiting for this client, from the same read the Review page shows.
	const reviewInbox = createQuery(() => ({
		...publicationReviewInboxQueryOptions(
			publicationReviewQueryAPI,
			workspaceCtx.currentWorkspace?.id ?? ''
		),
		enabled:
			Boolean(workspaceCtx.currentWorkspace?.client_reviews_enabled) &&
			canReviewInWorkspace(workspaceCtx.currentWorkspace)
	}));
	const reviewsWaiting = $derived(reviewInbox.data?.items.length ?? 0);
	function navigationBadge(id: NavigationId) {
		if (id === 'review') return reviewsWaiting;
		return id === 'communications' ? inboxUnread : 0;
	}
	// Connected accounts stay in view on every page; one click shows that account's posts.
	const showAccounts = $derived(!confined && (sidebar.isMobile || sidebar.state === 'expanded'));
	// In the short navigation Home shows what is coming up, so the sidebar stays a menu.
	const showPlanner = $derived(
		!simple && !confined && !sidebar.isMobile && sidebar.state === 'expanded'
	);
	const showDrafts = $derived(
		showPlanner &&
			(currentPath === '/calendar'
				? sidebarPreferences.draftsOnCalendar
				: sidebarPreferences.draftsVisible)
	);

	function navigationIcon(id: NavigationId): ThemeIconRole {
		return id === 'home' ? 'home' : navigationDestinationIcon(id);
	}

	function navigationLabel(id: NavigationId) {
		return id === 'home' ? m.preview_home() : navigationDestinationLabel(id);
	}

	function workspaceAvatarURL(workspace: Workspace | null | undefined) {
		return getAuthenticatedMediaURL(workspace?.avatar_url.trim() ?? '');
	}

	function workspaceInitials(workspace: Workspace | null | undefined) {
		return personInitials(workspace?.name || 'Workspace', 'O');
	}

	function openCreateWorkspace() {
		sidebar.setOpenMobile(false);
		createWorkspaceOpen = true;
	}

	// Programmatic navigation for the planner panels' own rows.
	function navigate(href: string) {
		sidebar.setOpenMobile(false);
		if (href === '/' && (!ui.startNewPost() || currentPath === '/')) return;
		void goto(navigationHref(href));
	}

	function navigationHref(href: string) {
		if (href !== '/publications') return resolveAppPath(href);
		// Posts returns to the view last used, unless Calendar has a row of its own.
		const calendarListed = listedItems.some((item) => item.id === 'calendar');
		return resolveAppPath(
			calendarListed && publicationView.current === 'calendar'
				? publicationView.listHref
				: publicationView.href
		);
	}

	// Items are links, so new-tab clicks work; a plain click also closes the
	// phone sidebar and starts a fresh post for the composer item.
	function handleNavigationClick(event: MouseEvent, href: string) {
		if (isBrowserHandledClick(event)) return;
		sidebar.setOpenMobile(false);
		if (href === '/' && (!ui.startNewPost() || currentPath === '/')) event.preventDefault();
	}

	function handleNewPostClick(event: MouseEvent) {
		sidebar.setOpenMobile(false);
		if (!ui.startNewPost() || currentPath === '/') event.preventDefault();
	}

	const commandPaletteShortcut = formatShortcut('mod+k');

	function openCommandPalette() {
		sidebar.setOpenMobile(false);
		commandPalette.open();
	}

	const currentSettingsTab = $derived(page.url.searchParams.get('tab'));
	function isSidebarNavigationItemActive(item: NavigationEntry) {
		if (item.id === 'home') return isNavigationItemActive(item, currentPath);
		// Settings steps back while one of its pages has a row of its own.
		if (item.id === 'settings') {
			return (
				isNavigationItemActive(item, currentPath) &&
				!listedItems.some((listed) =>
					isSidebarDestinationActive(listed, currentPath, currentSettingsTab, listedItems)
				)
			);
		}
		return isSidebarDestinationActive(
			{ ...item, id: item.id, everyday: true },
			currentPath,
			currentSettingsTab,
			listedItems
		);
	}
</script>

{#snippet commandPaletteTooltip()}
	<span>{m.command_palette_open()}</span>
	<span class="text-background/70 tabular-nums">{commandPaletteShortcut}</span>
{/snippet}

{#snippet navigationList(items: NavigationEntry[], label = '')}
	<Sidebar.Group class="shrink-0 p-0">
		{#if label}
			<Sidebar.GroupLabel class="h-6 px-2">{label}</Sidebar.GroupLabel>
		{/if}
		<Sidebar.GroupContent>
			<Sidebar.Menu class="gap-0.5" aria-label={label || undefined}>
				{#each items as item (item.id)}
					<Sidebar.MenuItem>
						{@const active = isSidebarNavigationItemActive(item)}
						{@const badge = navigationBadge(item.id)}
						{@const label =
							badge === 0
								? item.label
								: item.id === 'review'
									? m.nav_waiting_label({ label: item.label, count: badge })
									: m.nav_unread_label({ label: item.label, count: badge })}
						<Sidebar.MenuButton
							isActive={active}
							class="h-9 text-sm [@media(pointer:coarse)]:h-11"
							tooltipContent={label}
							onclick={(event) => handleNavigationClick(event, item.href)}
						>
							{#snippet child({ props })}
								<a
									{...props}
									href={navigationHref(item.href)}
									aria-current={active ? 'page' : undefined}
									aria-label={badge > 0 ? label : undefined}
								>
									<span class="relative inline-flex">
										<ThemeIcon role={item.icon} class="size-4" />
										{#if badge > 0}
											<span
												class="absolute -end-0.5 -top-0.5 hidden size-1.5 rounded-full bg-primary group-data-[collapsible=icon]:block"
												aria-hidden="true"
											></span>
										{/if}
									</span>
									<span>{item.label}</span>
								</a>
							{/snippet}
						</Sidebar.MenuButton>
						{#if badge > 0}
							<Sidebar.MenuBadge
								class="top-2 rounded-full bg-primary text-[10px] font-semibold text-primary-foreground peer-hover/menu-button:text-primary-foreground peer-data-active/menu-button:text-primary-foreground [@media(pointer:coarse)]:top-3"
								aria-hidden="true">{formatUnreadBadge(badge)}</Sidebar.MenuBadge
							>
						{/if}
					</Sidebar.MenuItem>
				{/each}
			</Sidebar.Menu>
		</Sidebar.GroupContent>
	</Sidebar.Group>
{/snippet}

<Sidebar.Root collapsible="icon" class="pt-[env(safe-area-inset-top)]">
	<Sidebar.Header class="gap-2 p-2" data-testid="app-sidebar">
		<div class="flex items-center gap-1 group-data-[collapsible=icon]:flex-col">
			<a
				href={entryHref}
				class="flex size-9 shrink-0 items-center justify-center rounded-md focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:outline-none"
				aria-label={m.app_branding_home({ name: appBranding.profile.display_name })}
				data-testid="sidebar-home-brand"
			>
				{#if currentWorkspaceAvatarURL}
					<Avatar.Root class="size-7 rounded-md">
						<Avatar.Image src={currentWorkspaceAvatarURL} alt="" class="object-cover" />
						<Avatar.Fallback class="rounded-md bg-transparent">
							<Logo width={24} height={24} showText={false} decorative />
						</Avatar.Fallback>
					</Avatar.Root>
				{:else}
					<Logo width={24} height={24} showText={false} decorative />
				{/if}
			</a>
			<DropdownMenu.Root>
				<Tip
					label={sidebar.state === 'collapsed' ? currentWorkspaceName : ''}
					hint={sidebar.state === 'collapsed' ? m.sidebar_switch_workspace() : ''}
					side="right"
				>
					{#snippet trigger(tipProps)}
						<DropdownMenu.Trigger {...tipProps}>
							{#snippet child({ props })}
								<button
									{...props}
									type="button"
									class="flex min-h-9 min-w-0 flex-1 items-center gap-1 rounded-md px-1.5 text-start group-data-[collapsible=icon]:flex-none group-data-[collapsible=icon]:justify-center hover:bg-navigation-hover focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:outline-none data-[state=open]:bg-navigation-hover"
									aria-label={`${m.sidebar_switch_workspace()}: ${currentWorkspaceName}`}
									data-testid="workspace-menu-trigger"
								>
									{#if sidebar.state === 'collapsed' && currentWorkspaceAvatarURL}
										<!-- The home mark already shows the workspace image. -->
										<ThemeIcon role="chevron-down" class="size-4 text-sidebar-foreground/60" />
									{:else if sidebar.state === 'collapsed'}
										<Avatar.Root class="size-7 rounded-md">
											<Avatar.Fallback
												class="rounded-md bg-sidebar-accent text-xs font-semibold text-sidebar-foreground"
											>
												{currentWorkspaceInitials}
											</Avatar.Fallback>
										</Avatar.Root>
									{:else}
										<span class="min-w-0 flex-1 truncate text-sm font-semibold"
											>{currentWorkspaceName}</span
										>
										<ThemeIcon
											role="chevron-down"
											class="size-4 shrink-0 text-sidebar-foreground/60"
										/>
									{/if}
								</button>
							{/snippet}
						</DropdownMenu.Trigger>
					{/snippet}
				</Tip>
				<DropdownMenu.Content class="w-64" side="bottom" align="start" sideOffset={6}>
					<WorkspaceMenuItems
						onCreate={openCreateWorkspace}
						onSelect={() => sidebar.setOpenMobile(false)}
					/>
				</DropdownMenu.Content>
			</DropdownMenu.Root>
			<NotificationBell />
		</div>

		{#if workspaceCtx.currentWorkspace?.can_edit}
			<Tip
				label={sidebar.state === 'collapsed' && !sidebar.isMobile ? m.common_new_post() : ''}
				side="right"
			>
				{#snippet trigger(tipProps)}
					<Button
						{...tipProps}
						href={resolve('/')}
						variant={editingPost ? 'outline' : 'focal'}
						size="sm"
						class="w-full gap-2 group-data-[collapsible=icon]:px-0"
						aria-label={m.common_new_post()}
						data-testid="sidebar-new-post"
						{@attach composerIntent}
						onclick={handleNewPostClick}
					>
						<ThemeIcon role="compose" class="size-4" />
						{#if sidebar.state !== 'collapsed'}<span>{m.common_new_post()}</span>{/if}
					</Button>
				{/snippet}
			</Tip>
		{/if}
		{#if !confined}<Sidebar.Menu>
				<Sidebar.MenuItem>
					<Sidebar.MenuButton
						class="h-9 text-sm text-sidebar-foreground/70 [@media(pointer:coarse)]:h-11"
						tooltipContent={commandPaletteTooltip}
						aria-keyshortcuts={isApplePlatform() ? 'Meta+K' : 'Control+K'}
						data-testid="sidebar-command-palette"
						onclick={openCommandPalette}
					>
						<ThemeIcon role="search" class="size-4" />
						<span class="min-w-0 flex-1 truncate">{m.command_palette_open()}</span>
						<kbd
							dir="ltr"
							class="ms-auto shrink-0 font-sans text-xs text-sidebar-foreground/55 group-data-[collapsible=icon]:hidden"
							>{commandPaletteShortcut}</kbd
						>
					</Sidebar.MenuButton>
				</Sidebar.MenuItem>
			</Sidebar.Menu>{/if}
	</Sidebar.Header>

	<Sidebar.Content class="gap-4 overflow-y-auto px-2 py-2">
		<div class="shrink-0">
			<div data-testid="sidebar-workspace-navigation">
				{@render navigationList(homeItems)}
				{#each navigationGroupList as group, index (group.id)}
					<!-- The short navigation tells its groups apart by a rule; More features names them. -->
					{#if simple}
						{#if index > 0 || homeItems.length > 0}
							<Sidebar.Separator class="mx-2 my-1" data-testid="sidebar-group-rule" />
						{/if}
						{@render navigationList(group.items)}
					{:else}
						<div class="mt-1.5" data-testid="sidebar-group-{group.id}">
							{@render navigationList(group.items, group.label)}
						</div>
					{/if}
				{/each}
			</div>
			{#if !confined}
				<Sidebar.Menu class="mt-0.5">
					<Sidebar.MenuItem>
						<Sidebar.MenuButton
							class="h-9 text-sm text-sidebar-foreground/70 [@media(pointer:coarse)]:h-11"
							tooltipContent={interfaceModeLabel}
							aria-pressed={interfaceMode.mode === 'full'}
							data-testid="sidebar-interface-mode"
							onclick={() => interfaceMode.toggle()}
						>
							<ThemeIcon
								role={interfaceMode.mode === 'full' ? 'chevron-up' : 'more-horizontal'}
								class="size-4"
							/>
							<span>{interfaceModeLabel}</span>
						</Sidebar.MenuButton>
					</Sidebar.MenuItem>
				</Sidebar.Menu>
			{/if}
		</div>
		{#if showAccounts}<SidebarAccounts onNavigate={() => sidebar.setOpenMobile(false)} />{/if}
		{#if showPlanner}<SidebarUpNext onNavigate={navigate} />{/if}
		{#if showDrafts}<SidebarPlanner onNavigate={navigate} />{/if}
	</Sidebar.Content>

	<Sidebar.Footer class="p-2" data-testid="sidebar-workspace-footer">
		{#if !confined && workspaceCtx.currentWorkspace && (sidebar.isMobile || sidebar.state === 'expanded')}
			<SidebarAllowance
				workspaceId={workspaceCtx.currentWorkspace.id}
				{planHref}
				onNavigate={() => sidebar.setOpenMobile(false)}
			/>
		{/if}
		{#if authConfiguration.data?.preview && (sidebar.isMobile || sidebar.state === 'expanded')}
			<p class="px-2 py-1 text-xs text-sidebar-foreground/70" data-testid="sidebar-preview-note">
				{m.preview_sidebar_note()}
			</p>
		{/if}
		<div data-testid="sidebar-footer-navigation">
			{@render navigationList(footerItems)}
		</div>
		<!-- The help center opens beside the app, in the app's language. -->
		<Sidebar.Menu class="gap-0.5" data-testid="sidebar-help">
			<Sidebar.MenuItem>
				<Sidebar.MenuButton
					class="h-9 text-sm [@media(pointer:coarse)]:h-11"
					tooltipContent={m.common_help()}
				>
					{#snippet child({ props })}
						<a {...props} href={helpURL()} target="_blank" rel="noreferrer">
							<ThemeIcon role="help" class="size-4" />
							<span>{m.common_help()}</span>
							<ThemeIcon
								role="external-link"
								class="ms-auto size-3.5 text-sidebar-foreground/50 group-data-[collapsible=icon]:hidden"
							/>
						</a>
					{/snippet}
				</Sidebar.MenuButton>
			</Sidebar.MenuItem>
		</Sidebar.Menu>
		<Sidebar.Menu data-testid="sidebar-secondary-navigation">
			<Sidebar.MenuItem>
				<DropdownMenu.Root bind:open={profileMenuOpen}>
					<DropdownMenu.Trigger>
						{#snippet child({ props })}
							<Sidebar.MenuButton
								{...props}
								size="lg"
								class="data-[state=open]:bg-sidebar-accent"
								tooltipContent={m.sidebar_profile_appearance()}
								data-testid="profile-menu-trigger"
							>
								<Avatar.Root class="size-8 rounded-md">
									{#if userAvatarURL}<Avatar.Image src={userAvatarURL} alt={userDisplayName} />{/if}
									<Avatar.Fallback
										class="rounded-md bg-sidebar-accent text-xs font-semibold text-sidebar-foreground"
									>
										{userInitials}
									</Avatar.Fallback>
								</Avatar.Root>
								<div class="grid min-w-0 flex-1 text-start leading-tight">
									<span class="truncate text-sm font-medium">{userDisplayName}</span>
									<span class="truncate text-xs text-sidebar-foreground/62"
										>{authState.user?.email}</span
									>
								</div>
								<ThemeIcon
									role="more-horizontal"
									class="ms-auto size-4 text-sidebar-foreground/70"
								/>
							</Sidebar.MenuButton>
						{/snippet}
					</DropdownMenu.Trigger>
					<DropdownMenu.Content
						class="w-60"
						side={sidebar.isMobile ? 'bottom' : 'right'}
						align="end"
						sideOffset={6}
					>
						<AccountPreferencesMenu
							onNavigate={() => {
								profileMenuOpen = false;
								sidebar.setOpenMobile(false);
							}}
						/>
					</DropdownMenu.Content>
				</DropdownMenu.Root>
			</Sidebar.MenuItem>
		</Sidebar.Menu>
	</Sidebar.Footer>
	<Sidebar.Rail />
</Sidebar.Root>

<CreateWorkspaceDialog bind:open={createWorkspaceOpen} />
