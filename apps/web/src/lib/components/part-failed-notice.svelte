<!-- In place of a large part of the page whose files cannot be loaded. A refresh brings the current version. -->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { m } from '#lib/paraglide/messages.js';
</script>

<div class="mx-auto w-full max-w-lg p-5">
	<InlineNotice tone="error" message={m.page_part_load_failed()}>
		{#snippet actions()}
			<Button variant="outline" onclick={() => window.location.reload()}
				>{m.common_refresh()}</Button
			>
		{/snippet}
	</InlineNotice>
</div>
