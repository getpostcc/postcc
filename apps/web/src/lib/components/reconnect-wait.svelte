<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { reconnectWaitHint } from '#lib/reconnect-wait.ts';

	let {
		until,
		accountName = '',
		onReconnect
	}: {
		/** When the post stops waiting for its account. */
		until: string;
		/** Names the account where nothing around the notice does. */
		accountName?: string;
		onReconnect?: () => void | Promise<void>;
	} = $props();
</script>

<InlineNotice tone="warning" class="items-start">
	<div data-testid="reconnect-wait">
		{#if accountName}<p class="font-semibold">{accountName}</p>{/if}
		<p>{reconnectWaitHint(until)}</p>
		{#if onReconnect}
			<Button class="mt-3" size="sm" onclick={() => onReconnect?.()}>
				{m.common_reconnect_account()}
			</Button>
		{/if}
	</div>
</InlineNotice>
