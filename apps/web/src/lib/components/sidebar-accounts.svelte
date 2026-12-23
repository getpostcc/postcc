<script lang="ts">
	import { page } from '$app/state';
	import { createQuery } from '@tanstack/svelte-query';
	import { workspaceAccountsQueryOptions } from '@openpost/query-catalog';
	import { resolveAppPath } from '#lib/app-path.ts';
	import {
		accountDisplayName,
		destinationPlatformName
	} from '#lib/components/account-presentation.ts';
	import SocialAccountIdentity from '#lib/components/social-account-identity.svelte';
	import { queryAPI } from '#lib/query/api.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { m } from '#lib/paraglide/messages.js';

	let { onNavigate }: { onNavigate: () => void } = $props();

	const visibleCount = 6;
	const workspaceId = $derived(workspaceCtx.currentWorkspace?.id ?? '');
	const accountsQuery = createQuery(() => ({
		...workspaceAccountsQueryOptions(queryAPI, workspaceId),
		enabled: Boolean(workspaceId)
	}));
	const accounts = $derived(
		(accountsQuery.data ?? [])
			.filter((account) => account.is_active)
			.toSorted((left, right) => accountDisplayName(left).localeCompare(accountDisplayName(right)))
	);
	// The list and the calendar keep their account filter in the address, so the open
	// account is the one named there. From the list an account filters the list; from
	// anywhere else it opens the calendar.
	const onList = $derived(page.url.pathname.endsWith('/publications'));
	const onPosts = $derived(onList || page.url.pathname.endsWith('/calendar'));
	const openAccount = $derived(onPosts ? (page.url.searchParams.get('account') ?? '') : '');
	function accountHref(accountId: string) {
		const params = new URLSearchParams(onList ? page.url.search : '');
		if (accountId === openAccount) params.delete('account');
		else params.set('account', accountId);
		const query = params.toString();
		const path = onList ? '/publications' : '/calendar';
		return resolveAppPath(query ? `${path}?${query}` : path);
	}
</script>

{#if accounts.length > 0}
	<section
		class="shrink-0"
		aria-labelledby="sidebar-accounts-heading"
		data-testid="sidebar-accounts"
	>
		<h2
			id="sidebar-accounts-heading"
			class="mb-1 flex h-7 items-center px-2 text-xs font-medium text-sidebar-foreground/70"
		>
			{m.sidebar_by_account()}
		</h2>
		<ul class="space-y-0.5">
			{#each accounts.slice(0, visibleCount) as account (account.id)}
				{@const open = openAccount === account.id}
				<li>
					<!-- Choosing the open account again shows every account. -->
					<a
						href={accountHref(account.id)}
						aria-current={open ? 'true' : undefined}
						class={[
							'flex min-h-9 items-center rounded-md px-2 py-1 text-sm text-sidebar-foreground hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:outline-none [@media(pointer:coarse)]:min-h-11',
							open && 'bg-sidebar-accent font-medium'
						]}
						onclick={onNavigate}
					>
						<SocialAccountIdentity
							name={accountDisplayName(account)}
							platform={account.platform}
							platformLabel={destinationPlatformName(account)}
							avatarUrl={account.account_avatar_url}
							handle={account.account_username}
							size="sm"
							class="w-full"
						/>
					</a>
				</li>
			{/each}
		</ul>
		{#if accounts.length > visibleCount}
			<a
				href={resolveAppPath('/accounts')}
				class="mt-0.5 flex min-h-9 items-center rounded-md px-2 text-xs font-medium text-sidebar-foreground/70 hover:bg-sidebar-accent hover:text-sidebar-foreground focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:outline-none [@media(pointer:coarse)]:min-h-11"
				onclick={onNavigate}
			>
				{m.sidebar_all_accounts_count({ count: accounts.length })}
			</a>
		{/if}
	</section>
{/if}
