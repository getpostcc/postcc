<script lang="ts">
	import { onDestroy } from 'svelte';
	import * as Dialog from '@openpost/ui/components/dialog';
	import { Button } from '@openpost/ui/components/button';
	import { Input } from '@openpost/ui/components/input';
	import FormField from '#lib/components/form-field.svelte';
	import { browserTimeZone } from '#lib/i18n.ts';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { ProtectedIcon } from '@openpost/ui/themes/icons/index';
	import { client } from '#lib/api/client.ts';
	import type { components } from '#lib/api/types.js';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { auth } from '#lib/stores/auth.ts';
	import { get } from 'svelte/store';
	import { workspaceCreationCachePlan } from '@openpost/query-catalog';
	import { executeQueryCachePlan } from '#lib/query/cache-plan.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { workspaceAllowanceQuery } from '#lib/query/allowance.ts';
	import { toUserMessage } from '#lib/errors.ts';
	import { createQuery } from '@tanstack/svelte-query';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		open?: boolean;
	}

	let { open = $bindable(false) }: Props = $props();
	let workspaceName = $state('');
	let error = $state('');
	let pending = $state(false);
	let requestSequence = 0;
	let active = true;
	// Asked again on every opening: a workspace may have been removed or a plan changed since.
	const allowanceQuery = createQuery(
		() => ({
			...workspaceAllowanceQuery(workspaceCtx.currentWorkspace?.id ?? '', open),
			staleTime: 0
		}),
		() => queryClient
	);
	const allowed = $derived(allowanceQuery.data?.workspaces);
	const full = $derived(Boolean(allowed && !allowed.unlimited && allowed.used >= allowed.limit));
	const canCreate = $derived(
		Boolean(workspaceName.trim()) && !pending && !allowanceQuery.isPending
	);

	function reset() {
		workspaceName = '';
		error = '';
	}

	function handleOpenChange(isOpen: boolean) {
		if (!isOpen && pending) return;
		open = isOpen;
		if (!isOpen) reset();
	}

	function close() {
		handleOpenChange(false);
	}

	// fallow-ignore-next-line complexity -- pre-existing hotspot (23/22 on main); this change only adds straight-line selection currency.
	async function createWorkspace(event: SubmitEvent) {
		event.preventDefault();
		const name = workspaceName.trim();
		if (!name || pending) return;

		pending = true;
		error = '';
		const actorID = get(auth).user?.id ?? '';
		if (!actorID) {
			pending = false;
			return;
		}
		const sequence = ++requestSequence;
		const isSameActor = () => get(auth).user?.id === actorID;
		const isCurrentRequest = () => active && sequence === requestSequence && open && isSameActor();
		// Workspace selection must survive dialog unmount: bootstrap invalidations can
		// remount this dialog mid-flight (firing onDestroy with the dialog still open),
		// and aborting selection then leaves the workspace created server-side while the
		// UI silently keeps the old one. Dialog chrome (close, error, pending) stays
		// gated on isCurrentRequest; only the store selection uses the actor check.
		const isSelectionCurrent = () => isSameActor();
		try {
			const organizationID = workspaceCtx.currentWorkspace?.organization_id?.trim() ?? '';
			const body: components['schemas']['CreateWorkspaceInputBody'] = {
				name,
				timezone: browserTimeZone()
			};
			if (organizationID) body.organization_id = organizationID;
			const { data, error: responseError } = await client.POST('/workspaces', {
				body
			});
			if (responseError || !data?.id) {
				throw responseError ?? new Error('The new workspace has no ID.');
			}
			if (!isSameActor()) return;
			await executeQueryCachePlan(queryClient, workspaceCreationCachePlan());
			const projection = auth.captureUserProjection(actorID);
			if (!projection) return;
			const bootstrap = await workspaceCtx.loadWorkspaces(data.id, {
				selectionIsCurrent: isSelectionCurrent
			});
			if (!isSameActor() || !auth.projectBootstrap(bootstrap, projection)) return;
			if (!isCurrentRequest()) return;
			open = false;
			reset();
		} catch (cause) {
			if (isCurrentRequest()) {
				error = toUserMessage(cause, m.onboarding_create_failed());
			}
		} finally {
			if (isCurrentRequest()) pending = false;
		}
	}

	$effect(() => {
		if (open) return;
		requestSequence += 1;
		pending = false;
	});

	onDestroy(() => {
		active = false;
		requestSequence += 1;
	});
</script>

<Dialog.Root {open} onOpenChange={handleOpenChange}>
	<Dialog.Content aria-busy={pending} showCloseButton={false} class="sm:max-w-md">
		{#if full && allowed}
			<!-- Nothing to fill in: the server would refuse it anyway. -->
			<div class="space-y-4" data-testid="workspace-limit">
				<Dialog.Header>
					<Dialog.Title>{m.common_create_workspace()}</Dialog.Title>
					<Dialog.Description>
						{allowed.limit === 1
							? m.workspaces_limit_one()
							: m.workspaces_limit_many({ count: allowed.limit })}
					</Dialog.Description>
				</Dialog.Header>
				<Dialog.Footer>
					<Button type="button" variant="outline" onclick={close}>{m.common_close()}</Button>
				</Dialog.Footer>
			</div>
		{:else}
			<form onsubmit={createWorkspace} class="space-y-4">
				<Dialog.Header>
					<Dialog.Title>{m.common_create_workspace()}</Dialog.Title>
					<Dialog.Description>{m.onboarding_workspace_why()}</Dialog.Description>
				</Dialog.Header>

				{#if error}
					<InlineNotice tone="error" message={error} />
				{/if}

				<FormField id="new-workspace-name" label={m.common_workspace_name()} required>
					{#snippet children({ id, describedBy, invalid })}
						<Input
							{id}
							aria-describedby={describedBy}
							aria-invalid={invalid}
							bind:value={workspaceName}
							placeholder={m.onboarding_workspace_placeholder()}
							disabled={pending}
							autocomplete="off"
							autofocus
							required
						/>
					{/snippet}
				</FormField>

				<Dialog.Footer>
					<Button type="button" variant="outline" disabled={pending} onclick={close}>
						{m.common_cancel()}
					</Button>
					<Button type="submit" class="gap-2" disabled={!canCreate}>
						{#if pending}<ProtectedIcon
								icon="loading"
								class="size-4 animate-spin motion-reduce:animate-none"
							/>{/if}
						{m.common_create_workspace()}
					</Button>
				</Dialog.Footer>
			</form>
		{/if}
	</Dialog.Content>
</Dialog.Root>
