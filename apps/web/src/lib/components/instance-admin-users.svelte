<script lang="ts">
	import { toUserMessage } from '#lib/errors.ts';
	import { readQueryErrorMessage } from '#lib/query/error-message.ts';
	import { onDestroy } from 'svelte';
	import { get } from 'svelte/store';
	import { ProtectedIcon, ThemeIcon } from '@openpost/ui/themes/icons/index';
	import type { components } from '#lib/api/types.js';
	import { client } from '#lib/api/client.ts';
	import EmptyState from '#lib/components/empty-state.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import InstanceUserPlanDialog from '#lib/components/instance-user-plan-dialog.svelte';
	import InstanceUserAllowanceDialog from '#lib/components/instance-user-allowance-dialog.svelte';
	import { isHostedEdition } from '#lib/hosted-edition.ts';
	import InstanceUserCreateDialog from '#lib/components/instance-user-create-dialog.svelte';
	import PageLoading from '#lib/components/page-loading.svelte';
	import { Button } from '@openpost/ui/components/button';
	import * as Dialog from '@openpost/ui/components/dialog';
	import { Input } from '@openpost/ui/components/input';
	import { Tabs, TabsList, TabsTrigger } from '@openpost/ui/components/tabs';
	import { Label } from '@openpost/ui/components/label';
	import * as Pagination from '@openpost/ui/components/pagination';
	import InstanceUserAvatar from '#lib/components/instance-user-avatar.svelte';
	import InstanceUserDetail from '#lib/components/instance-user-detail.svelte';
	import { instancePlanLabel } from '#lib/instance-user-plan.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { writeClipboardText } from '#lib/clipboard.ts';
	import { createQuery } from '@tanstack/svelte-query';
	import {
		adminQueryKeys,
		instanceUsersQueryOptions,
		isOrganizationAuditQueryKey,
		OpenPostQueryError,
		organizationQueryKeys
	} from '@openpost/query-catalog';
	import { adminQueryAPI } from '#lib/query/admin.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { auth } from '#lib/stores/auth.ts';
	import {
		registerSettingsInitialLoad,
		SETTINGS_INITIAL_LOAD_PARTICIPANT
	} from '#lib/settings-initial-load.svelte.ts';

	type InstanceUser = components['schemas']['InstanceUserResponse'];
	interface InstanceAPIProblem {
		detail?: string;
	}

	const USERS_PER_PAGE = 25;
	let userPage = $state(1);
	let searchInput = $state('');
	let createDialogOpen = $state(false);
	let appliedSearch = $state('');
	let planFilter = $state<'' | 'free' | 'paid'>('');
	let selectedUserID = $state('');

	let impersonationDialogOpen = $state(false);
	let impersonationUser = $state.raw<InstanceUser | null>(null);
	let impersonationBusyUserID = $state('');
	let impersonationURL = $state('');
	let impersonationExpiresAt = $state('');
	let impersonationError = $state('');
	let impersonationCopied = $state(false);
	let impersonationRequestSequence = 0;
	let active = true;

	let planDialogOpen = $state(false);
	let planDialogUser = $state.raw<InstanceUser | null>(null);
	// Limits to raise exist only where the instance runs the free plan.
	const adjustAllowance = isHostedEdition() ? openAllowanceDialog : undefined;
	let allowanceDialogOpen = $state(false);
	let allowanceDialogUser = $state.raw<InstanceUser | null>(null);
	let authorizationError = $state('');

	onDestroy(() => {
		active = false;
		impersonationRequestSequence += 1;
	});

	const usersFilters = $derived({
		page: userPage,
		perPage: USERS_PER_PAGE,
		search: appliedSearch,
		plan: planFilter || undefined,
		sort: 'created_at' as const,
		direction: 'desc' as const
	});
	const usersQuery = createQuery(() => ({
		...instanceUsersQueryOptions(adminQueryAPI, usersFilters),
		enabled: !authorizationError
	}));
	const users = $derived(authorizationError ? null : (usersQuery.data ?? null));
	const usersLoading = $derived(
		!authorizationError && (usersQuery.isFetching || usersQuery.isPending)
	);
	const usersError = $derived(authorizationError || readQueryErrorMessage(usersQuery.error) || '');
	const reportInitialLoad = registerSettingsInitialLoad(
		SETTINGS_INITIAL_LOAD_PARTICIPANT.instanceUsers
	);
	$effect(() => reportInitialLoad(usersLoading && !users));
	const rowActionsDisabled = $derived(
		Boolean(authorizationError) || usersQuery.isPlaceholderData || usersQuery.isFetching
	);
	const visibleUsers = $derived(users?.users ?? []);
	const firstVisibleUser = $derived(
		users && users.total > 0 ? (users.page - 1) * users.per_page + 1 : 0
	);
	const lastVisibleUser = $derived(users ? Math.min(users.page * users.per_page, users.total) : 0);

	// The first user on the page stays open until someone picks another.
	const selectedUser = $derived(
		visibleUsers.find((user) => user.id === selectedUserID) ?? visibleUsers[0] ?? null
	);
	const planFilters = [
		{ value: '', label: () => m.common_all() },
		{ value: 'free', label: () => m.plan_free_title() },
		{ value: 'paid', label: () => m.instance_users_paid() }
	] as const;

	$effect(() => {
		if (users && users.total_pages > 0 && userPage > users.total_pages) {
			userPage = users.total_pages;
		}
	});

	$effect(() => {
		const cause = usersQuery.error;
		if (!(cause instanceof OpenPostQueryError) || (cause.status !== 401 && cause.status !== 403))
			return;
		authorizationError = cause.message;
		impersonationRequestSequence += 1;
		handleImpersonationDialogOpenChange(false);
		handlePlanDialogOpenChange(false);
		handleAllowanceDialogOpenChange(false);
		queryClient.removeQueries({ queryKey: adminQueryKeys.usersRoot() });
	});

	async function retryUsers() {
		authorizationError = '';
		await usersQuery.refetch();
	}

	function filterPlan(value: typeof planFilter) {
		planFilter = value;
		userPage = 1;
	}

	function searchUsers(event: SubmitEvent) {
		event.preventDefault();
		submitSearch();
	}

	function submitSearch() {
		appliedSearch = searchInput.trim();
		userPage = 1;
	}

	function clearSearch() {
		searchInput = '';
		appliedSearch = '';
		userPage = 1;
	}

	function changeUserPage(nextPage: number) {
		userPage = nextPage;
	}

	function openPlanDialog(user: InstanceUser) {
		if (rowActionsDisabled) return;
		planDialogUser = user;
		planDialogOpen = true;
	}

	function openAllowanceDialog(user: InstanceUser) {
		allowanceDialogUser = user;
		allowanceDialogOpen = true;
	}

	function handleAllowanceDialogOpenChange(isOpen: boolean) {
		allowanceDialogOpen = isOpen;
		if (!isOpen) allowanceDialogUser = null;
	}

	function handlePlanDialogOpenChange(isOpen: boolean) {
		planDialogOpen = isOpen;
		if (!isOpen) {
			planDialogUser = null;
		}
	}

	async function createImpersonationLink(user: InstanceUser) {
		if (user.is_admin || rowActionsDisabled) return;
		const actorID = get(auth).user?.id ?? '';
		if (!actorID) return;
		const sequence = ++impersonationRequestSequence;
		const isCurrentRequest = () =>
			active && sequence === impersonationRequestSequence && get(auth).user?.id === actorID;
		impersonationUser = user;
		impersonationDialogOpen = true;
		impersonationBusyUserID = user.id;
		impersonationURL = '';
		impersonationExpiresAt = '';
		impersonationError = '';
		impersonationCopied = false;

		try {
			const { data, error } = await client.POST('/admin/users/{user_id}/impersonation-links', {
				params: { path: { user_id: user.id } }
			});
			if (error || !data) {
				throw new Error(problemDetail(error, m.settings_instance_impersonation_create_failed()));
			}
			if (get(auth).user?.id !== actorID) return;
			await Promise.all([
				queryClient.invalidateQueries({
					queryKey: organizationQueryKeys.instanceAuditRoot()
				}),
				queryClient.invalidateQueries({
					predicate: (query) => isOrganizationAuditQueryKey(query.queryKey)
				})
			]);
			if (!isCurrentRequest()) return;
			impersonationURL = data.url;
			impersonationExpiresAt = data.expires_at;
		} catch (cause) {
			if (isCurrentRequest()) {
				impersonationError = toUserMessage(
					cause,
					m.settings_instance_impersonation_create_failed()
				);
			}
		} finally {
			if (isCurrentRequest()) impersonationBusyUserID = '';
		}
	}

	function handleImpersonationDialogOpenChange(open: boolean) {
		impersonationDialogOpen = open;
		if (open) return;
		impersonationRequestSequence++;
		impersonationUser = null;
		impersonationBusyUserID = '';
		impersonationURL = '';
		impersonationExpiresAt = '';
		impersonationError = '';
		impersonationCopied = false;
	}

	async function copyImpersonationLink() {
		if (!impersonationURL) return;
		try {
			await writeClipboardText(impersonationURL);
			impersonationCopied = true;
			impersonationError = '';
		} catch {
			impersonationError = m.settings_instance_impersonation_copy_failed();
		}
	}

	function problemDetail(error: InstanceAPIProblem | undefined, fallback: string) {
		return error?.detail?.trim() || fallback;
	}

	function formatNumber(value: number) {
		return new Intl.NumberFormat(getLocaleTag()).format(value);
	}

	function formatDateTime(value: string) {
		const date = new Date(value);
		if (Number.isNaN(date.getTime())) return '—';
		return new Intl.DateTimeFormat(getLocaleTag(), {
			year: 'numeric',
			month: 'short',
			day: 'numeric',
			hour: 'numeric',
			minute: '2-digit'
		}).format(date);
	}
