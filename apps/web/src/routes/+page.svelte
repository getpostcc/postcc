<script lang="ts">
	import { appBranding } from '#lib/app-branding.svelte.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { goto, onNavigate } from '$app/navigation';
	import { page } from '$app/state';
	import { resolveAppPath } from '#lib/app-path.ts';
	import ComposerFrame from '#lib/components/composer-frame.svelte';
	import PartFailedNotice from '#lib/components/part-failed-notice.svelte';
	import { loadComposer } from '#lib/composer/load-composer.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { sidebarPreferences } from '#lib/stores/sidebar-preferences.svelte.ts';
	import { appEntryPath } from '#lib/app-navigation.ts';
	import { interfaceMode } from '#lib/stores/interface-mode.svelte.ts';
	import { showToast } from '#lib/toast.ts';

	const openComposer = sidebarPreferences.shouldOpenComposer(page.url.search !== '');
	if (openComposer) sidebarPreferences.requestComposer();

	onNavigate(({ to, shallow, type }) => {
		if (shallow && type === 'goto') return;
		if (to?.url.pathname !== '/') sidebarPreferences.leaveComposer();
	});

	$effect(() => {
		const workspace = workspaceCtx.currentWorkspace;
		if (!openComposer || (workspace && !workspace.can_edit))
			void goto(resolveAppPath(appEntryPath(workspace, interfaceMode.mode)), {
				replaceState: true
			});
	});
</script>

<svelte:head>
	<title>{appBranding.profile.display_name}</title>
</svelte:head>

<div class="flex flex-1 flex-col overflow-hidden">
	{#if openComposer && workspaceCtx.currentWorkspace?.can_edit}
		{#await loadComposer()}
			<ComposerFrame />
		{:then { ComposeShell }}
			<ComposeShell
				onHandoffSelected={() =>
					showToast(m.accounts_callback_composer_selection_success(), 'success', {
						// Reloading the accounts reports the same connection again: one message.
						id: 'account-connected',
						// The publish button is at the bottom of a phone; leave it free. At the
						// top it covers the page's title, so it does not stay long.
						position: 'top-center',
						duration: 2_000
					})}
			/>
		{:catch}
			<PartFailedNotice />
		{/await}
	{/if}
</div>
