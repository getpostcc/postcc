<!--
	Why a platform's results have dashes where PostCC would calculate something.
	The server says which accounts this is about.
-->
<script lang="ts">
	import type { components } from '#lib/api/types.js';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { getPlatformName } from '#lib/utils.ts';

	let { accounts }: { accounts: components['schemas']['AccountOverview'][] } = $props();

	const platforms = $derived([
		...new Set(
			accounts
				.filter((account) => account.reported_only)
				.map((account) => getPlatformName(account.platform))
		)
	]);
</script>

{#if platforms.length}
	<p class="mt-2 text-xs text-muted-foreground" data-testid="analytics-reported-only">
		{m.analytics_reported_only_note({
			platforms: new Intl.ListFormat(getLocaleTag(), { type: 'conjunction' }).format(platforms)
		})}
	</p>
{/if}
