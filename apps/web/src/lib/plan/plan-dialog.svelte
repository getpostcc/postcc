<!--
	Choosing and paying for a plan without leaving the page. Mounted once in the
	app's layout; plan-dialog-state.svelte.ts opens it.
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import * as Dialog from '@openpost/ui/components/dialog';
	import { toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { queryClient } from '#lib/query/client.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import { showToast } from '#lib/toast.ts';
	import { resumeKeptSend } from './checkout.ts';
	import { planDialog } from './plan-dialog-state.svelte.ts';
	import PlanPayment from './plan-payment.svelte';
	import PlanPicker from './plan-picker.svelte';

	const workspaceId = $derived(workspaceCtx.currentWorkspace?.id ?? '');
	const step = $derived(planDialog.step);
	onMount(() => {
		void resume();
		return planDialog.attach();
	});

	async function resume() {
		try {
			const publicationId = await resumeKeptSend();
			if (!publicationId) return;
			await queryClient.invalidateQueries();
			showToast(m.plan_started(), 'success');
			await goto(resolve('/publications/[id]', { id: publicationId }));
		} catch (cause) {
			// The post is still a draft, so nothing is lost; say what stopped it.
			showToast(toUserMessage(cause, m.compose_publish_failed()), 'error');
		}
	}

	function close() {
		// A post is stored before it is sent, so closing loses nothing. Say so.
		const saved = Boolean(planDialog.sending?.publicationId) && !planDialog.confirming;
		planDialog.open = false;
		if (saved) showToast(m.plan_saved_as_draft(), 'success');
	}
</script>

<Dialog.Root bind:open={() => planDialog.open, (value) => (value ? undefined : close())}>
	<!-- A click beside the dialog must not throw a half-filled payment away. -->
	<Dialog.Content
		mobileLayout="sheet"
		interactOutsideBehavior={step.kind === 'plans' ? 'close' : 'ignore'}
		class="gap-0 bg-card p-0 text-sm max-sm:rounded-t-2xl sm:max-w-4xl sm:rounded-2xl"
		data-testid="plan-dialog"
	>
		{#if step.kind === 'plans'}
			<PlanPicker {workspaceId} onLater={close} />
		{:else}
			<PlanPayment {workspaceId} order={step.order} />
		{/if}
	</Dialog.Content>
</Dialog.Root>
