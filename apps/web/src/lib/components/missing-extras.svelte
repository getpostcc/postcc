<script lang="ts">
	import type { components } from '#lib/api/types.js';
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import {
		missingExtraIsAdding,
		missingExtraLabel,
		missingExtraNeedsReconnect,
		missingExtraReason,
		YOUTUBE_VERIFY_URL
	} from '#lib/missing-extras.ts';
	import { m } from '#lib/paraglide/messages.js';

	let {
		missing,
		platformName,
		adding = false,
		onAdd,
		onReconnect
	}: {
		missing: components['schemas']['MissingExtraResponse'][];
		platformName: string;
		/** The request to add it is on its way. */
		adding?: boolean;
		onAdd?: () => void | Promise<void>;
		onReconnect?: () => void | Promise<void>;
	} = $props();

	const canAdd = $derived(missing.some((item) => !item.adding));
	const reconnect = $derived(missing.some(missingExtraNeedsReconnect));
	const verify = $derived(missing.some((item) => item.reason === 'verify_phone' && !item.adding));
</script>

<InlineNotice tone={missingExtraIsAdding(missing) ? 'info' : 'warning'} class="items-start">
	<div data-testid="missing-extras">
		<p>{m.missing_extras_title()}</p>
		<ul class="mt-1 space-y-1">
			{#each missing as item (item.extra)}
				<li>
					<strong class="font-semibold">{missingExtraLabel(item.extra)}</strong>
					<span class="block">{missingExtraReason(item, platformName)}</span>
				</li>
			{/each}
		</ul>
		{#if canAdd && (onAdd || (reconnect && onReconnect))}
			<div class="mt-3 flex flex-wrap gap-2">
				{#if verify}
					<Button href={YOUTUBE_VERIFY_URL} target="_blank" rel="noreferrer" size="sm">
						{m.missing_extras_verify_link()}
						<ThemeIcon role="external-link" class="ms-1.5 size-3.5" />
					</Button>
				{/if}
				{#if reconnect && onReconnect}
					<Button size="sm" onclick={() => onReconnect?.()}>{m.common_reconnect_account()}</Button>
				{/if}
				{#if onAdd}
					<Button
						variant={verify || (reconnect && onReconnect) ? 'outline' : 'default'}
						size="sm"
						disabled={adding}
						onclick={() => onAdd?.()}
					>
						{adding ? m.common_loading() : m.missing_extras_add()}
					</Button>
				{/if}
			</div>
		{/if}
	</div>
</InlineNotice>
