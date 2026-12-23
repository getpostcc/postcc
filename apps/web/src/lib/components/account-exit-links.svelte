<script lang="ts">
	// PostCC: the two ways out for a signed-in person who has no Workspace.
	// Everything else that offers them (the profile menu, Settings) needs one.
	import { goto } from '$app/navigation';
	import { get } from 'svelte/store';
	import { oidcIdentitiesQueryOptions, securityStatusQueryOptions } from '@openpost/query-catalog';
	import { Button } from '@openpost/ui/components/button';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { client, type AccountDeletionImpact } from '#lib/api/client.ts';
	import DeleteAccountDialog from '#lib/components/delete-account-dialog.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { authQueryAPI } from '#lib/query/auth.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { activeReauthProviderID } from '#lib/settings/settings-data.ts';
	import { auth } from '#lib/stores/auth.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { m } from '#lib/paraglide/messages.js';

	interface DeletionReview {
		actorID: string;
		email: string;
		impact: AccountDeletionImpact;
		hasPassword: boolean;
		reauthProviderID: string;
		hasPasskey: boolean;
	}

	let busy = $state(false);
	let error = $state('');
	let open = $state(false);
	let review = $state.raw<DeletionReview | null>(null);

	async function signOut() {
		if (!(await auth.logout()) || get(auth).user) return;
		await goto(resolveAppPath('/login'));
	}

	async function reviewDeletion() {
		const user = get(auth).user;
		if (!user || busy) return;
		busy = true;
		error = '';
		try {
			const [impact, security, identities] = await Promise.all([
				client.GET('/auth/account/deletion-impact'),
				queryClient.fetchQuery(securityStatusQueryOptions(authQueryAPI)),
				queryClient.fetchQuery(oidcIdentitiesQueryOptions(authQueryAPI))
			]);
			if (get(auth).user?.id !== user.id) return;
			if (impact.error || !impact.data) throw impact.error ?? new Error('no deletion impact');
			review = {
				actorID: user.id,
				email: security.user.email,
				impact: impact.data,
				hasPassword: security.user.password_usable,
				reauthProviderID: activeReauthProviderID(identities),
				hasPasskey: (security.passkeys ?? []).length > 0
			};
			open = true;
		} catch (cause) {
			error = toUserMessage(cause, m.settings_delete_review_failed());
		} finally {
			busy = false;
		}
	}

	async function deleted() {
		if (!review || get(auth).user?.id !== review.actorID) return;
		await goto(resolveAppPath('/account-deleted'));
		workspaceCtx.reset();
	}
</script>

<div class="mt-6 space-y-3 border-t pt-4" data-testid="account-exit-links">
	{#if error}
		<InlineNotice tone="error" message={error} />
	{/if}
	<div class="flex flex-wrap items-center justify-center gap-x-2 gap-y-1">
		<Button variant="ghost" size="sm" class="text-muted-foreground" onclick={signOut}>
			{m.common_sign_out()}
		</Button>
		<Button
			variant="ghost"
			size="sm"
			class="text-muted-foreground"
			disabled={busy}
			onclick={reviewDeletion}
		>
			{busy ? m.settings_delete_loading() : m.settings_delete_account()}
		</Button>
	</div>
</div>

{#if review}
	<DeleteAccountDialog
		bind:open
		email={review.email}
		impact={review.impact}
		hasPassword={review.hasPassword}
		reauthProviderID={review.reauthProviderID}
		hasPasskey={review.hasPasskey}
		onDeleted={deleted}
	/>
{/if}