</script>

<!--
	Operators look people up here: the list on one side, the selected person's
	plan, usage, extra allowance and Workspaces on the other. Newest sign-ups
	come first; search and the plan filter narrow the list.
-->
<div class="space-y-4" data-testid="instance-admin-users">
	{#if usersLoading && !users}
		<PageLoading layout="list" label={m.common_loading()} items={7} />
	{:else}
		{#if usersError}
			<InlineNotice tone={users ? 'warning' : 'error'} message={usersError}>
				{#snippet actions()}
					<Button variant="outline" size="sm" onclick={retryUsers}>
						{m.common_retry()}
					</Button>
				{/snippet}
			</InlineNotice>
		{/if}

		{#if users && users.total === 0 && !appliedSearch && !planFilter}
			<EmptyState
				themeIconRole="user"
				title={m.settings_instance_no_users()}
				description={m.settings_instance_no_users_body()}
				variant="muted"
				headingLevel={3}
			/>
		{:else if users}
			<div class="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)]">
				{@render directory(users)}
				{#if selectedUser}
					{#key selectedUser.id}
						<InstanceUserDetail
							user={selectedUser}
							busy={impersonationBusyUserID === selectedUser.id}
							disabled={rowActionsDisabled}
							onImpersonate={createImpersonationLink}
							onChangePlan={openPlanDialog}
							onAdjustAllowance={adjustAllowance}
						/>
					{/key}
				{/if}
			</div>
		{/if}
	{/if}
</div>

{#snippet directory(users: NonNullable<typeof usersQuery.data>)}
	<section
		class={['min-w-0 rounded-xl border bg-card', usersLoading && 'opacity-70']}
		aria-busy={usersLoading}
		data-testid="instance-user-directory"
	>
		<div class="flex items-center justify-between gap-3 px-3 pt-3">
			<p class="text-sm text-muted-foreground" aria-live="polite">
				{m.settings_instance_users_range({
					start: formatNumber(firstVisibleUser),
					end: formatNumber(lastVisibleUser),
					total: formatNumber(users.total)
				})}
			</p>
			<Button type="button" size="sm" onclick={() => (createDialogOpen = true)}>
				<ThemeIcon role="add" class="size-4" />{m.common_create_account()}
			</Button>
		</div>
		{@render searchBar()}
		<ul class="divide-y">
			{#each visibleUsers as user (user.id)}
				<li>{@render userRow(user)}</li>
			{:else}
				<li class="px-4 py-10 text-center text-sm text-muted-foreground">
					{m.settings_instance_no_matching_users()}
				</li>
			{/each}
		</ul>
		{@render pages(users)}
	</section>
{/snippet}

{#snippet searchBar()}
	<form class="flex flex-wrap items-center gap-2 border-b p-3" onsubmit={searchUsers}>
		<div class="relative min-w-40 flex-1">
			<ThemeIcon
				role="search"
				class="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
			/>
			<Input
				value={searchInput}
				oninput={(event) => (searchInput = event.currentTarget.value)}
				placeholder={m.settings_instance_search_users()}
				aria-label={m.settings_instance_search_users()}
				maxlength={200}
				class="ps-9"
				onkeydown={(event) => {
					if (event.key === 'Enter' && !event.isComposing) {
						event.preventDefault();
						submitSearch();
					}
				}}
			/>
		</div>
		<Button type="submit" variant="outline" disabled={usersLoading}>
			{#if usersLoading && users}
				<ProtectedIcon icon="loading" class="animate-spin motion-reduce:animate-none" />
			{/if}
			{m.common_search()}
		</Button>
		{#if appliedSearch}
			<Button type="button" variant="ghost" onclick={clearSearch} disabled={usersLoading}>
				{m.compose_clear()}
			</Button>
		{/if}
		{#if adjustAllowance}
			<Tabs value={planFilter} onValueChange={(value) => filterPlan(value as typeof planFilter)}>
				<TabsList aria-label={m.common_plan()}>
					{#each planFilters as filter (filter.value)}
						<TabsTrigger value={filter.value}>{filter.label()}</TabsTrigger>
					{/each}
				</TabsList>
			</Tabs>
		{/if}
	</form>
{/snippet}

{#snippet userRow(user: InstanceUser)}
	{@const name = user.display_name.trim() || user.email}
	<button
		type="button"
		class={[
			'flex w-full items-center gap-3 border-s-[3px] px-4 py-3 text-start transition-colors hover:bg-muted/50 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring',
			selectedUser?.id === user.id ? 'border-primary bg-primary/10' : 'border-transparent'
		]}
		aria-current={selectedUser?.id === user.id ? 'true' : undefined}
		onclick={() => (selectedUserID = user.id)}
	>
		<InstanceUserAvatar {user} class="size-9" />
		<span class="min-w-0 flex-1">
			<span class="block truncate text-sm font-medium">{name}</span>
			<span class="block truncate text-xs text-muted-foreground"
				>{instancePlanLabel(user.plan_ids ?? [])} · {m.analytics_account_total({
					count: formatNumber(user.social_account_count)
				})}</span
			>
		</span>
	</button>
{/snippet}

{#snippet pages(users: NonNullable<typeof usersQuery.data>)}
	{#if users.total_pages > 1}
		<div class="border-t px-4 py-3">
			<Pagination.Root
				count={users.total}
				perPage={users.per_page}
				page={userPage}
				onPageChange={changeUserPage}
				class="mx-0 w-auto justify-start"
				aria-label={m.settings_instance_user_pagination()}
			>
				{#snippet children({ pages, currentPage })}
					<Pagination.Content>
						<Pagination.Item>
							<Pagination.Previous
								label={m.common_previous()}
								ariaLabel={m.settings_instance_previous_user_page()}
							/>
						</Pagination.Item>
						{#each pages as paginationPage (paginationPage.key)}
							{#if paginationPage.type === 'ellipsis'}
								<Pagination.Item>
									<Pagination.Ellipsis label={m.settings_instance_more_user_pages()} />
								</Pagination.Item>
							{:else}
								<Pagination.Item>
									<Pagination.Link
										page={paginationPage}
										isActive={currentPage === paginationPage.value}
										ariaLabel={m.settings_instance_go_to_user_page({
											page: formatNumber(paginationPage.value)
										})}
									>
										{paginationPage.value}
									</Pagination.Link>
								</Pagination.Item>
							{/if}
						{/each}
						<Pagination.Item>
							<Pagination.Next
								label={m.common_next()}
								ariaLabel={m.settings_instance_next_user_page()}
							/>
						</Pagination.Item>
					</Pagination.Content>
				{/snippet}
			</Pagination.Root>
		</div>
	{/if}
{/snippet}

<Dialog.Root open={impersonationDialogOpen} onOpenChange={handleImpersonationDialogOpenChange}>
	<Dialog.Content class="sm:max-w-lg">
		<Dialog.Header>
			<Dialog.Title>
				{m.settings_instance_impersonation_title({
					user: impersonationUser?.display_name.trim() || impersonationUser?.email || ''
				})}
			</Dialog.Title>
			<Dialog.Description>{m.settings_instance_impersonation_body()}</Dialog.Description>
		</Dialog.Header>

		{#if impersonationBusyUserID}
			<div class="flex min-h-24 items-center justify-center gap-2 text-sm text-muted-foreground">
				<ProtectedIcon icon="loading" class="size-4 animate-spin motion-reduce:animate-none" />
				{m.settings_instance_impersonation_creating()}
			</div>
		{:else if impersonationError && !impersonationURL}
			<InlineNotice tone="error" message={impersonationError} />
		{:else if impersonationURL}
			<div class="space-y-4">
				<div class="space-y-2">
					<Label for="instance-impersonation-link">
						{m.settings_instance_impersonation_link()}
					</Label>
					<div class="flex gap-2">
						<Input
							id="instance-impersonation-link"
							value={impersonationURL}
							readonly
							class="font-mono text-xs"
						/>
						<Button variant="outline" onclick={copyImpersonationLink}>
							{#if impersonationCopied}
								<ThemeIcon role="check" class="text-emerald-600 dark:text-emerald-400" />
								{m.common_copied()}
							{:else}
								<ThemeIcon role="copy" />
								{m.common_copy_link()}
							{/if}
						</Button>
					</div>
				</div>
				<p class="text-sm text-muted-foreground">
					{m.settings_instance_impersonation_private_window()}
				</p>
				<p class="text-xs text-muted-foreground">
					{m.settings_instance_impersonation_expires({
						time: formatDateTime(impersonationExpiresAt)
					})}
				</p>
				{#if impersonationError}
					<InlineNotice tone="error" message={impersonationError} />
				{/if}
			</div>
		{/if}

		<Dialog.Footer>
			<Button variant="outline" onclick={() => handleImpersonationDialogOpenChange(false)}>
				{m.common_close()}
			</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>

<InstanceUserPlanDialog
	open={planDialogOpen}
	user={planDialogUser}
	onOpenChange={handlePlanDialogOpenChange}
/>

<InstanceUserAllowanceDialog
	open={allowanceDialogOpen}
	user={allowanceDialogUser}
	onOpenChange={handleAllowanceDialogOpenChange}
/>

<InstanceUserCreateDialog
	open={createDialogOpen}
	onOpenChange={(isOpen) => (createDialogOpen = isOpen)}
/>
