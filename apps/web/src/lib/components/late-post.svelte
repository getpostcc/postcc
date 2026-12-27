<!--
	Asks whether a planned post should still go out. Its account was reconnected more
	than a day after the planned time, so PostCC did not send it by itself.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { formatWaitUntil } from '#lib/reconnect-wait.ts';

	let {
		accounts,
		planned,
		until,
		canMove = false,
		busy = false,
		errorMessage = '',
		onSend,
		onCancel
	}: {
		/** Names the accounts the post did not go out on. */
		accounts: string;
		planned: string;
		/** When the post counts as not sent. */
		until: string;
		/** A new time can be chosen below the notice. */
		canMove?: boolean;
		busy?: boolean;
		errorMessage?: string;
		onSend?: () => void | Promise<void>;
		onCancel?: () => void | Promise<void>;
	} = $props();
</script>

<InlineNotice tone="warning" class="items-start">
	<div data-testid="late-post">
		<p class="font-semibold">{m.late_post_question()}</p>
		{#if accounts}<p>{accounts}</p>{/if}
		<p class="mt-1">
			{m.late_post_hint({ planned: formatWaitUntil(planned), date: formatWaitUntil(until) })}
			{#if canMove}{m.late_post_new_time()}{/if}
		</p>
		{#if errorMessage}<p class="mt-1 text-destructive" role="alert">{errorMessage}</p>{/if}
		{#if onSend || onCancel}
			<div class="mt-3 flex flex-wrap gap-2">
				{#if onSend}
					<Button size="sm" disabled={busy} onclick={() => onSend?.()}>
						{m.late_post_send()}
					</Button>
				{/if}
				{#if onCancel}
					<Button size="sm" variant="outline" disabled={busy} onclick={() => onCancel?.()}>
						{m.late_post_cancel()}
					</Button>
				{/if}
			</div>
		{/if}
	</div>
</InlineNotice>
