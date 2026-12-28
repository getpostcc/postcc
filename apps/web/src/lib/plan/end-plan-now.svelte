<script lang="ts">
	// In the dialogs that delete an organization or an account: they stay shut
	// while a plan runs, and ending it on the plan page takes until the period
	// is over. This ends it at once, after asking.
	import { Button } from '@openpost/ui/components/button';
	import { purchaseTerms } from '@openpost/plan-catalog';
	import { toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { endPlanNow } from './checkout.ts';

	interface Props {
		organizationId: string;
		busy?: boolean;
		onEnded: () => void | Promise<void>;
		onError: (message: string) => void;
	}

	let { organizationId, busy = $bindable(false), onEnded, onError }: Props = $props();
	let asking = $state(false);

	async function end() {
		busy = true;
		onError('');
		try {
			await endPlanNow(organizationId);
			await onEnded();
		} catch (cause) {
			onError(toUserMessage(cause, m.settings_action_failed()));
		} finally {
			busy = false;
			asking = false;
		}
	}
</script>

<div class="mt-3" data-testid="end-plan-now">
	{#if asking}
		<p class="text-sm">{m.plan_end_now_text({ days: purchaseTerms.refund_days })}</p>
		<div class="mt-2 flex flex-wrap gap-2">
			<Button variant="destructive" size="sm" disabled={busy} onclick={end}>
				{m.plan_end_now_confirm()}
			</Button>
			<Button variant="ghost" size="sm" disabled={busy} onclick={() => (asking = false)}>
				{m.plan_page_cancel_not()}
			</Button>
		</div>
	{:else}
		<Button variant="outline" size="sm" disabled={busy} onclick={() => (asking = true)}>
			{m.plan_end_now()}
		</Button>
	{/if}
</div>
